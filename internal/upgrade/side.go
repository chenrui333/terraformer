// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/openpath"
)

const (
	manifestName = ".terraformer-manifest.json"
	journalName  = ".terraformer-publish"
	stateName    = "terraform.tfstate"
)

// An InputError names an input that cannot be opened. The cause has its path.
type InputError struct {
	Input string
	Cause error
}

func (e InputError) Error() string { return "cannot open " + e.Input }
func (e InputError) Unwrap() error { return e.Cause }

// A place is an address in one output folder or state file.
type place struct {
	root    int32
	address string
}

// A root is a folder with configuration, or a separate state file.
type root struct {
	name   string            // relative to the output, empty for a state file
	shared map[string]string // address to the name before a suffix
	file   bool
	stated bool // it has a state of its own
	unsure bool // its state is missing or not clear, so it can have more objects
	// planned means that a plan has exactly the resources of the folder.
	planned bool
}

// A side is one version of the output.
type side struct {
	name       string
	roots      []root
	objects    []object
	resources  []resourceBlock
	blocks     map[place]int32
	anywhere   map[string]int32 // the only block with an address, or -1, for separate state files
	occupied   map[place]int32  // objects by address
	moved      map[place]string
	elsewhere  map[string]int32   // objects in separate state files, -1 if several
	stateless  []place            // blocks without an object
	unclear    []place            // blocks that several state files have
	imports    map[place][]uint64 // hashes of the ID and its parts
	removed    map[place]bool     // true if the block keeps the object
	references map[place]int
	providers  map[requirement]bool  // without the local name
	required   map[place]requirement // by local name
	gaps       map[string]int
	declared   int // resources in configuration
	files      int // configuration files
	states     int
	manifests  int
	opened     []os.FileInfo
	ignored    []os.FileInfo // states with another name in a folder
	names      map[string]string
}

func newSide(name string) *side {
	return &side{name: name, blocks: make(map[place]int32), occupied: make(map[place]int32), elsewhere: make(map[string]int32),
		moved: make(map[place]string), removed: make(map[place]bool), imports: make(map[place][]uint64), references: make(map[place]int),
		providers: make(map[requirement]bool), required: make(map[place]requirement), gaps: make(map[string]int), names: make(map[string]string)}
}

// intern keeps one copy of the few type and argument names.
//
//go:noinline
func (s *side) intern(name string) string {
	if known, ok := s.names[name]; ok {
		return known
	}
	name = strings.Clone(name)
	s.names[name] = name
	return name
}

func (s *side) internValues(list []value) {
	for i := range list {
		list[i].name = s.intern(list[i].name)
		if p := list[i].parts; p != nil {
			s.internValues(p.list)
		}
	}
}

// addFolder reads every folder below the given one. Links are not followed.
func (s *side) addFolder(ctx context.Context, path string) error {
	resolved, err := openpath.Resolve(path)
	if err != nil {
		return InputError{"--" + s.name, err}
	}
	if info, err := os.Stat(resolved); err != nil || !info.IsDir() {
		return errors.New("--" + s.name + " must be a folder; use --" + s.name + "-state for a state file")
	}
	folders := make(map[string]int32)
	found := false
	err = filepath.WalkDir(resolved, func(path string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			s.gaps["unreadable-folder"]++
			return nil //nolint:nilerr // the report has the gap
		}
		name := entry.Name()
		if entry.IsDir() {
			switch {
			case name == journalName:
				s.gaps["interrupted-publication"]++
				return fs.SkipDir
			case path != resolved && (name == ".terraform" || name == ".git"):
				return fs.SkipDir
			}
			return nil
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			if info, err := os.Stat(path); err != nil || info.IsDir() {
				s.gaps["linked-file"]++
				return nil //nolint:nilerr // the report has the gap
			}
		}
		if strings.HasSuffix(name, ".tfstate") && name != stateName {
			info, err := os.Stat(path)
			if err != nil {
				s.gaps["unreadable-folder"]++ // the error has the path
				return nil                    //nolint:nilerr // the report has the gap
			}
			s.ignored = append(s.ignored, info)
			found = true
			return nil
		}
		config := strings.HasSuffix(name, ".tf") || strings.HasSuffix(name, ".tf.json") || strings.HasSuffix(name, ".tofu") || strings.HasSuffix(name, ".tofu.json")
		if !config && name != stateName && name != manifestName {
			return nil
		}
		found = true
		if !entry.Type().IsRegular() {
			s.gaps["linked-file"]++
			return nil
		}
		dir := filepath.Dir(path)
		at, ok := folders[dir]
		if !ok {
			relative, err := filepath.Rel(resolved, dir)
			if err != nil {
				return errors.New("cannot name a folder below --" + s.name)
			}
			at = int32(len(s.roots)) //nolint:gosec // bounded by the number of folders
			folders[dir] = at
			s.roots = append(s.roots, root{name: filepath.ToSlash(relative)})
		}
		switch name {
		case manifestName:
			s.addManifest(path, at)
		case stateName:
			return s.addState(ctx, path, at)
		default:
			s.addConfig(path, at)
		}
		return nil
	})
	if err == nil && !found {
		s.gaps["empty-folder"]++
	}
	return err
}

