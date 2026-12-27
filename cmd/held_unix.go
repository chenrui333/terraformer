//go:build !windows

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"errors"
	"os"
)

// openHeldFile removes the name of the file before anything is written to it.
func openHeldFile(dir string) (*os.File, error) {
	file, err := os.CreateTemp(dir, "terraformer-strict-*") // owner-only
	if err != nil {
		return nil, err
	}
	if err := os.Remove(file.Name()); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}
