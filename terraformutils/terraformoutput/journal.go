// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/gofrs/flock"
)

const (
	lockFile       = journal + ".lock"
	intentFile     = journal + "/intent.json"
	pendingFile    = journal + "/pending.json"
	committedFile  = journal + ".committed.json"
	rolledBackFile = journal + ".rolled-back.json"
)

// The leader lists the group. Each member identifies that same leader and batch.
// Paths in a record are evidence, not authorization to open another directory.
type intent struct {
	ID     string       `json:"batch"`
	Leader string       `json:"leader"`
	Path   string       `json:"path"`
	Paths  []string     `json:"paths,omitempty"`
	Old    manifest     `json:"old"`
	Next   manifest     `json:"next"`
	Remote *remoteState `json:"gcs,omitempty"`
}

func begin(path string) (*transaction, error) {
	if err := checkDestination(path); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return nil, err
	}
	tx, err := reserve(path, true)
	if err != nil {
		return nil, err
	}
	if err := tx.load(); err != nil {
		return nil, errors.Join(fmt.Errorf("checking publication journal at %s: %w", path, err), tx.close())
	}
	if tx.phase != "" {
		if tx.phase == committedFile {
			err = fmt.Errorf("output at %s is committed and live; run terraformer recover with %q for cleanup only", path, tx.Paths)
		} else {
			err = fmt.Errorf("journal at %s belongs to a batch led by %s; run terraformer recover with the original output paths", path, tx.Leader)
		}
		return nil, errors.Join(err, tx.close())
	}
	if err := tx.root.Mkdir(journal, 0o700); err != nil {
		return nil, errors.Join(err, tx.close())
	}
	return tx, nil
}

func checkDestination(path string) error {
	for _, part := range strings.Split(filepath.ToSlash(filepath.Clean(path)), "/") {
		if strings.EqualFold(part, journal) {
			return fmt.Errorf("destination cannot be inside an import journal: %s", path)
		}
	}
	return nil
}

// Keep the lock inode outside the removable journal. Unlinking a lock file can
// let a second writer lock a different inode while the first is still active.
func reserve(path string, create bool) (*transaction, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	if err := checkDestination(resolved); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	tx := &transaction{root: root, lock: flock.New(filepath.Join(path, lockFile), flock.SetFlag(os.O_RDWR))}
	if err := tx.tryLock(create); err != nil {
		return nil, errors.Join(fmt.Errorf("cannot reserve %s: %w", path, err), tx.close())
	}
	return tx, nil
}

func (tx *transaction) tryLock(create bool) error {
	before, err := tx.root.Lstat(lockFile)
	if create && errors.Is(err, fs.ErrNotExist) {
		f, createErr := tx.root.OpenFile(lockFile, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if createErr != nil {
			return createErr
		}
		if err := f.Close(); err != nil {
			return err
		}
		before, err = tx.root.Lstat(lockFile)
	}
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() || before.Size() != 0 {
		return errors.New("unsafe publication lock")
	}
	locked, err := tx.lock.TryLock()
	if err != nil {
		return err
	}
	if !locked {
		return errors.New("an import or recovery is already active")
	}
	held, err := tx.lock.Stat()
	if err != nil || !os.SameFile(before, held) {
		return errors.New("publication lock changed")
	}
	return nil
}

func (tx *transaction) close() error { return errors.Join(tx.lock.Close(), tx.root.Close()) }

func closeTransactions(transactions []*transaction) error {
	var err error
	for _, tx := range transactions {
		err = errors.Join(err, tx.close())
	}
	return err
}

func (tx *transaction) openRegular(name string) (*os.File, error) {
	info, err := tx.root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular output file: %s", name)
	}
	f, err := tx.root.Open(name)
	if err != nil {
		return nil, err
	}
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		return nil, errors.Join(fmt.Errorf("output file changed: %s", name), err, f.Close())
	}
	return f, nil
}

