// SPDX-License-Identifier: Apache-2.0

// Package selection validates provider keys shared by the local and release builders.
package selection

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

// Tags selects exactly the named provider commands, without touching source files.
func Tags(root string, names []string) (string, error) {
	if len(names) == 0 {
		return "", fmt.Errorf("select at least one provider")
	}
	tags := []string{"tfm_select"}
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if !keyPattern.MatchString(name) || seen[name] {
			return "", fmt.Errorf("invalid or duplicate provider key %q", name)
		}
		info, err := os.Stat(filepath.Join(root, "cmd", "provider_cmd_"+name+".go"))
		if err != nil || !info.Mode().IsRegular() {
			return "", fmt.Errorf("unknown provider %q", name)
		}
		seen[name] = true
		tags = append(tags, "tfm_"+name)
	}
	return strings.Join(tags, ","), nil
}
