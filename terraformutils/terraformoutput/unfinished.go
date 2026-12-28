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
	"unicode"
	"unicode/utf8"
)

// An UnfinishedError means that a publication left a journal, either this one
// or an earlier one. New output is refused until terraformer recover is done.
type UnfinishedError struct {
	// Live is true if the new output is complete, and only the journal is left.
	Live bool

	path    string
	changed bool     // Some files may already be replaced.
	damaged bool     // The journal cannot be read.
	id      string   // Of the batch, if known.
	member  string   // This destination as the journal spells it, if it still leads here.
	leader  string   // The first destination of the batch, if known.
	batch   []string // All destinations as the journal spells them, if known.
	bucket  string
	err     error
}

func (e *UnfinishedError) Unwrap() error { return e.err }

func (e *UnfinishedError) Error() string {
	var text strings.Builder
	switch {
	case e.Live:
		fmt.Fprintf(&text, "the output at %s is committed and live, but its cleanup did not finish", e.path)
	case e.changed:
		fmt.Fprintf(&text, "an import was interrupted while it wrote %s, so its files can belong to different imports", e.path)
	case e.damaged:
		fmt.Fprintf(&text, "an import to %s was interrupted, and its journal cannot be read", e.path)
	default:
		fmt.Fprintf(&text, "an import to %s was interrupted, and its files are as before", e.path)
	}
	if e.err != nil {
		fmt.Fprintf(&text, ": %v", e.err)
	}
	text.WriteString(". Stop other imports, then ")
	command := e.Command()
	switch {
	case command != "":
		text.WriteString("run")
		if slices.ContainsFunc(e.batch, func(path string) bool { return !filepath.IsAbs(path) }) {
			text.WriteString(" in the same working directory")
		}
		if runtime.GOOS == "windows" {
			text.WriteString(" in PowerShell")
		}
		fmt.Fprintf(&text, ": %s", command)
	case e.damaged:
		fmt.Fprintf(&text, "check the folder %q by hand", filepath.Join(e.path, journal))
	default:
		text.WriteString("run terraformer recover with ")
		if e.bucket != "" {
			fmt.Fprintf(&text, "--bucket %q and ", e.bucket)
		}
		if len(e.batch) != 0 {
			fmt.Fprintf(&text, "these folders. This list shows special characters as escapes: %q", e.batch)
		} else {
			fmt.Fprintf(&text, "every folder of that import, with the same spelling and working directory. Its first folder was %q", e.leader)
		}
	}
	return text.String()
}

// Command returns the complete recover command, for PowerShell on Windows and
// else for sh, bash and zsh. It is empty if a folder is not known or if no
// quoting is certain to preserve its name.
func (e *UnfinishedError) Command() string {
	if len(e.batch) == 0 {
		return ""
	}
	command := "terraformer recover"
	add := func(word string) bool {
		quoted, ok := shellQuote(word, runtime.GOOS == "windows")
		command += " " + quoted
		return ok
	}
	if e.bucket != "" {
		command += " --bucket"
		if !add(e.bucket) {
			return ""
		}
	}
	if slices.ContainsFunc(e.batch, func(path string) bool { return strings.HasPrefix(path, "-") }) {
		command += " --"
	}
	for _, path := range e.batch {
		if !add(path) {
			return ""
		}
	}
	return command
}

// shellQuote returns a word that the shell passes on unchanged. It refuses what
// a terminal, a journal or a version of the shell may not preserve.
func shellQuote(word string, powershell bool) (string, bool) {
	if word == "" || !utf8.ValidString(word) || strings.ContainsFunc(word, func(c rune) bool { return !unicode.IsPrint(c) }) {
		return "", false
	}
	if powershell {
		// Typographic quotes end a literal, too. Around a space, PowerShell adds
		// double quotes, which a backslash at the end can escape.
		if strings.ContainsAny(word, "\"\u2018\u2019\u201a\u201b") || strings.HasSuffix(word, `\`) && strings.Contains(word, " ") {
			return "", false
		}
		return "'" + strings.ReplaceAll(word, "'", "''") + "'", true
	}
	if strings.ContainsFunc(word, func(c rune) bool {
		return (c|0x20 < 'a' || c|0x20 > 'z') && !strings.ContainsRune("0123456789/._-", c)
	}) {
		return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'", true
	}
	return word, true
}

// idle returns an UnfinishedError if the destination has a journal.
func (tx *transaction) idle() error {
	if err := tx.load(); err != nil {
		return &UnfinishedError{path: tx.root.Name(), damaged: true, err: err}
	}
	if tx.phase == "" && !tx.unrecorded {
		return nil
	}
	e := &UnfinishedError{path: tx.root.Name(), Live: tx.phase == committedFile, changed: tx.phase == intentFile, id: tx.ID, leader: tx.Leader}
	// The journal names the folder as its import did. That name is only useful
	// if it still leads here.
	if tx.record != nil && sameFolder(tx.Path, e.path) {
		e.member, e.batch = tx.Path, tx.Paths
	}
	if tx.Remote != nil {
		var remote struct{ Bucket string }
		if data, err := json.Marshal(tx.Remote); err == nil && json.Unmarshal(data, &remote) == nil {
			e.bucket = remote.Bucket
		}
	}
	return e
}

func sameFolder(a, b string) bool {
	first, err := os.Stat(a)
	if err != nil {
		return false
	}
	second, err := os.Stat(b)
	return err == nil && os.SameFile(first, second)
}

// locate completes an UnfinishedError in err. Only the first destination of a
// batch lists the others. Read its record if the operator selected it, too.
func locate(err error, paths []string, bucket *BucketState) error {
	e, ok := errors.AsType[*UnfinishedError](err)
	if !ok || e.damaged || len(e.batch) != 0 {
		return err
	}
	if e.leader == "" {
		e.batch = paths // The record was never written. Recovery accepts idle folders.
		if bucket != nil {
			e.bucket = bucket.BucketName()
		}
		return err
	}
	if i := slices.IndexFunc(paths, func(path string) bool { return sameFolder(path, e.leader) }); i >= 0 {
		if tx, openErr := open(paths[i]); openErr == nil {
			// Another import may have used the first folder since.
			if tx.load() == nil && tx.ID == e.id && tx.Leader == e.leader && slices.Contains(tx.Paths, e.member) {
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
