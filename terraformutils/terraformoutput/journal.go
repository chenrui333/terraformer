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
	"syscall"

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

// ResolveDestination returns one name for a destination, whichever path leads to
// it. Resolve the existing prefix before MkdirAll: a symlink can lead into
// another generation's data or private journal even when the leaf is new.
func ResolveDestination(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	prefix := absolute
	for {
		resolved, err := filepath.EvalSymlinks(prefix)
		if err == nil {
			suffix, err := filepath.Rel(prefix, absolute)
			if err != nil {
				return "", err
			}
			absolute = filepath.Join(resolved, suffix)
			break
		}
		parent := filepath.Dir(prefix)
		if !errors.Is(err, fs.ErrNotExist) || parent == prefix {
			return "", err
		}
		prefix = parent
	}
	if err := checkDestination(absolute); err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		absolute = strings.ToLower(absolute)
	}
	return absolute, nil
}

func checkDestinations(paths []string) error {
	destinations := make(map[string]string, len(paths))
	for _, path := range paths {
		absolute, err := ResolveDestination(path)
		if err != nil {
			return err
		}
		if other, ok := destinations[absolute]; ok {
			return fmt.Errorf("duplicate output destinations %q and %q", path, other)
		}
		destinations[absolute] = path
	}
	for absolute, path := range destinations {
		for {
			parent := filepath.Dir(absolute)
			if parent == absolute {
				break
			}
			if other, ok := destinations[parent]; ok {
				return fmt.Errorf("overlapping output destinations %q and %q", path, other)
			}
			absolute = parent
		}
	}
	return nil
}

func begin(path string) (*transaction, error) {
	if err := checkDestination(path); err != nil {
		return nil, err
	}
	if err := MkdirAll(path); err != nil {
		return nil, err
	}
	tx, err := reserve(path, true)
	if err != nil {
		return nil, err
	}
	if err := tx.load(); err != nil {
		return nil, errors.Join(fmt.Errorf("checking publication journal at %s: %w", path, err), tx.close())
	}
	if err := tx.checkIdle(path); err != nil {
		return nil, errors.Join(err, tx.close())
	}
	if err := tx.root.Mkdir(journal, 0o700); err != nil {
		return nil, errors.Join(err, tx.close())
	}
	if err := tx.pinDir(journal); err != nil {
		return nil, errors.Join(err, tx.close())
	}
	return tx, nil
}

// checkIdle refuses a destination with an unfinished publication.
func (tx *transaction) checkIdle(path string) error {
	switch tx.phase {
	case "":
		return nil
	case committedFile:
		return fmt.Errorf("output at %s is committed and live; run terraformer recover with %q for cleanup only", path, tx.Paths)
	}
	return fmt.Errorf("journal at %s belongs to a batch led by %s; run terraformer recover with the original output paths", path, tx.Leader)
}

// MkdirAll creates private directories. Syncing the contents of a new directory
// does not preserve its name after power loss; that needs a sync of its parent.
func MkdirAll(path string) error {
	path = filepath.Clean(path)
	parent := filepath.Dir(path)
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) || parent == path {
		return os.MkdirAll(path, 0o700)
	}
	if err := MkdirAll(parent); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		return os.MkdirAll(path, 0o700)
	}
	dir, err := os.Open(parent)
	if errors.Is(err, fs.ErrPermission) {
		// A directory can allow new entries without allowing the read access
		// needed to sync it. That must not prevent an import.
		return os.MkdirAll(path, 0o700)
	}
	if err != nil {
		return err
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return errors.Join(err, dir.Close())
	}
	return syncHandle(dir)
}

// SyncDir makes completed creations and renames in a directory durable.
func SyncDir(path string) error {
	if runtime.GOOS == "windows" { // Windows cannot FlushFileBuffers on a directory.
		return nil
	}
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	return syncHandle(dir)
}

func syncHandle(dir *os.File) error {
	err := dir.Sync()
	// Some network and user-space filesystems cannot sync a directory.
	if errors.Is(err, errors.ErrUnsupported) || errors.Is(err, syscall.EINVAL) {
		err = nil
	}
	return errors.Join(err, dir.Close())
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
	tx, err := open(path)
	if err != nil {
		return nil, err
	}
	if err := tx.tryLock(create); err != nil {
		return nil, errors.Join(fmt.Errorf("cannot reserve %s: %w", path, err), tx.close())
	}
	return tx, nil
}

