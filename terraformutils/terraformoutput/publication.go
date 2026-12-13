// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	manifestName = ".terraformer-manifest.json"
	journal      = ".terraformer-publish"
	staged       = journal + "/new/"
	backup       = journal + "/old/"
	stateName    = "terraform.tfstate"
)

// Generation renders one destination. Render writes configuration to the
// private staging directory and returns state for that same configuration.
type Generation struct {
	Path   string
	Owner  string
	Counts map[string]int
	Render func(stage string) ([]byte, error)
}

type manifest struct {
	Version int               `json:"version"`
	Owner   string            `json:"owner"`
	Counts  map[string]int    `json:"resources"`
	Files   map[string]string `json:"sha256"`
	Remote  string            `json:"remote_state_sha256,omitempty"`
}

// CheckReplacement applies the same protection to saved plans and imports,
// including a single unexpectedly empty service in an otherwise full module.
func CheckReplacement(oldOwner, owner string, old, next map[string]int) error {
	if oldOwner != owner || len(old) != len(next) {
		return errors.New("output belongs to a different import scope; use a separate destination")
	}
	for service, count := range old {
		n, ok := next[service]
		if !ok || count < 0 || (count > 0 && n == 0) {
			return fmt.Errorf("refusing missing or empty replacement of service %q; use a separate destination", service)
		}
	}
	return nil
}

type transaction struct {
	root    *os.Root
	old     manifest
	next    manifest
	applied []string
	remote  *remoteState
	newData bool
	retain  bool
}

