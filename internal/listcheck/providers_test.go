// SPDX-License-Identifier: Apache-2.0

// The race detector would multiply several gigabytes of SDK types.
//go:build !race

package listcheck

import (
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

func TestProvidersReadWholeLists(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	// Other packages compile beside this one, so collect the parsed SDK
	// sources early.
	defer debug.SetGCPercent(debug.SetGCPercent(25))
	fset, packages, err := Load(root, "./providers/...")
	if err != nil {
		t.Fatal(err)
	}
	for _, finding := range Check(fset, packages) {
		t.Error(strings.TrimPrefix(finding.String(), root+string(filepath.Separator)))
	}
}
