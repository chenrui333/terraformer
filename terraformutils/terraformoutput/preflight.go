// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"context"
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

var errNoFolder = errors.New("the destination is not a directory")

// Preflight reports what Publish would refuse about the destinations, and
// writes nothing. It uses only the path, owner and counts of each generation.
// It cannot see files that only rendering names, a missing permission to write
// to a bucket, a full disk, or what changes until Publish runs. Publish repeats
// every check.
func Preflight(ctx context.Context, generations []Generation, bucket *BucketState) error {
	if bucket != nil && !bucketEnabled {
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
	states := make([]string, len(generations))
	for i, g := range generations {
		old, err := preflight(g, bucket != nil, scratch)
		if err != nil {
			return fmt.Errorf("checking %s: %w", g.Path, locate(err, paths, bucket))
		}
		states[i] = old.Remote
	}
	if bucket == nil {
		return nil
	}
	return bucket.check(ctx, paths, states)
}

// preflight returns the manifest of the earlier output, if there is one.
func preflight(g Generation, remote bool, scratch []byte) (old manifest, err error) {
	info, err := os.Stat(g.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return old, nil // Publish creates it.
	}
	if err != nil {
		return old, err
	}
	if !info.IsDir() {
		return old, errNoFolder
	}
	tx, err := open(g.Path)
	if err != nil {
		return old, err
	}
	defer func() { err = errors.Join(err, tx.close()) }()
	// Without a lock file, nobody has ever published here.
	if _, err := tx.root.Lstat(lockFile); !errors.Is(err, fs.ErrNotExist) {
		if err := tx.tryLock(false); err != nil {
			return old, err
		}
	}
	if err := tx.load(); err != nil {
		return old, err
	}
	if e := tx.unfinished(); e != nil {
		return old, e
	}
	if err := tx.readOld(g, remote); err != nil {
		return old, err
	}
	tx.scratch = scratch
	for _, name := range slices.Sorted(maps.Keys(tx.Old.Files)) {
		if err := tx.verify(name, tx.Old.Files[name]); err != nil {
			return old, err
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
			return old, errLocalState
		}
		return old, unmanagedFile(name)
	}
	return tx.Old, nil
}