// Publish validates every destination before changing any of them. Each file
// replacement is atomic, not the group: on error unwind in reverse order. A
// process interruption leaves the exclusive journal and old files in place;
// never guess whether it is safe to take over another writer's journal.
func Publish(ctx context.Context, generations []Generation, bucket *BucketState) (err error) {
	var transactions []*transaction
	var client io.Closer
	committed := false
	defer func() {
		if !committed {
			for _, tx := range slices.Backward(transactions) {
				if rollbackErr := tx.rollback(ctx); rollbackErr != nil {
					tx.retain = true
					err = errors.Join(err, fmt.Errorf("rollback failed; recover from %s: %w", filepath.Join(tx.root.Name(), journal), rollbackErr))
				}
			}
		}
		if client != nil {
			err = errors.Join(err, client.Close())
		}
		for _, tx := range transactions {
			if !tx.retain {
				err = errors.Join(err, tx.root.RemoveAll(journal))
			}
			err = errors.Join(err, tx.root.Close())
		}
	}()
	for _, g := range generations {
		for _, part := range strings.Split(filepath.ToSlash(filepath.Clean(g.Path)), "/") {
			if strings.EqualFold(part, journal) {
				return fmt.Errorf("destination cannot be inside an import journal: %s", g.Path)
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		tx, err := begin(g.Path)
		if err != nil {
			return err
		}
		transactions = append(transactions, tx)
		if err := tx.prepare(g, bucket != nil); err != nil {
			return fmt.Errorf("preparing %s: %w", g.Path, err)
		}
	}
	if bucket != nil {
		client, err = bucket.prepare(ctx, transactions)
		if err != nil {
			return err
		}
	}
	for _, tx := range transactions {
		if err := tx.commit(ctx); err != nil {
			return fmt.Errorf("publishing %s: %w", tx.root.Name(), err)
		}
	}
	for _, tx := range transactions {
		if tx.remote != nil {
			if err := tx.remote.upload(ctx, tx.root); err != nil {
				return fmt.Errorf("publishing remote state for %s: %w", tx.root.Name(), err)
			}
		}
	}
	committed = true
	return nil
}

func begin(path string) (*transaction, error) {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	if err := root.Mkdir(journal, 0o700); err != nil {
		_ = root.Close()
		return nil, fmt.Errorf("cannot reserve %s; check for an active or interrupted import before recovering its old files: %w", filepath.Join(path, journal), err)
	}
	return &transaction{root: root}, nil
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func generatedName(name string) bool {
	if file, ok := strings.CutPrefix(name, "data/"); ok {
		return validDataName(file)
	}
	return validDataName(name) && (name == stateName || strings.HasSuffix(name, ".tf") || strings.HasSuffix(name, ".tf.json"))
}

func (tx *transaction) prepare(g Generation, remote bool) error {
	root := tx.root
	if err := root.Mkdir(staged, 0o700); err != nil {
		return err
	}
	if err := root.MkdirAll(backup+"data", 0o700); err != nil {
		return err
	}
	if info, err := root.Lstat(manifestName); err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("not a regular output manifest")
		}
		data, err := root.ReadFile(manifestName)
		if err != nil {
			return err
		}
		if json.Unmarshal(data, &tx.old) != nil || tx.old.Version != 1 || len(tx.old.Files) == 0 || (tx.old.Remote != "") != remote {
			return errors.New("invalid or incompatible output manifest")
		}
		if err := CheckReplacement(tx.old.Owner, g.Owner, tx.old.Counts, g.Counts); err != nil {
			return err
		}
		for name := range tx.old.Files {
			if !generatedName(name) {
				return fmt.Errorf("invalid manifest path %q", name)
			}
		}
		tx.old.Files[manifestName] = digest(data)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	stage := filepath.Join(g.Path, staged)
	state, err := g.Render(stage)
	if err != nil {
		return err
	}
	if err := PrintFile(filepath.Join(stage, stateName), state); err != nil {
		return err
	}
	tx.next = manifest{Version: 1, Owner: g.Owner, Counts: g.Counts, Files: make(map[string]string)}
	if err := tx.next.validate(stage, state); err != nil {
		return err
	}
	if remote {
		if _, err := root.Lstat(stateName); !errors.Is(err, fs.ErrNotExist) {
			return errors.New("cannot publish remote state over an existing local state")
		}
		tx.next.Remote = digest(state)
	} else {
		tx.next.Files[stateName] = digest(state)
	}
	data, err := json.MarshalIndent(tx.next, "", "  ")
	if err != nil {
		return err
	}
	if err := root.WriteFile(staged+manifestName, data, 0o600); err != nil {
		return err
	}
	tx.next.Files[manifestName] = digest(data)

	// No destination files change while staging. Backups are hard links in
	// the same filesystem; a modified or missing tracked file fails closed.
	if hasData(tx.old.Files) || hasData(tx.next.Files) {
		if info, err := root.Lstat("data"); err == nil && !info.IsDir() {
			return errors.New("unsafe output data directory")
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	for name, hash := range tx.old.Files {
		if err := tx.verify(name, hash); err != nil {
			return err
		}
		if err := root.Link(name, backup+name); err != nil {
			return err
		}
	}
	for name := range tx.next.Files {
		if _, tracked := tx.old.Files[name]; !tracked {
			if _, err := root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("refusing to overwrite unmanaged file %s; use a separate destination", name)
			}
		}
	}
	return nil
}

func hasData(files map[string]string) bool {
	for name := range files {
		if strings.HasPrefix(name, "data/") {
			return true
		}
	}
	return false
}

func (tx *transaction) verify(name, hash string) error {
	info, err := tx.root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular output file: %s", name)
	}
	f, err := tx.root.Open(name)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != hash {
		return fmt.Errorf("refusing to replace modified file %s", name)
	}
	return nil
}

func (tx *transaction) commit(ctx context.Context) error {
	if hasData(tx.next.Files) {
		if err := tx.root.Mkdir("data", 0o700); err == nil {
			tx.newData = true
		} else if !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	names := slices.Sorted(maps.Keys(tx.next.Files))
	names = slices.DeleteFunc(names, func(name string) bool { return name == manifestName })
	for name := range tx.old.Files {
		if _, keep := tx.next.Files[name]; !keep {
			names = append(names, name)
		}
	}
	for _, name := range append(names, manifestName) {
		if err := ctx.Err(); err != nil {
			return err
		}
		var err error
		if hash, exists := tx.old.Files[name]; exists {
			if err := tx.verify(name, hash); err != nil {
				return err
			}
			if _, keep := tx.next.Files[name]; keep {
				err = tx.root.Rename(staged+name, name)
			} else {
				err = tx.root.Remove(name)
			}
		} else {
			// Link, unlike Rename, cannot overwrite a newly arrived user file.
			err = tx.root.Link(staged+name, name)
		}
		if err != nil {
			return err
		}
		tx.applied = append(tx.applied, name)
	}
	return nil
}

func (tx *transaction) rollback(ctx context.Context) error {
	var result error
	if tx.remote != nil {
		result = tx.remote.rollback(ctx, tx.root)
	}
	for _, name := range slices.Backward(tx.applied) {
		_, tracked := tx.old.Files[name]
		if hash, written := tx.next.Files[name]; written {
			if err := tx.verify(name, hash); err != nil {
				result = errors.Join(result, err)
				continue
			}
			if tracked {
				result = errors.Join(result, tx.root.Rename(backup+name, name))
			} else {
				result = errors.Join(result, tx.root.Remove(name))
			}
		} else {
			result = errors.Join(result, tx.root.Link(backup+name, name))
		}
	}
	if tx.newData {
		result = errors.Join(result, tx.root.Remove("data"))
	}
	return result
}
