// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// A Folder says what a destination contained when Inspect read it.
type Folder struct {
	manifest string // Digest, or "" without an earlier import.
	size     int64  // Of the files that an import replaces.
}

// Inspect checks destinations before a discovery, which can take hours. It
// refuses an active or unfinished publication, and a folder where files or hard
// links cannot be created. It leaves nothing behind. Publish repeats every
// check. Pass each Folder to Publish as Generation.Since.
func Inspect(paths []string, bucket *BucketState) (map[string]Folder, error) {
	folders := make(map[string]Folder, len(paths))
	writable := make(map[string]bool)
	for _, path := range paths {
		folder, err := inspect(path)
		if err != nil {
			return nil, fmt.Errorf("checking %s: %w", path, locate(err, paths, bucket))
		}
		folders[path] = folder
		dir := existingFolder(path)
		if writable[dir] {
			continue
		}
		if err := tryWrite(dir); err != nil {
			return nil, fmt.Errorf("cannot publish to %s: %w", path, err)
		}
		writable[dir] = true
	}
	return folders, nil
}

// CheckWritable tries to create files and hard links in a folder, or in its
// closest parent that exists. It leaves nothing behind.
func CheckWritable(path string) error {
	if err := tryWrite(existingFolder(path)); err != nil {
		return fmt.Errorf("cannot write to %s: %w", path, err)
	}
	return nil
}

func inspect(path string) (folder Folder, err error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return folder, nil // Publish creates it.
	}
	if err != nil {
		return folder, err
	}
	if !info.IsDir() {
		return folder, errNoFolder
	}
	tx, err := open(path)
	if err != nil {
		return folder, err
	}
	defer func() { err = errors.Join(err, tx.close()) }()
	// Without a journal nobody is writing. Do not take the lock then: it could
	// stop another import that is just about to publish.
	if tx.hasJournal() {
		if err := tx.tryLock(false); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return folder, err
		}
		if err := tx.idle(); err != nil {
			return folder, err
		}
	}
	old, err := tx.readManifest(manifestName)
	if errors.Is(err, fs.ErrNotExist) {
		return folder, nil
	}
	if err != nil {
		return folder, err
	}
	folder.manifest = old.Files[manifestName]
	for name := range old.Files {
		if info, err := tx.root.Lstat(name); err == nil { // Preflight and Publish refuse a lost file.
			folder.size += info.Size()
		}
	}
	return folder, nil
}

// existingFolder returns the path or its closest parent that exists.
func existingFolder(path string) string {
	path = filepath.Clean(path)
	for {
		parent := filepath.Dir(path)
		if _, err := os.Stat(path); err == nil || parent == path {
			return path
		}
		path = parent
	}
}

// tryWrite does once what publication does with each file. Permission bits
// alone do not show access lists, read-only mounts or missing hard links.
func tryWrite(dir string) error {
	private, err := os.MkdirTemp(dir, ".terraformer-check-*")
	if err != nil {
		return err
	}
	return errors.Join(CheckFiles(private), os.Remove(private))
}

// CheckFiles tries to create a file and a hard link in a folder, like the
// writer of a report. It creates no folder and leaves nothing behind.
func CheckFiles(dir string) (err error) {
	f, err := os.CreateTemp(dir, ".terraformer-check-*")
	if err != nil {
		return err
	}
	link := f.Name() + ".link"
	defer func() {
		for _, name := range []string{link, f.Name()} {
			if removeErr := os.Remove(name); !errors.Is(removeErr, fs.ErrNotExist) {
				err = errors.Join(err, removeErr)
			}
		}
	}()
	_, err = f.WriteString("terraformer\n")
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err := os.Link(f.Name(), link); err != nil {
		return fmt.Errorf("the file system does not support hard links, which protect existing files; use another folder: %w", err)
	}
	return nil
}

// A Need is the estimated size of the output for one or more folders on one disk.
type Need struct {
	Folders map[string]Folder
	Size    int64
}

// SpaceWarning compares what the needs take, one after another, with the free
// space. Both numbers are estimates: quotas, compression, clones and other
// programs change them. So it returns a text and never an error.
func SpaceWarning(needs []Need) string {
	return spaceWarning(needs, freeSpace)
}

func spaceWarning(needs []Need, freeSpace func(dir string) (disk uint64, free int64, ok bool)) string {
	type usage struct {
		path              string
		added, peak, free int64
	}
	disks := make(map[uint64]*usage)
	for _, need := range needs {
		var old int64
		var path string
		for name, folder := range need.Folders {
			old += folder.size
			path = max(path, name)
		}
		disk, free, ok := freeSpace(existingFolder(path))
		if !ok {
			continue
		}
		u := disks[disk]
		if u == nil {
			u = &usage{path: path, free: free}
			disks[disk] = u
		}
		// The new files and a copy of the old ones exist next to the old ones.
		u.peak = max(u.peak, u.added+need.Size+old)
		u.added += need.Size - old
	}
	text := ""
	for _, u := range disks {
		if u.peak > u.free {
			text += fmt.Sprintf("the disk of %s may be too small: the import needs about %s, and %s are free. ", u.path, megabytes(u.peak), megabytes(u.free))
		}
	}
	return text
}

func megabytes(bytes int64) string { return fmt.Sprintf("%.1f MB", float64(bytes)/1e6) }
