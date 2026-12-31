// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"strings"

	"github.com/chenrui333/terraformer/internal/upgrade/replacements"
)

var forced = replacements.Forced // Tests replace it.

// replaces reports that a provider replaces an object if an argument changes or
// is removed. It knows only the minor version that the plugin check asked.
func replaces(typ, path, constraint string, removed bool) bool {
	minor := minorVersion(constraint)
	return minor != "" && forced(typ, path, minor, removed)
}

// minorVersion reads a constraint that allows only patches of one version, as
// an import writes it. Others return nothing.
func minorVersion(constraint string) string {
	text := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(constraint, "~>"), "="))
	numbers := strings.Split(text, ".")
	if len(numbers) != 3 || strings.Trim(text, "0123456789.") != "" {
		return ""
	}
	return numbers[0] + "." + numbers[1]
}
