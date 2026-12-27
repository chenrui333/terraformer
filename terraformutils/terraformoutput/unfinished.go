// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// An UnfinishedError means that a publication left a journal, either this one
// or an earlier one. New output is refused until terraformer recover is done.
type UnfinishedError struct {
	// Live is true if the new output is complete, and only the journal is left.
	Live bool

	path    string
	started bool     // Some files may already be replaced.
	leader  string   // The first destination of the batch, if known.
	batch   []string // All destinations of the batch, if known.
	bucket  string
	err     error
}

func (e *UnfinishedError) Unwrap() error { return e.err }

func (e *UnfinishedError) Error() string {
	var text strings.Builder
	switch {
	case e.Live:
		fmt.Fprintf(&text, "the output at %s is committed and live, but its cleanup did not finish", e.path)
	case e.started:
		fmt.Fprintf(&text, "an import was interrupted while it wrote %s, so its files can belong to different imports", e.path)
	default:
		fmt.Fprintf(&text, "an import to %s was interrupted, and its files are as before", e.path)
	}
	if e.err != nil {
		fmt.Fprintf(&text, ": %v", e.err)
	}
	if command := e.Command(); command != "" {
		text.WriteString(". Stop other imports, then run")
		if slices.ContainsFunc(e.batch, func(path string) bool { return !filepath.IsAbs(path) }) {
			text.WriteString(" in the same working directory")
		}
		fmt.Fprintf(&text, ": %s", command)
	} else {
		fmt.Fprintf(&text, ". Stop other imports, then run terraformer recover with all folders of that import. Its first folder was %s", e.leader)
	}
	return text.String()
}

// Command returns the complete recover command, or "" if only a folder outside
// this import knows the batch.
func (e *UnfinishedError) Command() string {
	if len(e.batch) == 0 {
		return ""
	}
	command := "terraformer recover"
	if e.bucket != "" {
		command += " --bucket " + shellWord(e.bucket)
	}
	if slices.ContainsFunc(e.batch, func(path string) bool { return strings.HasPrefix(path, "-") }) {
		command += " --" // Another spelling of a path would not match the record.
	}
	for _, path := range e.batch {
		command += " " + shellWord(path)
	}
	return command
}

// shellWord quotes a word for a POSIX shell or, on Windows, for cmd and PowerShell.
func shellWord(word string) string {
	plain := "0123456789/._-+:@="
	if runtime.GOOS == "windows" {
		plain += `\~`
	}
	for _, c := range word {
		if (c|0x20 < 'a' || c|0x20 > 'z') && !strings.ContainsRune(plain, c) {
			if runtime.GOOS == "windows" {
				return `"` + word + `"` // A file name cannot contain this quote.
			}
			return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
		}
	}
	return word
}

// unfinished describes the journal of an opened destination, or returns nil.
func (tx *transaction) unfinished() *UnfinishedError {
	if tx.phase == "" && !tx.unrecorded {
		return nil
	}
	e := &UnfinishedError{path: tx.root.Name(), Live: tx.phase == committedFile, started: tx.phase == intentFile, leader: tx.Leader, batch: tx.Paths}
	if tx.Remote != nil {
		var remote struct{ Bucket string }
		if data, err := json.Marshal(tx.Remote); err == nil && json.Unmarshal(data, &remote) == nil {
			e.bucket = remote.Bucket
		}
	}
	return e
}

// locate completes an UnfinishedError in err. Only the first destination of a
// batch lists the others. Read its record if the operator selected it, too.
func locate(err error, paths []string, bucket *BucketState) error {
	e, ok := errors.AsType[*UnfinishedError](err)
	if !ok || len(e.batch) != 0 {
		return err
	}
	if e.leader == "" {
		e.batch = paths // The record was never written. Recovery accepts idle folders.
		if bucket != nil {
			e.bucket = bucket.BucketName()
		}
		return err
	}
	if slices.Contains(paths, e.leader) {
		if tx, openErr := open(e.leader); openErr == nil {
			if tx.load() == nil && tx.Leader == e.leader {
				e.batch = tx.Paths
			}
			_ = tx.close()
		}
	}
	return err
}

// hasJournal reports that recovery has something to do in the destination.
func (tx *transaction) hasJournal() bool {
	for _, name := range []string{journal, committedFile, rolledBackFile} {
		if _, err := tx.root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	return false
}
