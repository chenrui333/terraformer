// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
)

// Recover explicitly unwinds an interrupted publication, discards one that
// stopped before changing any output, or finishes cleanup after a recorded
// decision. Pass all original destination paths and, for a pending GCS import,
// the original bucket. Never trust paths from a journal to select files or
// objects outside the operator-supplied destinations.
func Recover(ctx context.Context, paths []string, bucket *BucketState) (err error) {
	if bucket != nil && !bucketEnabled {
		return errLocalOnly
	}
	var held []*transaction
	var unstarted []string
	scratch := make([]byte, 32<<10)
	defer func() { err = errors.Join(err, closeTransactions(held)) }()
	byPath := make(map[string]*transaction, len(paths))
	var leader *transaction
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		if neverReserved(path) {
			unstarted = append(unstarted, path)
			continue
		}
		// Someone may have deleted the lock file, but not the journal. A writer
		// that still runs notices the new one before its next change.
		tx, err := reserve(path, true)
		if err != nil {
			return err
		}
		held = append(held, tx)
		tx.scratch = scratch
		tx.recovering = true
		if err := tx.load(); err != nil {
			return fmt.Errorf("reading journal at %s: %w", path, err)
		}
		// A committed batch can reach cleanup without a backend argument.
		if tx.Remote != nil && !bucketEnabled {
			return errLocalOnly
		}
		byPath[path] = tx
		if tx.Leader == path {
			leader = tx
		}
	}
	if leader == nil {
		return recoverStaged(ctx, held, unstarted)
	}
	if len(leader.Paths) != len(paths) || leader.Paths[0] != leader.Path {
		return errIncompleteBatch
	}
	transactions := make([]*transaction, 0, len(paths))
	for _, path := range leader.Paths {
		tx := byPath[path]
		delete(byPath, path)
		if tx != nil && tx.phase == "" && !tx.unrecorded && leader.phase != intentFile {
			if tx.dirs[journal] != nil {
				transactions = append(transactions, tx) // Only the empty directory remains.
			}
			continue
		}
		if tx == nil || tx.ID != leader.ID || tx.Leader != leader.Path || (tx != leader && tx.phase != intentFile) {
			return fmt.Errorf("missing or mismatched journal at %s; expected batch %q", path, leader.Paths)
		}
		if err := tx.checkManifests(); err != nil {
			return fmt.Errorf("checking journal at %s: %w", path, err)
		}
		transactions = append(transactions, tx)
	}
	if len(byPath) != 0 {
		return errors.New("unrelated journals in recovery request")
	}
	for _, tx := range transactions {
		if tx.record != nil {
			if err := tx.loadPending(); err != nil {
				return fmt.Errorf("checking pending publication record at %s: %w", tx.Path, err)
			}
		}
	}
	if leader.phase != intentFile {
		if err := cleanup(transactions); err != nil {
			return err
		}
		if leader.phase == committedFile {
			log.Println("the interrupted import was complete: its new output is live")
		} else {
			log.Println("the interrupted import was already undone: the previous output is live")
		}
		return nil
	}
	// Preflight the entire batch before touching any output. On a conflict the
	// operator can inspect all backups and resolve it without guessing progress.
	for _, tx := range transactions {
		if (bucket != nil) != (tx.Remote != nil) {
			return errors.New("recovery must use the original backend and --bucket for GCS")
		}
		if err := tx.findChanges(ctx); err != nil {
			return fmt.Errorf("checking %s: %w", tx.Path, err)
		}
	}
	if bucket != nil {
		client, prepareErr := bucket.prepareRecovery(ctx, transactions)
		if client != nil {
			defer func() { err = errors.Join(err, client.Close()) }()
		}
		if prepareErr != nil {
			return prepareErr
		}
		// A generation can still change between inspection and conditional
		// undo. Don't rewind any manifest if that last check fails.
		for _, tx := range slices.Backward(transactions) {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := tx.Remote.rollback(ctx, tx); err != nil {
				return fmt.Errorf("recovering remote state for %s: %w", tx.Path, err)
			}
		}
	}
	for _, tx := range slices.Backward(transactions) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := tx.rollbackLocal(); err != nil {
			return fmt.Errorf("recovering %s: %w", tx.Path, err)
		}
	}
	if err := leader.decide(rolledBackFile); err != nil {
		return err
	}
	if err := cleanup(transactions); err != nil {
		return err
	}
	log.Println("undid the interrupted import: the previous output is live")
	return nil
}