// open pins an existing destination without a reservation.
func open(path string) (*transaction, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	if err := checkDestination(resolved); err != nil {
		return nil, err
	}
	// filepath.Join cleans the string path used by the lock and renderer.
	// An intervening symlink followed by ".." can make that a different root.
	if clean := filepath.Clean(path); clean != path {
		joined, err := filepath.EvalSymlinks(clean)
		if err != nil || joined != resolved {
			return nil, fmt.Errorf("ambiguous output destination %q", path)
		}
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	return &transaction{
		root: outputRoot{root},
		lock: flock.New(filepath.Join(path, lockFile), flock.SetFlag(os.O_RDWR)),
		dirs: make(map[string]os.FileInfo),
	}, nil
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
	return tx.guard()
}

// An advisory lock protects the opened inode, not a replacement at its path.
// Check the named and rooted lock, and all reserved directories, at each
// transition before using the reservation to change or remove files.
func (tx *transaction) guard() error {
	held, err := tx.lock.Stat()
	if err != nil {
		return err
	}
	current, err := tx.root.Lstat(lockFile)
	if err != nil || !os.SameFile(held, current) || current.Size() != 0 {
		return errors.New("publication lock changed")
	}
	named, err := os.Lstat(tx.lock.Path())
	if err != nil || !os.SameFile(held, named) {
		return errors.New("publication destination changed")
	}
	for name := range tx.dirs {
		if err := tx.pinDir(name); err != nil {
			return err
		}
	}
	if tx.record != nil {
		current, err := tx.root.Lstat(tx.phase)
		if err != nil || !os.SameFile(current, tx.record) || !privateOutputMode(current.Mode()) {
			return errors.New("publication record changed")
		}
	}
	if tx.pending != nil {
		current, err := tx.root.Lstat(pendingFile)
		if err != nil || !os.SameFile(current, tx.pending) || !privateOutputMode(current.Mode()) {
			return errors.New("pending publication record changed")
		}
	}
	return nil
}

func (tx *transaction) pinDir(name string) error {
	info, err := tx.root.Lstat(name)
	if err != nil {
		return err
	}
	if previous := tx.dirs[name]; !info.IsDir() || (previous != nil && !os.SameFile(previous, info)) {
		return fmt.Errorf("unsafe or replaced publication directory %s", name)
	}
	if name == journal && runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return errors.New("unsafe publication journal permissions")
	}
	tx.dirs[name] = info
	return nil
}