func (tx *transaction) syncDir(name string) error {
	info, err := tx.root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("unsafe output directory %s", name)
	}
	if runtime.GOOS == "windows" { // Windows cannot FlushFileBuffers on a directory.
		return nil
	}
	dir, err := tx.root.Open(name)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

func (tx *transaction) syncOutput() error {
	if hasData(tx.Old.Files) || hasData(tx.Next.Files) {
		if err := tx.syncDir("data"); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return tx.syncDir(".")
}

func (tx *transaction) syncStaged(name string) error {
	f, err := tx.openRegular(staged + name)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func (tx *transaction) prepareJournal() error {
	// Finish every staged write before the intent can become durable.
	if runtime.GOOS != "windows" {
		for name := range tx.Next.Files {
			if err := tx.syncStaged(name); err != nil {
				return err
			}
		}
		if tx.Remote != nil {
			// Bucket state is staged but is not a local manifest entry.
			if err := tx.syncStaged(stateName); err != nil {
				return err
			}
		}
	}
	// Back up independent bytes only when the batch needs publication.
	// A writer may still hold the old inode open after we replace it.
	for name, hash := range tx.Old.Files {
		if err := tx.copyBackup(name, hash); err != nil {
			return err
		}
	}
	if hasData(tx.Next.Files) {
		if err := tx.syncDir(staged + "data"); err != nil {
			return err
		}
	}
	for _, dir := range []string{backup + "data", filepath.Clean(backup), filepath.Clean(staged)} {
		if err := tx.syncDir(dir); err != nil {
			return err
		}
	}
	if err := tx.save(); err != nil {
		return err
	}
	return tx.syncDir(".")
}

// Never truncate the last durable intent, even while confirming an upload.
func (tx *transaction) save() error {
	f, err := tx.root.OpenFile(pendingFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(tx.intent)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := tx.root.Rename(pendingFile, intentFile); err != nil {
		return err
	}
	tx.phase = intentFile
	return tx.syncDir(journal)
}

// Installing the decision outside the journal is the commit point. It cannot
// be lost to a partial journal deletion. After the link, even a sync failure
// must retain the journals for cleanup, never start a competing rollback.
func (tx *transaction) decide(phase string) error {
	if err := tx.root.Link(intentFile, phase); err != nil {
		return err
	}
	tx.phase = phase
	return tx.syncDir(".")
}

// Clean the leader last: a failure in any member must leave the authoritative
// decision in place. Remove only our payload, and the phase record last.
func cleanup(transactions []*transaction) error {
	for _, tx := range slices.Backward(transactions) {
		if err := tx.discard(); err != nil {
			return fmt.Errorf("cleaning %s: %w", tx.root.Name(), err)
		}
	}
	return nil
}

func (tx *transaction) discard() error {
	info, err := tx.root.Lstat(journal)
	if err == nil {
		if !info.IsDir() {
			return errors.New("unsafe publication journal")
		}
		if err := tx.removeJournal(); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := tx.syncDir("."); err != nil {
		return err
	}
	if tx.phase == committedFile || tx.phase == rolledBackFile {
		if err := tx.root.Remove(tx.phase); err != nil {
			return err
		}
		return tx.syncDir(".")
	}
	return nil
}

func (tx *transaction) removeJournal() error {
	for _, path := range []string{filepath.Clean(staged), filepath.Clean(backup)} {
		if err := tx.root.RemoveAll(path); err != nil {
			return err
		}
	}
	if err := tx.root.Remove(pendingFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	entries, err := fs.ReadDir(tx.root.FS(), journal)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if journal+"/"+entry.Name() != intentFile {
			return fmt.Errorf("unexpected file in publication journal: %s", entry.Name())
		}
	}
	if len(entries) > 0 {
		if err := tx.root.Remove(intentFile); err != nil {
			return err
		}
	}
	return tx.root.Remove(journal)
}
