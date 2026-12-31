// SPDX-License-Identifier: Apache-2.0

package review

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/openpath"
)

// docs/schemas/assess-manifest-v1.schema.json describes these fields.
type assessSide struct {
	Inventory  string   `json:"inventory"`
	States     []string `json:"states"`
	Bindings   []string `json:"bindings"`
	Workspaces string   `json:"workspaces"`
	Context    []string `json:"context"`
}

type assessManifest struct {
	Version     int        `json:"version"`
	Source      assessSide `json:"source"`
	Destination assessSide `json:"destination"`
	Mapping     string     `json:"mapping"`
	Policy      string     `json:"policy"`
	Previous    string     `json:"previous"`
	History     []string   `json:"history"`

	files []listedFile
}

type listedFile struct{ key, path string }

const (
	sideKeys     = "inventory, states, bindings, workspaces, context"
	manifestKeys = "version, source, destination, mapping, policy, previous, history"
)

// readManifest opens no evidence. It also returns the optional keys that were
// left out or empty.
func readManifest(path string) (assessManifest, []string, error) {
	var m assessManifest
	f, err := os.Open(path)
	if err != nil {
		return m, nil, errors.New("cannot open --manifest: " + fileProblem(err))
	}
	defer f.Close()
	var raw bytes.Buffer
	if inventory.Decode(io.TeeReader(f, &raw), &m) != nil {
		return m, nil, explainManifest(raw.Bytes())
	}
	if m.Version != 1 {
		return m, nil, errors.New(`manifest version: this command reads version 1; set "version": 1`)
	}
	// Systems treat ".." after a link differently, so neither the manifest's
	// directory nor a listed path may be simplified as text.
	dir, name := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	if dir, err = openpath.Resolve(dir); err != nil {
		return m, nil, errors.New("cannot open --manifest: " + fileProblem(err))
	}
	// Windows changes more than that in a path, for example dots at the end of
	// a name. The evidence must come from the folder of the opened file.
	if runtime.GOOS == "windows" {
		opened, err := f.Stat()
		if err != nil {
			return m, nil, errors.New("cannot open --manifest: " + fileProblem(err))
		}
		if there, err := os.Stat(dir + string(filepath.Separator) + name); err != nil || !os.SameFile(opened, there) {
			return m, nil, errors.New("cannot open --manifest: its folder is not clear; use its full path without links")
		}
	}
	resolve := func(key string, file *string) {
		if *file == "" {
			return
		}
		if !filepath.IsAbs(*file) {
			*file = dir + string(filepath.Separator) + *file
		}
		m.files = append(m.files, listedFile{key, *file})
	}
	var missing []string
	for _, s := range []struct {
		name string
		*assessSide
	}{{"source", &m.Source}, {"destination", &m.Destination}} {
		if s.Inventory == "" {
			return m, nil, errors.New("manifest " + s.name + `.inventory: required; name the file that "terraformer inventory aws" wrote for this side`)
		}
		if len(s.States) == 0 && (len(s.Bindings) > 0 || s.Workspaces != "") {
			return m, nil, errors.New("manifest " + s.name + ".states: required by bindings or workspaces; list the state files that they describe")
		}
		if len(s.Bindings) > 0 && s.Workspaces != "" {
			return m, nil, errors.New("manifest " + s.name + ".bindings: cannot be combined with workspaces; remove one of them")
		}
		resolve(s.name+".inventory", &s.Inventory)
		for _, list := range []struct {
			key   string
			files []string
		}{{"states", s.States}, {"context", s.Context}} {
			if i := slices.Index(list.files, ""); i >= 0 {
				return m, nil, fmt.Errorf("manifest %s.%s, entry %d: empty file name; name a file or remove the entry", s.name, list.key, i+1)
			}
			for i := range list.files {
				resolve(fmt.Sprintf("%s.%s, entry %d", s.name, list.key, i+1), &list.files[i])
			}
			if len(list.files) == 0 {
				missing = append(missing, s.name+"."+list.key)
			}
		}
		if len(s.Bindings) == 0 {
			missing = append(missing, s.name+".bindings")
		}
		if s.Workspaces == "" {
			missing = append(missing, s.name+".workspaces")
		}
		resolve(s.name+".workspaces", &s.Workspaces)
	}
	for _, file := range []struct {
		key  string
		path *string
	}{{"mapping", &m.Mapping}, {"policy", &m.Policy}, {"previous", &m.Previous}} {
		if *file.path == "" {
			missing = append(missing, file.key)
		}
		resolve(file.key, file.path)
	}
	if len(m.History) > 0 && m.Previous == "" {
		return m, nil, errors.New("manifest history: requires previous; history lists the reviews before that one, oldest first")
	}
	if i := slices.Index(m.History, ""); i >= 0 {
		return m, nil, fmt.Errorf("manifest history, entry %d: empty file name; name a file or remove the entry", i+1)
	}
	for i := range m.History {
		resolve(fmt.Sprintf("history, entry %d", i+1), &m.History[i])
	}
	return m, missing, nil
}

