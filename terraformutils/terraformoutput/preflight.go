// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
)

var errLocalState = errors.New("cannot publish remote state over an existing local state")

func unmanagedFile(name string) error {
	return fmt.Errorf("refusing to overwrite unmanaged file %s; use a separate destination", name)
}

// Preflight reports what Publish would refuse about the destinations, and
// writes nothing. It uses only the path, owner and counts of each generation.
// It cannot see files that only rendering names, objects in a bucket, a full
// disk, or what changes until Publish runs. Publish repeats every check.
func Preflight(generations []Generation, remote bool) error {
	if remote && !bucketEnabled {
		return errLocalOnly
	}
	paths := make([]string, len(generations))
	for i, g := range generations {
		paths[i] = g.Path
	}
	if err := checkDestinations(paths); err != nil {
		return err
	}
	scratch := make([]byte, 32<<10)
	for _, g := range generations {
		if err := preflight(g, remote, scratch); err != nil {
			return fmt.Errorf("checking %s: %w", g.Path, locate(err, paths, nil))
		}
	}
	return nil
}

func preflight(g Generation, remote bool, scratch []byte) (err error) {
	info, err := os.Stat(g.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // Publish creates it.
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("the destination is not a directory")
	}
	tx, err := open(g.Path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, tx.close()) }()
	// Without a lock file, nobody has ever published here.
	if _, err := tx.root.Lstat(lockFile); !errors.Is(err, fs.ErrNotExist) {
		if err := tx.tryLock(false); err != nil {
			return err
		}
	}
	if err := tx.load(); err != nil {
		return err
	}
	if e := tx.unfinished(); e != nil {
		return e
	}
	if err := tx.readOld(g, remote); err != nil {
		return err
	}
	tx.scratch = scratch
	for _, name := range slices.Sorted(maps.Keys(tx.Old.Files)) {
		if err := tx.verify(name, tx.Old.Files[name]); err != nil {
			return err
		}
	}
	for _, name := range []string{stateName, manifestName} {
		if _, tracked := tx.Old.Files[name]; tracked {
			continue
		}
		if _, err := tx.root.Lstat(name); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if name == stateName && remote {
			return errLocalState
		}
		return unmanagedFile(name)
	}
	return nil
}
