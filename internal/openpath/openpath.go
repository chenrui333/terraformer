// SPDX-License-Identifier: Apache-2.0

// Package openpath finds the folder that the system opens files from.
package openpath

import (
	"path/filepath"
	"runtime"
)

// Resolve returns a path without links, for the same file that os.Open would
// open. Windows removes "link\.." from the text of a path before it follows a
// link. Other systems follow the link first, as EvalSymlinks always does.
func Resolve(path string) (string, error) {
	if runtime.GOOS == "windows" {
		var err error
		if path, err = filepath.Abs(path); err != nil {
			return "", err
		}
	}
	return filepath.EvalSymlinks(path)
}