// addStateFile reads a state that is not in an output folder.
func (s *side) addStateFile(ctx context.Context, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return InputError{"--" + s.name + "-state", err}
	}
	if info.IsDir() {
		return errors.New("--" + s.name + "-state must be a file; use --" + s.name + " for a folder")
	}
	s.roots = append(s.roots, root{file: true})
	return s.addState(ctx, path, int32(len(s.roots)-1)) //nolint:gosec // bounded by the number of flags
}

func (s *side) addState(ctx context.Context, path string, at int32) error {
	f, err := os.Open(path)
	if err != nil {
		s.gaps["unreadable-state"]++
		return nil
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil {
		if slices.ContainsFunc(s.opened, func(other os.FileInfo) bool { return os.SameFile(info, other) }) {
			return errors.New("the same state file is supplied twice for --" + s.name)
		}
		s.opened = append(s.opened, info)
	}
	first := len(s.objects)
	err = readState(ctx, bufio.NewReaderSize(f, 64<<10), func(o *object, dependencies []string) {
		o.root, o.typ, o.provider, o.filled = at, s.intern(o.typ), s.intern(o.provider), s.intern(o.filled)
		for _, address := range dependencies {
			s.references[place{at, address}]++
		}
		s.objects = append(s.objects, *o)
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.states++
	s.roots[at].stated = true
	if err != nil {
		// The part before the error is real, but absence proves nothing.
		s.gaps["unreadable-state"]++
		s.roots[at].unsure = true
	}
	for i := first; i < len(s.objects); i++ {
		o := &s.objects[i]
		if o.deposed {
			continue
		}
		if _, repeated := s.occupied[place{at, o.address}]; repeated {
			s.gaps["unreadable-state"]++
			continue
		}
		s.occupied[place{at, o.address}] = int32(i) //nolint:gosec // bounded by memory
	}
	return nil
}

func (s *side) addConfig(path string, at int32) {
	s.files++
	name := strings.TrimSuffix(filepath.Base(path), ".json")
	name = strings.TrimSuffix(strings.TrimSuffix(name, ".tf"), ".tofu")
	if name == "override" || strings.HasSuffix(name, "_override") {
		s.gaps["undecided-configuration"]++ // it changes blocks of other files
	}
	f, err := os.Open(path)
	if err != nil {
		s.gaps["unreadable-configuration"]++
		return
	}
	defer f.Close()
	read := readConfig
	if strings.HasSuffix(path, ".json") {
		read = readJSONConfig
	}
	if read(f, func(part *fragment) { s.add(part, at) }) != nil {
		s.gaps["unreadable-configuration"]++
	}
}

func (s *side) count(gap string, n int) {
	if n != 0 {
		s.gaps[gap] += n
	}
}

func (s *side) add(part *fragment, at int32) {
	s.count("modules-not-read", part.modules)
	s.count("undecided-configuration", part.unknown)
	for _, pair := range part.moved {
		s.moved[place{at, pair[0]}] = pair[1]
	}
	for _, block := range part.removed {
		s.removed[place{at, block.from}] = block.keep
	}
	for _, b := range part.imports {
		s.imports[place{at, b.to}] = b.ids
	}
	for _, address := range part.references {
		s.references[place{at, address}]++
	}
	for _, p := range part.providers {
		s.providers[requirement{source: p.source, version: p.version}] = true
		key := place{at, p.name}
		if known, ok := s.required[key]; ok && known.source != p.source {
			p.source = "" // Terraform refuses this.
		}
		s.required[key] = p
	}
	for _, r := range part.resources {
		if len(r.open) != 0 {
			s.gaps["undecided-configuration"]++
		}
		for _, names := range [][]string{r.ignored, r.open} {
			for i := range names {
				names[i] = s.intern(names[i])
			}
		}
		s.internValues(r.args)
		r.typ, r.provider, r.root = s.intern(r.typ), s.intern(r.provider), at
		key := place{at, r.typ + "." + r.name}
		if _, repeated := s.blocks[key]; repeated {
			s.gaps["repeated-address"]++
			continue
		}
		i := int32(len(s.resources)) //nolint:gosec // bounded by memory
		s.resources = append(s.resources, r)
		s.blocks[key] = i
		s.declared++
	}
}

// release drops what only the comparison of files needs. The checks of a plan
// read the objects, the addresses of the configuration and the folders.
func (s *side) release() {
	s.resources, s.anywhere, s.occupied, s.elsewhere, s.moved = nil, nil, nil, nil, nil
	s.imports, s.removed, s.references, s.required, s.names = nil, nil, nil, nil, nil
	s.stateless, s.unclear = nil, nil
}

// block returns the configuration of an object. A separate state file can
// belong to any folder that is the only one with the address.
//
//go:noinline
func (s *side) block(at int32, base string) (r *resourceBlock, unclear bool) {
	i, ok := s.blocks[place{at, base}]
	if !ok && s.roots[at].file {
		i, ok = s.anywhere[base]
	}
	if !ok {
		return nil, false
	}
	if i < 0 {
		return nil, true
	}
	return &s.resources[i], false
}

func (s *side) addManifest(path string, at int32) {
	s.manifests++
	data, err := os.ReadFile(path)
	var m struct {
		Version int               `json:"version"`
		Files   map[string]string `json:"sha256"`
		Shared  map[string]string `json:"shared_names"`
	}
	if err != nil || json.Unmarshal(data, &m) != nil || m.Version != 1 || len(m.Files) == 0 {
		s.gaps["unreadable-manifest"]++
		return
	}
	s.roots[at].shared = m.Shared
	for name := range m.Files {
		if !filepath.IsLocal(name) {
			s.gaps["unreadable-manifest"]++
			return
		}
		if _, err := os.Lstat(filepath.Join(filepath.Dir(path), name)); err != nil {
			s.gaps["missing-file"]++
		}
	}
}

// at returns the object with an address in a folder. The state of a folder can
// also be a separate file.
//
//go:noinline
func (s *side) at(folder int32, address string) (int32, bool) {
	if i, ok := s.occupied[place{folder, address}]; ok {
		return i, true
	}
	if r := &s.roots[folder]; r.file || r.stated {
		return 0, false
	}
	i, ok := s.elsewhere[address]
	return i, ok && i >= 0
}

// follow applies the moved blocks of a folder to an address, like Terraform: a
// block can name an instance, a resource or a module. It fails if they never end.
func (s *side) follow(at int32, address string) (to string, ok bool) {
	for range len(s.moved) + 1 {
		next := s.step(at, address)
		if next == "" {
			return address, true
		}
		address = next
	}
	return "", false
}

func (s *side) step(at int32, address string) string {
	if at < 0 || len(s.moved) == 0 {
		return ""
	}
	for end := len(address); end > 0; end = strings.LastIndexAny(address[:end], ".[") {
		if to, ok := s.moved[place{at, address[:end]}]; ok {
			return to + address[end:]
		}
	}
	return ""
}

// resolve finds the ID or the ARN that a reference in a folder has.
func (s *side) resolve(at int32) resolver {
	return func(text string) (uint64, bool) {
		dot := strings.LastIndexByte(text, '.')
		if dot < 0 {
			return 0, false
		}
		i, ok := s.at(at, text[:dot])
		if !ok {
			return 0, false
		}
		hash := uint64(0)
		switch text[dot+1:] {
		case "id":
			hash = s.objects[i].hashes[0]
		case "arn":
			hash = s.objects[i].hashes[1]
		}
		return hash, hash != 0
	}
}

// finish counts what the files of a side do not show about each other.
func (s *side) finish() {
	if slices.ContainsFunc(s.roots, func(r root) bool { return r.file }) {
		s.anywhere = make(map[string]int32, len(s.blocks))
		for key, i := range s.blocks {
			if _, repeated := s.anywhere[key.address]; repeated {
				i = -1
			}
			s.anywhere[key.address] = i
		}
	}
	owned := make(map[place]bool, len(s.objects))
	stated := make(map[string]int)
	for i := range s.objects {
		o := &s.objects[i]
		at := place{o.root, o.base}
		if s.roots[o.root].file && !o.deposed {
			if !owned[at] {
				stated[o.base]++
			}
			if _, repeated := s.elsewhere[o.address]; repeated {
				s.elsewhere[o.address] = -1
			} else {
				s.elsewhere[o.address] = int32(i)
			}
		}
		owned[at] = true
	}
	separate := make(map[int32]bool) // folders whose state is a separate file
	for key := range s.blocks {
		if !s.roots[key.root].stated && stated[key.address] == 1 {
			separate[key.root] = true
		}
	}
	for key := range s.blocks {
		root := &s.roots[key.root]
		switch files := stated[key.address]; {
		case owned[key]:
		case root.stated || files == 0:
			s.gaps["state-missing"]++
			root.unsure = root.unsure || !root.stated && !separate[key.root]
			s.stateless = append(s.stateless, key)
		case files > 1:
			s.gaps["ambiguous-address"]++
			root.unsure = true
			s.unclear = append(s.unclear, key)
		}
	}
	for _, info := range s.ignored {
		if !slices.ContainsFunc(s.opened, func(other os.FileInfo) bool { return os.SameFile(info, other) }) {
			s.gaps["ignored-state"]++
		}
	}
	for i := range s.objects {
		o := &s.objects[i]
		if o.deposed {
			continue
		}
		if o.key == (digest{}) {
			s.gaps["no-identity"]++
			s.roots[o.root].unsure = true
		}
		if r, unclear := s.block(o.root, o.base); unclear {
			s.gaps["ambiguous-address"]++
			s.roots[o.root].unsure = true
		} else if r == nil {
			s.gaps["configuration-missing"]++
		}
	}
}

// An outcome is what "import --report-format outcome" writes.
type outcome struct {
	Limits []struct {
		Code string `json:"code"`
	} `json:"limits"`
	Version     int    `json:"version"`
	Terraformer string `json:"terraformer"`
	Complete    *bool  `json:"complete"`
	Published   *bool  `json:"published"`
	Scopes      []struct {
		Complete bool            `json:"complete"`
		Reasons  []outcomeReason `json:"reasons"`
		Services []struct {
			Status   string          `json:"status"`
			Complete bool            `json:"complete"`
			Reasons  []outcomeReason `json:"reasons"`
		} `json:"services"`
	} `json:"scopes"`
}

// incomplete reports that something is missing that nobody expects. The skips
// of --strict-accept do not make an import complete, but the user knows them.
func (o *outcome) incomplete() bool {
	if o.Published != nil && !*o.Published {
		return true
	}
	if *o.Complete {
		return false
	}
	for _, limit := range o.Limits {
		if limit.Code == "stopped-early" {
			return true
		}
	}
	accepted := false // by any part, or the outcome does not say what is missing
	known := func(complete bool, reasons []outcomeReason) bool {
		for _, reason := range reasons {
			if !reason.Expected && !reason.Accepted {
				return false
			}
			complete = complete || reason.Accepted
			accepted = accepted || reason.Accepted
		}
		return complete
	}
	for _, scope := range o.Scopes {
		whole := scope.Complete
		for _, service := range scope.Services {
			if service.Status != "published" || !known(service.Complete, service.Reasons) {
				return true
			}
			whole = whole || !service.Complete
		}
		if !known(whole, scope.Reasons) {
			return true
		}
	}
	return !accepted
}

type outcomeReason struct {
	Expected bool   `json:"expected"`
	Accepted bool   `json:"accepted"`
	Code     string `json:"code"`
	Effect   string `json:"effect"`
	Type     string `json:"type"`
}

func readOutcome(path string) (outcome, error) {
	var o outcome
	f, err := os.Open(path)
	if err != nil {
		return o, InputError{"--outcome", err}
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	if dec.Decode(&o) != nil || o.Version != 1 || o.Complete == nil || o.Scopes == nil {
		return outcome{}, nil
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return outcome{}, nil
	}
	return o, nil
}

// contains is slices.Contains without a copy of its loop in each caller. Every
// released binary has this package.
//
//go:noinline
func contains(list []string, text string) bool { return slices.Contains(list, text) }
