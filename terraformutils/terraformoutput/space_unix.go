//go:build linux || darwin

// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"os"
	"syscall"
)

// freeSpace returns what the current user can still write to the disk of a folder.
func freeSpace(dir string) (disk uint64, free int64, ok bool) {
	var fs syscall.Statfs_t
	info, err := os.Stat(dir)
	if err != nil || syscall.Statfs(dir, &fs) != nil {
		return 0, 0, false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	// Linux and macOS use different integer types here.
	disk, size := uint64(stat.Dev), int64(fs.Bsize) //nolint:unconvert // only compared; a small block size
	return disk, int64(fs.Bavail) * size, true      // #nosec G115 -- below 8 EiB
}
