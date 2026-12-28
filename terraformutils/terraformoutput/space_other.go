//go:build !linux && !darwin

// SPDX-License-Identifier: Apache-2.0

package terraformoutput

// freeSpace is unknown here.
func freeSpace(string) (disk uint64, free int64, ok bool) { return 0, 0, false }