func (tx *transaction) pinData() error {
	if hasData(tx.Old.Files) || hasData(tx.Next.Files) {
		if err := tx.pinDir("data"); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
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
	// Only live outputs may need their permissions repaired by a republish.
	private := strings.HasPrefix(name, journal+"/") || name == committedFile || name == rolledBackFile
	if private && !privateOutputMode(info.Mode()) {
		return nil, fmt.Errorf("unsafe publication file permissions: %s", name)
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
	if err := interrupt("sync", name); err != nil {
		return err
	}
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
	if err := tx.guard(); err != nil {
		return err
	}
	// Recovery verifies every retained staged copy, including reused files.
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
	// Leave identical private files in place. Commit verifies both hashes
	// and permissions again; recovery already recognizes live == old.
	for name, hash := range tx.Old.Files {
		if tx.Remote == nil && tx.Next.Files[name] == hash {
			info, err := tx.root.Lstat(name)
			if err != nil {
				return err
			}
			if info.Mode().IsRegular() && privateOutputMode(info.Mode()) {
				if err := tx.verify(name, hash); err != nil {
					return err
				}
				if tx.reused == nil {
					tx.reused = make(map[string]bool)
				}
				tx.reused[name] = true
				continue
			}
		}
		// A writer may still hold the old inode open after replacement.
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
		if tx.dirs[dir] != nil {
			if err := tx.syncDir(dir); err != nil {
				return err
			}
		}
	}
	if err := tx.save(); err != nil {
		return err
	}
	return tx.syncDir(".")
}

// Never truncate the last durable intent, even while confirming an upload.
func (tx *transaction) save() error {
	if err := tx.guard(); err != nil {
		return err
	}
	f, err := tx.root.OpenFile(pendingFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	tx.pending, err = f.Stat()
	if err != nil {
		return errors.Join(err, f.Close())
	}
	err = json.NewEncoder(f).Encode(tx.intent)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return tx.installPending()
}

func (tx *transaction) installPending() error {
	if err := tx.guard(); err != nil {
		return err
	}
	if tx.record == nil {
		// Only an update can replace an existing intent.
		if err := tx.root.Link(pendingFile, intentFile); err != nil {
			return err
		}
		tx.record, tx.phase = tx.pending, intentFile
		if err := tx.removeRecord(pendingFile, tx.pending); err != nil {
			return err
		}
	} else {
		if err := tx.root.Rename(pendingFile, intentFile); err != nil {
			return err
		}
		tx.record = tx.pending
	}
	tx.pending = nil
	return tx.syncDir(journal)
}

// Installing the decision outside the journal is the commit point. It cannot
// be lost to a partial journal deletion. After the link, even a sync failure
// must retain the journals for cleanup, never start a competing rollback.
func (tx *transaction) decide(phase string) error {
	if err := tx.guard(); err != nil {
		return err
	}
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
	if err := tx.guard(); err != nil {
		return err
	}
	if tx.dirs[journal] != nil {
		if tx.ID == "" {
			// An interrupted peer cleanup can leave only an empty journal.
			if err := tx.root.Remove(journal); err != nil {
				return err
			}
		} else if err := tx.removeJournal(); err != nil {
			return err
		}
	}
	if err := tx.syncDir("."); err != nil {
		return err
	}
	if tx.phase == committedFile || tx.phase == rolledBackFile {
		if err := tx.removeRecord(tx.phase, tx.record); err != nil {
			return err
		}
		return tx.syncDir(".")
	}
	return nil
}

// Discard only flat, known payloads. Never recursively remove a directory
// supplied at recovery time, even after an authoritative commit decision.
func (tx *transaction) removePayload(dir string, m manifest) error {
	for _, prefix := range []string{"data/", ""} {
		path := strings.TrimSuffix(dir+prefix, "/")
		if err := tx.pinDir(path); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		entries, err := fs.ReadDir(tx.root.FS(), path)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := prefix + entry.Name()
			// Before the first intent the renderer may have failed partway
			// through writing a file, without producing a complete manifest.
			hash := m.hash(name)
			owned := hash != ""
			if dir == staged && m.Files[manifestName] == "" && tx.phase == "" {
				owned = generatedName(name) || name == manifestName
			}
			if !entry.Type().IsRegular() || !owned {
				return fmt.Errorf("unexpected file in publication journal: %s%s", dir, name)
			}
			// A reused name alone is not proof of ownership. A hard link
			// to a still-live file is safe to unlink even after a live edit.
			if tx.recovering && (dir != staged || tx.checkNewFile(name) != nil) {
				if err := tx.verify(dir+name, hash); err != nil {
					return err
				}
			}
			if err := tx.root.Remove(dir + name); err != nil {
				return err
			}
		}
		if err := tx.root.Remove(path); err != nil {
			return err
		}
	}
	return nil
}

func (tx *transaction) removeJournal() error {
	if err := tx.removePayload(staged, tx.Next); err != nil {
		return err
	}
	if err := tx.removePayload(backup, tx.Old); err != nil {
		return err
	}
	if tx.pending != nil {
		if err := tx.removeRecord(pendingFile, tx.pending); err != nil {
			return err
		}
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
		if err := tx.removeRecord(intentFile, tx.record); err != nil {
			return err
		}
	}
	return tx.root.Remove(journal)
}

func (tx *transaction) removeRecord(name string, expected os.FileInfo) error {
	info, err := tx.root.Lstat(name)
	if err != nil {
		return err
	}
	if expected == nil || !os.SameFile(info, expected) {
		return fmt.Errorf("refusing to remove unrelated publication record %s", name)
	}
	return tx.root.Remove(name)
}
