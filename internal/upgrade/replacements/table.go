// SPDX-License-Identifier: Apache-2.0

// Package replacements lists the arguments for which a provider plugin itself
// said that it replaces the object. The schema of a provider does not have this.
// An argument that is not in the list is unknown, not harmless.
//
// The other files have one provider each, so that the binary for one provider
// does not carry all of them. tests/providers/qualify.py writes them and
// compares them with the pinned plugins. Their first line is the version. Then
// there is one line for each type, without its prefix. Another version follows
// after @. The arguments of one block follow its name and a dot. A minus means
// that the provider also replaces the object if the argument is removed, and a
// minus in front that it does so only then.
package replacements

import (
	"slices"
	"strings"
)

var tables = make(map[string]string) // by the prefix of a type

// Forced reports that a provider replaces an object if an argument changes, or
// if it is removed. It knows only the minor version that the plugin check asked.
func Forced(typ, path, minor string, removed bool) bool {
	prefix, name, _ := strings.Cut(typ, "_")
	version, lines, _ := strings.Cut(tables[prefix], "\n")
	for line := range strings.Lines(lines) {
		fields := strings.Fields(line)
		known, other, ok := strings.Cut(fields[0], "@")
		if !ok {
			other = version
		}
		if known != name || !strings.HasPrefix(other, minor+".") {
			continue
		}
		block, leaf := "", path
		if i := strings.LastIndexByte(path, '.'); i >= 0 {
			block, leaf = path[:i+1], path[i+1:]
		}
		for _, group := range fields[1:] {
			i := strings.LastIndexByte(group, '.') + 1
			if group[:i] != block {
				continue
			}
			return slices.ContainsFunc(strings.Split(group[i:], ","), func(entry string) bool {
				if removed {
					return entry == leaf+"-" || entry == "-"+leaf
				}
				return entry == leaf || entry == leaf+"-"
			})
		}
	}
	return false
}
