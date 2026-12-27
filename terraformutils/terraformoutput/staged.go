// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var errIncompleteBatch = errors.New("recovery requires the complete set of original output paths including the batch leader")

type journalEntry struct {
	name string
	info os.FileInfo
}

// A batch is staged in order, so an interruption can leave later destinations
// without even a directory. The lock is created before anything else.
func neverReserved(path string) bool {
	for _, name := range []string{lockFile, journal, committedFile, rolledBackFile} {
		if _, err := os.Lstat(filepath.Join(path, name)); !errors.Is(err, fs.ErrNotExist) {
			return false
		}
	}
	return true
}

// recoverStaged discards a batch with neither a leader intent nor a decision.
//
// Publish installs and syncs every peer's intent, then the leader's, and only
// then links, renames, removes or uploads the first live file. A decision is
// synced before cleanup removes any intent. So no destination can have been
// changed on behalf of a batch in this state, and there is nothing to undo.
// The same holds for each journal without a record, whichever batch it is
// from. Still check the evidence on disk: someone may have deleted a record.
func recoverStaged(ctx context.Context, transactions []*transaction, unstarted []string) error {
	var member *transaction
	found := false
	for _, tx := range transactions {
		found = found || tx.dirs[journal] != nil
		if tx.phase == "" {
			continue
		}
		if tx.phase != intentFile {
			return errIncompleteBatch
		}
		if member != nil && (tx.ID != member.ID || tx.Leader != member.Leader) {
			return errors.New("unrelated journals in recovery request")
		}
		member = tx
	}
	if member != nil {
		// Intents are installed only after every destination was reserved.
		i := slices.IndexFunc(transactions, func(tx *transaction) bool { return tx.root.Name() == member.Leader })
		if i < 0 || len(unstarted) != 0 {
			return errIncompleteBatch
		}
		// Keep the leader reserved until its peers are clean.
		leader := transactions[i]
		if leader.dirs[journal] == nil {
			log.Printf("batch leader %s has no journal although a peer still does; check that its output is complete", member.Leader)
		}
		transactions = append(slices.Delete(slices.Clone(transactions), i, i+1), leader)
	}
	if !found {
		return errors.New("no interrupted publication found; use the original output paths and working directory")
	}
	// Refuse the entire request before removing anything.
	for _, tx := range transactions {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := tx.checkStaged(); err != nil {
			return fmt.Errorf("checking staged output at %s; inspect the journal manually: %w", tx.root.Name(), err)
		}
	}
	for _, path := range unstarted {
		log.Printf("nothing was staged at %s", path)
	}
	for i, tx := range transactions {
		err := ctx.Err()
		if err == nil {
			err = tx.discardStaged()
		}
		if err != nil {
			var remaining []string
			for _, tx := range transactions[i:] {
				if tx.dirs[journal] != nil {
					remaining = append(remaining, tx.root.Name())
				}
			}
			return fmt.Errorf("discarding staged output; journals may remain at %q: %w", remaining, err)
		}
	}
	log.Println("the interrupted import had not changed anything: the previous output is live")
	// Only the leader's record lists the batch, and it may not have been
	// written. Name any destination it shows was left out of this request.
	for _, tx := range transactions {
		for _, path := range tx.Paths {
			if !slices.Contains(unstarted, path) && !slices.ContainsFunc(transactions, func(tx *transaction) bool { return tx.root.Name() == path }) {
				log.Printf("a journal from the same import may remain at %s; run terraformer recover for it too", path)
			}
		}
	}
	return nil
}

// checkStaged lists the journal in removal order, and fails on any entry that
// staging could not have left. An earlier recovery may have removed a part.
func (tx *transaction) checkStaged() error {
	if tx.dirs[journal] == nil {
		return nil
	}
	if tx.phase == intentFile {
		if err := tx.checkManifests(); err != nil {
			return err
		}
		if tx.Remote != nil && tx.Remote.started() {
			return errors.New("remote publication has started")
		}
		if err := tx.loadPending(); err != nil {
			return err
		}
	} else {
		if err := tx.loadUnrecordedPending(); err != nil {
			return err
		}
		// The manifest is staged last and names every other file. Without a
		// complete one, only the kind of each file name can be checked.
		if m, err := tx.readManifest(staged + manifestName); err == nil && m.checkRecord(m.Remote != "") == nil {
			if m.Remote != "" && !bucketEnabled {
				return errLocalOnly
			}
			tx.Next = m
		}
	}
	for _, dir := range []string{staged, backup} {
		if err := tx.checkPayload(dir); err != nil {
			return err
		}
	}
	entries, err := fs.ReadDir(tx.root.FS(), journal)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := journal + "/" + entry.Name()
		known := name+"/" == staged || name+"/" == backup || (name == pendingFile && tx.pending != nil) ||
			(name == intentFile && tx.phase == intentFile)
		if !known {
			return fmt.Errorf("unexpected file in publication journal: %s", entry.Name())
		}
	}
	if tx.pending != nil {
		tx.payload = append(tx.payload, journalEntry{pendingFile, tx.pending})
	}
	if tx.record != nil {
		tx.payload = append(tx.payload, journalEntry{intentFile, tx.record})
	}
	tx.payload = append(tx.payload, journalEntry{journal, tx.dirs[journal]})
	return nil
}