// checkFiles reports every unreadable file at once, so that an adapted example
// needs one correction instead of one for each key.
func (m *assessManifest) checkFiles() error {
	var problems []string
	for _, f := range m.files {
		if problem := checkFile(f.path); problem != "" {
			problems = append(problems, f.key+": "+problem)
		}
	}
	if len(problems) == 0 {
		return nil
	}
	return errors.New("manifest " + strings.Join(problems, "; ") +
		"; paths are relative to the directory that contains the manifest, and ~ and variables are not expanded")
}

// checkFile describes what stops a listed file from being read. It does not
// open pipes, whose content can be read only once.
func checkFile(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return fileProblem(err)
	}
	if info.IsDir() {
		return "is a directory, not a file"
	}
	if info.Mode().IsRegular() {
		f, err := os.Open(path)
		if err != nil {
			return fileProblem(err)
		}
		f.Close()
	}
	return ""
}

// fileProblem leaves out the path that the system quotes.
func fileProblem(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "file not found"
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	}
	return "file cannot be read"
}

var errNull = errors.New("null value")

var rejectNull = json.UnmarshalFromFunc(func(d *jsontext.Decoder, _ any) error {
	if d.PeekKind() == jsontext.KindNull {
		return errNull
	}
	return errors.ErrUnsupported
})

// explainManifest repeats a failed decode to find the reason. It names only
// keys that this command defines, because any other text may be private.
func explainManifest(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return errors.New("manifest: the file is empty; see assess --help for the smallest manifest")
	}
	for _, mark := range []string{"\xef\xbb\xbf", "\xff\xfe", "\xfe\xff"} {
		if bytes.HasPrefix(data, []byte(mark)) {
			return errors.New("manifest: the file is not plain UTF-8; save it as UTF-8 without a byte order mark")
		}
	}
	var m assessManifest
	err := json.Unmarshal(data, &m, json.RejectUnknownMembers(true), json.WithUnmarshalers(rejectNull))
	fail := func(pointer jsontext.Pointer, offset int64, message string) error {
		line := 1 + bytes.Count(data[:min(offset, int64(len(data)))], []byte("\n"))
		where := manifestKey(pointer)
		if where != "" {
			where = " " + where
		}
		return fmt.Errorf("manifest%s: line %d: %s", where, line, message)
	}
	if syntax, ok := errors.AsType[*jsontext.SyntacticError](err); ok {
		if errors.Is(err, jsontext.ErrDuplicateName) {
			return fail(syntax.JSONPointer, syntax.ByteOffset, "repeated key; keep one of them")
		}
		return fail("", syntax.ByteOffset, "invalid JSON; look for a missing or extra comma, quote or bracket, a comment, or a single backslash in a path")
	}
	semantic, ok := errors.AsType[*json.SemanticError](err)
	if !ok {
		return errors.New("manifest: too large or too many entries")
	}
	at := semantic.JSONPointer
	if errors.Is(err, json.ErrUnknownName) {
		allowed := manifestKeys
		if at.Parent() != "" {
			allowed = sideKeys
		}
		return fail(at.Parent(), semantic.ByteOffset, "unknown key; the allowed keys, in lower case, are "+allowed)
	}
	if errors.Is(err, errNull) {
		return fail(at, semantic.ByteOffset, "null is not a value here; remove the key or give it a value")
	}
	want := "a file name in quotes"
	switch at.LastToken() {
	case "":
		want = "an object in braces"
	case "source", "destination":
		want = `an object in braces, such as {"inventory": "FILE"}`
	case "version":
		want = "the number 1 without quotes"
	case "states", "context", "history":
		want = `a list of file names, such as ["FILE"]`
	case "bindings":
		want = `a list, such as ["1:aws:ACCOUNT:REGION"]`
	}
	return fail(at, semantic.ByteOffset, "wrong type; expected "+want)
}