func (tx *transaction) load() error {
	// os.Root prevents escapes but permits symlinks pointing elsewhere inside
	// the root. Reject those too, including links in intermediate components.
	journalErr := tx.pinDir(journal)
	if journalErr == nil {
		for _, dir := range []string{filepath.Clean(staged), filepath.Clean(backup), staged + "data", backup + "data"} {
			if err := tx.pinDir(dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	} else if !errors.Is(journalErr, fs.ErrNotExist) {
		return journalErr
	}
	var record os.FileInfo
	for _, phase := range []string{committedFile, rolledBackFile, intentFile} {
		info, err := tx.root.Lstat(phase)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("unsafe publication record")
		}
		if record != nil {
			if phase != intentFile || !os.SameFile(record, info) {
				return errors.New("conflicting publication decisions")
			}
			continue
		}
		record, tx.phase = info, phase
	}
	if record == nil {
		if journalErr == nil {
			entries, err := fs.ReadDir(tx.root.FS(), journal)
			if err != nil {
				return err
			}
			// Another import must not start, not even over an empty journal.
			tx.unrecorded = len(entries) != 0 || !tx.recovering
		}
		return nil
	}
	tx.record = record
	f, err := tx.openRegular(tx.phase)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(f)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	if json.Unmarshal(data, &tx.intent) != nil || tx.ID == "" || tx.Leader == "" || tx.Path == "" {
		return errors.New("invalid publication record")
	}
	if tx.recovering && tx.Path != tx.root.Name() {
		return fmt.Errorf("the interrupted import used the path %q for this folder; use the same path and working directory", tx.Path)
	}
	return nil
}

// Only consider a partial write after the complete batch, destinations and
// manifest digests have been checked. A pending record never authorizes undo.
func (tx *transaction) loadPending() error {
	f, err := tx.openRegular(pendingFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	info, statErr := f.Stat()
	data, err := io.ReadAll(f)
	if err := errors.Join(statErr, err, f.Close()); err != nil {
		return err
	}
	canonical, err := json.Marshal(tx.intent)
	if err != nil {
		return err
	}
	if !matchesPending(canonical, data, tx.Remote != nil && bucketEnabled) {
		return errors.New("unexpected pending publication record; inspect the journal manually")
	}
	tx.pending = info
	return nil
}

func matchesPending(canonical, pending []byte, remote bool) bool {
	if !bytes.HasPrefix(pending, []byte(`{"batch":`)) {
		return false
	}
	if bytes.HasPrefix(canonical, pending) || bytes.Equal(canonical, bytes.TrimSuffix(pending, []byte("\n"))) {
		return true
	}
	// A GCS save can change only the trailing attempt and written generation.
	// Match through the bucket, key and prior generation before allowing a
	// complete update or an interrupted write in those progress fields.
	const progress = `,"attempt":`
	i := bytes.LastIndex(canonical, []byte(progress))
	if !remote || i < 0 || !bytes.HasPrefix(pending, canonical[:i+len(progress)]) {
		return false
	}
	var updated intent
	if err := json.NewDecoder(bytes.NewReader(pending)).Decode(&updated); err != nil {
		return errors.Is(err, io.ErrUnexpectedEOF)
	}
	encoded, err := json.Marshal(updated)
	return err == nil && bytes.Equal(encoded, bytes.TrimSuffix(pending, []byte("\n")))
}

func (tx *transaction) checkManifests() error {
	remote := tx.Remote != nil
	if err := tx.Next.checkRecord(remote); err != nil {
		return err
	}
	if tx.Old.Version == 0 && len(tx.Old.Files) == 0 && tx.Old.Remote == "" {
		return nil
	}
	if err := tx.Old.checkRecord(remote); err != nil {
		return err
	}
	return checkPublishedScope(tx.Old.Owner, tx.Next.Owner, tx.Old.Counts, tx.Next.Counts, true)
}

// The intent includes the manifest's own digest. Reconstruct exactly what
// Publish wrote before trusting that intent to identify files we may remove.
func (m *manifest) checkRecord(remote bool) error {
	_, local := m.Files[stateName]
	if m.Version != 1 || (m.Remote != "") != remote || local == remote || (remote && !validDigest(m.Remote)) {
		return errors.New("invalid or incompatible output manifest")
	}
	for name, hash := range m.Files {
		if !validDigest(hash) || (name != manifestName && !generatedName(name)) {
			return fmt.Errorf("invalid publication record for %q", name)
		}
	}
	hash := m.Files[manifestName]
	if hash == "" {
		return errors.New("missing manifest digest")
	}
	delete(m.Files, manifestName)
	data, err := json.MarshalIndent(m, "", "  ")
	m.Files[manifestName] = hash
	if err != nil || digest(data) != hash {
		return errors.New("ownership record does not match the output manifest")
	}
	return nil
}

func validDigest(value string) bool {
	var result [sha256.Size]byte
	if len(value) != hex.EncodedLen(len(result)) {
		return false
	}
	_, err := hex.Decode(result[:], []byte(value))
	return err == nil
}

func (tx *transaction) findChanges(ctx context.Context) error {
	if err := tx.pinData(); err != nil {
		return err
	}
	// A remote backup is copied, never consumed by undo. Check it even
	// before an upload attempt: cleanup must not discover damage after
	// other destinations have been rolled back.
	if tx.Old.Remote != "" {
		if err := tx.verify(backup+stateName, tx.Old.Remote); err != nil {
			return err
		}
	}
	// Both a partial commit and a partial rollback can leave a mixture of the
	// two generations. Accept only a known before/after state for each path.
	for name, old := range tx.Old.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		live, err := tx.fileDigest(name)
		if err == nil && live == old {
			// Unchanged files need no copy, and an earlier undo may have
			// consumed one by rename. Any retained copy must still match.
			if err := tx.verify(backup+name, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			continue
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if live != tx.Next.Files[name] {
			return fmt.Errorf("refusing to replace modified file %s", name)
		}
		if live != "" {
			// A replacement consumes its staged source by rename. If it
			// still exists, matching bytes came from a different writer.
			if _, err := tx.root.Lstat(staged + name); err == nil {
				return fmt.Errorf("refusing to undo unpublished replacement of %s", name)
			} else if !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		if err := tx.verify(backup+name, old); err != nil {
			return err
		}
		tx.applied = append(tx.applied, name)
	}
	for name, next := range tx.Next.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, tracked := tx.Old.Files[name]; tracked {
			continue
		}
		live, err := tx.root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err := tx.checkStagedLink(name, live); err != nil {
			return err
		}
		if err := tx.verify(name, next); err != nil {
			return err
		}
		tx.applied = append(tx.applied, name)
	}
	return nil
}

// Publication creates new-only files by linking, so even identical content
// from an unrelated replacement does not give us permission to delete it.
func (tx *transaction) checkNewFile(name string) error {
	live, err := tx.root.Lstat(name)
	if err != nil {
		return err
	}
	return tx.checkStagedLink(name, live)
}

func (tx *transaction) checkStagedLink(name string, live os.FileInfo) error {
	original, err := tx.root.Lstat(staged + name)
	if err != nil || !live.Mode().IsRegular() || !original.Mode().IsRegular() || !os.SameFile(live, original) {
		return fmt.Errorf("refusing to remove unrelated file %s", name)
	}
	return nil
}
