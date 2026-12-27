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
}

// A side is one version of the output.
type side struct {
	name       string
	roots      []root
	objects    []object
	resources  []resourceBlock
	blocks     map[place]int32
	anywhere   map[string]int32 // the only block with an address, or -1
	occupied   map[place]int32  // objects by address
	moved      map[place]string
	removed    map[place]bool
	references map[place]int
	providers  map[[2]string]bool
	gaps       map[string]int
	files      int // configuration files
	states     int
	manifests  int
	opened     []os.FileInfo
	names      map[string]string
}

func newSide(name string) *side {
	return &side{name: name, blocks: make(map[place]int32), anywhere: make(map[string]int32), occupied: make(map[place]int32),
		moved: make(map[place]string), removed: make(map[place]bool), references: make(map[place]int),
		providers: make(map[[2]string]bool), gaps: make(map[string]int), names: make(map[string]string)}
}

func (s *side) supplied() bool { return s.files+s.states+len(s.gaps) != 0 }

// intern keeps one copy of the few type and argument names.
func (s *side) intern(name string) string {
	if known, ok := s.names[name]; ok {
		return known
	}
	name = strings.Clone(name)
	s.names[name] = name
	return name
}

// addFolder reads every folder below the given one. Links are not followed.
func (s *side) addFolder(ctx context.Context, path string) error {
	resolved, err := filepath.EvalSymlinks(path)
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
			return nil
		}
		name := entry.Name()
		if entry.IsDir() {
			switch {
			case name == journalName:
				s.gaps["interrupted-publication"]++
				return fs.SkipDir
			case path != resolved && strings.HasPrefix(name, "."):
				return fs.SkipDir
			}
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
				return err
			}
			at = int32(len(s.roots)) //nolint:gosec // bounded by the number of folders
			folders[dir] = at
			s.roots = append(s.roots, root{name: filepath.ToSlash(relative)})
		}
		switch {
		case name == manifestName:
			s.addManifest(path, at)
		case name == stateName:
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
		o.root, o.typ = at, s.intern(o.typ)
		for _, address := range dependencies {
			s.references[place{at, address}]++
		}
		s.objects = append(s.objects, *o)
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.states++
	if err != nil {
		// The part before the error is real, but absence proves nothing.
		s.gaps["unreadable-state"]++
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
	for _, address := range part.removed {
		s.removed[place{at, address}] = true
	}
	for _, address := range part.references {
		s.references[place{at, address}]++
	}
	for _, p := range part.providers {
		s.providers[p] = true
	}
	for _, r := range part.resources {
		if len(r.open) != 0 {
			s.gaps["undecided-configuration"]++
		}
		for _, names := range [][]string{r.args, r.ignored, r.open} {
			for i := range names {
				names[i] = s.intern(names[i])
			}
		}
		r.typ = s.intern(r.typ)
		key := place{at, r.typ + "." + r.name}
		if _, repeated := s.blocks[key]; repeated {
			s.gaps["repeated-address"]++
			continue
		}
		i := int32(len(s.resources)) //nolint:gosec // bounded by memory
		s.resources = append(s.resources, r)
		s.blocks[key] = i
		if _, repeated := s.anywhere[key.address]; repeated {
			i = -1
		}
		s.anywhere[key.address] = i
	}
}

// block returns the configuration of an object. A separate state file can
// belong to any folder that is the only one with the address.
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

// finish counts what the files of a side do not show about each other.
func (s *side) finish() {
	files := slices.ContainsFunc(s.roots, func(r root) bool { return r.file })
	stated := make(map[string]bool)
	if files {
		for i := range s.objects {
			if s.roots[s.objects[i].root].file {
				stated[s.objects[i].base] = true
			}
		}
	}
	owned := make(map[place]bool, len(s.objects))
	for i := range s.objects {
		owned[place{s.objects[i].root, s.objects[i].base}] = true
	}
	for key := range s.blocks {
		if !owned[key] && !stated[key.address] {
			s.gaps["state-missing"]++
		}
	}
	for i := range s.objects {
		o := &s.objects[i]
		if o.deposed {
			continue
		}
		if o.key == (digest{}) {
			s.gaps["no-identity"]++
		}
		if r, unclear := s.block(o.root, o.base); unclear {
			s.gaps["ambiguous-address"]++
		} else if r == nil {
			s.gaps["configuration-missing"]++
		}
	}
}

// An outcome is what "import --report-format outcome" writes.
type outcome struct {
	Version     int    `json:"version"`
	Terraformer string `json:"terraformer"`
	Complete    *bool  `json:"complete"`
	Scopes      []struct {
		Reasons  []outcomeReason `json:"reasons"`
		Services []struct {
			Reasons []outcomeReason `json:"reasons"`
		} `json:"services"`
	} `json:"scopes"`
}

type outcomeReason struct {
	Code   string `json:"code"`
	Effect string `json:"effect"`
	Type   string `json:"type"`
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
