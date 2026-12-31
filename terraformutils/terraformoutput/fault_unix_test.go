//go:build linux || darwin

// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"syscall"
	"testing"
)

// A full disk can also cut a file off in the middle. With a limit for the size
// of every file, the system writes the part that fits and refuses the rest.
func TestPublicationShortWrites(t *testing.T) {
	var before syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &before); err != nil {
		t.Fatal(err)
	}
	const step = 41 // Bytes. The records of a journal have about 2,000.
	eachChange(t, stride(), func(t *testing.T, limit int, paths []string) (bool, error) {
		short := before
		short.Cur = uint64(limit) * step // #nosec G115 -- small and positive
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &short); err != nil {
			t.Fatal(err)
		}
		err := Publish(t.Context(), batch(paths, "after"), nil)
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &before); err != nil {
			t.Fatal(err)
		}
		return err == nil, err
	})
}