// manifestKey names a position by known keys and list entries only.
func manifestKey(at jsontext.Pointer) string {
	known := strings.Split(manifestKeys+", "+sideKeys, ", ")
	key := ""
	for token := range at.Tokens() {
		n, err := strconv.Atoi(token)
		switch {
		case err == nil:
			key += ", entry " + strconv.Itoa(n+1)
		case !slices.Contains(known, token):
			return key
		case key == "":
			key = token
		default:
			key += "." + token
		}
	}
	return key
}

// The shared review builder names migration-review flags in its messages.
var flagKeys = strings.NewReplacer(
	"--destination-workspaces", "destination.workspaces", "--destination-bind", "destination.bindings",
	"--destination-state", "destination.states", "--workspaces", "source.workspaces", "--bind", "source.bindings",
	"--state", "source.states", "--mapping", "mapping", "--policy", "policy")

const (
	inventoryFix = `use a file written by "terraformer inventory aws", not a state or a report`
	bindingFix   = `add "N:aws:ACCOUNT:REGION" for each state, where N is its position in states, starting at 1`
)

// evidenceFixes says what each key expects.
var evidenceFixes = map[string]string{
	"inventory":  inventoryFix,
	"context":    inventoryFix,
	"states":     `use the output of "terraform state pull" from one workspace per file`,
	"bindings":   bindingFix + ", with the account and region of the inventory",
	"workspaces": "docs/adoption.md shows the format",
	"mapping":    `"left" is the source and "right" is the destination; docs/comparison.md shows the format`,
	"policy":     "docs/migration-review.md shows the format",
	"previous":   "use a file that assess wrote with --private-report",
	"history":    "use files that assess wrote with --private-report, from the oldest to the newest",
}

// manifestError keeps the builder's message and adds the key and the fix.
func manifestError(err error) error {
	message := strings.TrimPrefix(flagKeys.Replace(err.Error()), "destination: ")
	input, ok := errors.AsType[inputError](err)
	if !ok {
		switch message {
		case "overlapping inventory collections":
			return errors.New("manifest context: " + message + "; no two files of one side may cover the same account, region and resource type")
		case "cannot compare global and regional snapshots":
			return errors.New("manifest source.inventory and destination.inventory: " + message + "; use two regional or two global inventories")
		}
		return errors.New("manifest evidence: " + message)
	}
	side, name, nested := strings.Cut(input.key, ".")
	if !nested {
		side, name = "", input.key
	} else {
		side += "."
	}
	name, entry, _ := strings.Cut(name, ",")
	fix := evidenceFixes[name]
	if name == "states" {
		// The builder reads states together with what describes them.
		var described interface{ InvalidMapping() }
		switch {
		case errors.As(err, &described), strings.HasPrefix(message, "unbound provider"):
			name = "workspaces"
			fix = evidenceFixes[name]
		case strings.HasPrefix(message, "expected unique "+side+"bindings"):
			name = "bindings"
			fix = evidenceFixes[name]
		case strings.Contains(message, "requires "+side+"bindings"):
			fix = bindingFix
		case strings.Contains(message, "does not match reviewed workspace"):
			fix = "find out why the state was replaced, then update its lineage in workspaces"
		}
	}
	key := side + name
	if entry != "" {
		key += "," + entry
	}
	// Other messages with a semicolon already end with a fix.
	if fix != inventoryFix && strings.Contains(message, ";") {
		return fmt.Errorf("manifest %s: %s", key, message)
	}
	return fmt.Errorf("manifest %s: %s; %s", key, message, fix)
}

// locate finds which of several context files was rejected.
func (m *assessManifest) locate(err error) error {
	input, ok := errors.AsType[inputError](err)
	files := map[string][]string{"source.context": m.Source.Context, "destination.context": m.Destination.Context}[input.key]
	if !ok || len(files) < 2 {
		return err
	}
	for i, path := range files {
		// A pipe was already read. Opening it again could wait forever.
		if info, statErr := os.Stat(path); statErr != nil || !info.Mode().IsRegular() {
			continue
		}
		if _, problem := readMigrationSnapshot(path); problem != nil {
			return inputError{fmt.Sprintf("%s, entry %d", input.key, i+1), problem}
		}
	}
	return err
}
