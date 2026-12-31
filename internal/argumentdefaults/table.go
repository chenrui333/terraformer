// SPDX-License-Identifier: Apache-2.0

// Package argumentdefaults lists the arguments that a configuration needs even
// if their value is empty. The old plugin SDK gives an argument that is left out
// its default, and the schema does not contain defaults.
//
// The other files have one provider each, so that the binary for one provider
// does not carry all of them. tests/providers/qualify.py writes them from what
// the check in internal/statecompat found. Their first line is the version. Then
// there is one line for each type, without its prefix, and its arguments. Another
// version follows after @.
package argumentdefaults

import (
	"iter"
	"strings"
)

var tables = make(map[string]string) // by the prefix of a type

// For returns the arguments of a type for each version that the check asked.
func For(typ string) iter.Seq2[string, []string] {
	return func(yield func(string, []string) bool) {
		prefix, name, _ := strings.Cut(typ, "_")
		common, lines, _ := strings.Cut(tables[prefix], "\n")
		for line := range strings.Lines(lines) {
			fields := strings.Fields(line)
			known, version, ok := strings.Cut(fields[0], "@")
			if !ok {
				version = common
			}
			if known == name && !yield(version, fields[1:]) {
				return
			}
		}
	}
}
