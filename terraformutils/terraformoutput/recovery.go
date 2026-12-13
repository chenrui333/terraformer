// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// Recover explicitly unwinds an interrupted publication, or finishes cleanup
// after a recorded decision. Pass all original destination paths and, for a
// pending GCS import, the original bucket. Never trust paths from a journal to
// select files or objects outside the operator-supplied destinations.
func Recover(ctx context.Context, paths []string, bucket *BucketState) (err error) {
	if bucket != nil && !bucketEnabled {
		return errLocalOnly
	}
	var held []*transaction
	defer func() { err = errors.Join(err, closeTransactions(held)) }()
	byPath := make(map[string]*transaction, len(paths))
	var leader *transaction
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		tx, err := reserve(path, false)
		if err != nil {
			return err
		}
		held = append(held, tx)
		if err := tx.load(); err != nil {
			return fmt.Errorf("reading journal at %s: %w", path, err)
		}
		byPath[path] = tx
		if tx.Leader == path {
			leader = tx
		}
	}
	if leader == nil || len(leader.Paths) != len(paths) || leader.Paths[0] != leader.Path {
		return errors.New("recovery requires the complete set of original output paths including the batch leader")
	}
	transactions := make([]*transaction, 0, len(paths))
	for _, path := range leader.Paths {
		tx := byPath[path]
		delete(byPath, path)
		if tx != nil && tx.phase == "" && leader.phase != intentFile {
			continue // Cleanup had already removed this member.
		}
		if tx == nil || tx.ID != leader.ID || tx.Leader != leader.Path || (tx != leader && tx.phase != intentFile) {
			return fmt.Errorf("missing or mismatched journal at %s; expected batch %q", path, leader.Paths)
		}
		transactions = append(transactions, tx)
	}
	if len(byPath) != 0 {
		return errors.New("unrelated journals in recovery request")
	}
	if leader.phase != intentFile {
		return cleanup(transactions)
	}
	// Preflight the entire batch before touching any output. On a conflict the
	// operator can inspect all backups and resolve it without guessing progress.
	for _, tx := range transactions {
		if (bucket != nil) != (tx.Remote != nil) {
			return errors.New("recovery must use the original backend and --bucket for GCS")
		}
		if err := tx.findChanges(); err != nil {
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
	return cleanup(transactions)
}

func (tx *transaction) load() error {
	// os.Root prevents escapes but permits symlinks pointing elsewhere inside
	// the root. Reject those too, including links in intermediate components.
	_, journalErr := tx.root.Lstat(journal)
	if journalErr == nil {
		for _, dir := range []string{journal, filepath.Clean(staged), filepath.Clean(backup), staged + "data", backup + "data"} {
			info, err := tx.root.Lstat(dir)
			if dir != journal && errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil || !info.IsDir() {
				return fmt.Errorf("unsafe journal directory %s", dir)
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
			return errors.New("no durable publication record; inspect the journal manually")
		}
		return nil
	}
	f, err := tx.openRegular(tx.phase)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(f)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	if json.Unmarshal(data, &tx.intent) != nil || tx.ID == "" || tx.Leader == "" || tx.Path != tx.root.Name() {
		return errors.New("invalid publication record")
	}
	return nil
}

func (tx *transaction) findChanges() error {
	if tx.Old.Version != 0 {
		if err := CheckReplacement(tx.Old.Owner, tx.Next.Owner, tx.Old.Counts, tx.Next.Counts); err != nil {
			return err
		}
	}
	if hasData(tx.Old.Files) || hasData(tx.Next.Files) {
		if info, err := tx.root.Lstat("data"); err == nil && !info.IsDir() {
			return errors.New("unsafe output data directory")
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	for _, m := range []*manifest{&tx.Old, &tx.Next} {
		if m == &tx.Old && m.Version == 0 && len(m.Files) == 0 && m.Remote == "" {
			continue
		}
		if m.Version != 1 || m.Files[manifestName] == "" || (m.Remote != "") != (tx.Remote != nil) || (m.Files[stateName] != "") != (tx.Remote == nil) {
			return errors.New("invalid recovery manifest")
		}
		for name, hash := range m.Files {
			if _, err := hex.DecodeString(hash); err != nil || len(hash) != sha256.Size*2 || (name != manifestName && !generatedName(name)) {
				return fmt.Errorf("invalid publication record for %q", name)
			}
		}
	}
	// Both a partial commit and a partial rollback can leave a mixture of the
	// two generations. Accept only a known before/after state for each path.
	for name, old := range tx.Old.Files {
		live, err := tx.fileDigest(name)
		if err == nil && live == old {
			continue
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if live != tx.Next.Files[name] {
			return fmt.Errorf("refusing to replace modified file %s", name)
		}
		if err := tx.verify(backup+name, old); err != nil {
			return err
		}
		tx.applied = append(tx.applied, name)
	}
	for name, next := range tx.Next.Files {
		if _, tracked := tx.Old.Files[name]; tracked {
			continue
		}
		if _, err := tx.root.Lstat(name); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err := tx.checkNewFile(name); err != nil {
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
	original, err := tx.root.Lstat(staged + name)
	if err != nil || !live.Mode().IsRegular() || !original.Mode().IsRegular() || !os.SameFile(live, original) {
		return fmt.Errorf("refusing to remove unrelated file %s", name)
	}
	return nil
}