func (tx *transaction) checkPayload(dir string) error {
	files := 0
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
			if name == "data" && entry.IsDir() {
				continue // Listed above. A nonempty directory is never removed.
			}
			info, err := tx.root.Lstat(dir + name)
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() || !privateOutputMode(info.Mode()) {
				return fmt.Errorf("unexpected file in publication journal: %s%s", dir, name)
			}
			files++
			if dir == staged {
				err = tx.checkStagedFile(name, info)
			} else {
				err = tx.checkBackup(name)
			}
			if err != nil {
				return err
			}
			tx.payload = append(tx.payload, journalEntry{dir + name, info})
		}
		tx.payload = append(tx.payload, journalEntry{path, tx.dirs[path]})
	}
	// The remote backup is downloaded before any local one is made. Once
	// another exists, a damaged remote backup is not an interrupted download.
	if dir == backup && files > 1 && tx.Old.Remote != "" {
		if err := tx.verify(backup+stateName, tx.Old.Remote); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (tx *transaction) checkStagedFile(name string, info os.FileInfo) error {
	owned := tx.Next.hash(name) != ""
	if tx.Next.Files == nil {
		owned = generatedName(name) || name == manifestName
	}
	if !owned {
		return fmt.Errorf("unexpected file in publication journal: %s%s", staged, name)
	}
	live, err := tx.root.Lstat(name)
	if err == nil && os.SameFile(live, info) {
		return fmt.Errorf("staged file %s is already live but its publication record is missing", name)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// Staged files are synced just before the intent. Until then power loss
	// can truncate them, even if the manifest itself survived.
	if tx.phase == intentFile {
		return tx.verify(staged+name, tx.Next.hash(name))
	}
	return nil
}

// Before publication each backup is a copy, possibly incomplete, of a file that
// is still live. Anything else may be the only copy of the previous output.
func (tx *transaction) checkBackup(name string) error {
	if tx.Old.Files == nil {
		old, err := tx.readManifest(manifestName)
		if err != nil {
			return fmt.Errorf("checking previous output: %w", err)
		}
		if err := old.checkRecord(old.Remote != ""); err != nil {
			return fmt.Errorf("checking previous output: %w", err)
		}
		if old.Remote != "" && !bucketEnabled {
			return errLocalOnly
		}
		tx.Old = old
	}
	hash := tx.Old.hash(name)
	if hash == "" {
		return fmt.Errorf("unexpected file in publication journal: %s%s", backup, name)
	}
	// Remote state has no live local copy to compare.
	if name != stateName || tx.Old.Remote == "" {
		if err := tx.verify(name, hash); err != nil {
			return err
		}
	} else if tx.phase == "" {
		return nil // checkPayload decides whether it can be incomplete.
	}
	if tx.phase == intentFile {
		return tx.verify(backup+name, hash)
	}
	src, err := tx.openRegular(backup + name)
	if err != nil {
		return err
	}
	saved := sha256.New()
	size, err := io.CopyBuffer(saved, struct{ io.Reader }{src}, tx.scratch)
	if err := errors.Join(err, src.Close()); err != nil {
		return err
	}
	live, err := tx.openRegular(name)
	if err != nil {
		return err
	}
	current := sha256.New()
	n, err := io.CopyBuffer(current, io.LimitReader(live, size), tx.scratch)
	if err := errors.Join(err, live.Close()); err != nil {
		return err
	}
	if n != size || !bytes.Equal(saved.Sum(nil), current.Sum(nil)) {
		return fmt.Errorf("refusing to discard unrecognized backup of %s", name)
	}
	return nil
}

// Without an intent there is no batch to compare with. Accept only a complete
// record for this destination, or the start of one.
func (tx *transaction) loadUnrecordedPending() error {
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
	const start = `{"batch":`
	valid := strings.HasPrefix(start, string(data)) // Includes an empty file.
	if bytes.HasPrefix(data, []byte(start)) {
		var record intent
		err := json.NewDecoder(bytes.NewReader(data)).Decode(&record)
		if err == nil && record.Path == tx.root.Name() {
			if record.Remote != nil && !bucketEnabled {
				return errLocalOnly
			}
			canonical, err := json.Marshal(record)
			valid = err == nil && bytes.Equal(canonical, bytes.TrimSuffix(data, []byte("\n")))
			tx.Paths = record.Paths // Used only to name destinations.
		} else {
			valid = errors.Is(err, io.ErrUnexpectedEOF)
		}
	}
	if !valid {
		return errors.New("unexpected pending publication record")
	}
	tx.pending = info
	return nil
}

// Remove only the files and directories that were checked. A file that arrives
// later keeps its directory, and the journal, in place.
func (tx *transaction) discardStaged() error {
	if tx.dirs[journal] == nil {
		return nil
	}
	if err := tx.guard(); err != nil {
		return err
	}
	for _, entry := range tx.payload {
		if err := tx.removeRecord(entry.name, entry.info); err != nil {
			return err
		}
	}
	return tx.syncDir(".")
}
