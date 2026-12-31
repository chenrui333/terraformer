// SPDX-License-Identifier: Apache-2.0

package inventory

import "testing"

// A service can store any text, also the one that means no value.
func TestSetOptionalKeepsValuesApart(t *testing.T) {
	seen := map[string]string{}
	for _, value := range []string{"", NotSet, `"` + NotSet + `"`, `"\"` + NotSet + `\""`, "404.html", `"404.html"`} {
		config := map[string]string{}
		SetOptional(config, "field", value, true)
		if other, ok := seen[config["field"]]; ok {
			t.Errorf("%q and %q are both %q", value, other, config["field"])
		}
		seen[config["field"]] = value
	}
	if value, ok := seen[NotSet]; !ok || value != "" || seen["404.html"] != "404.html" {
		t.Errorf("%q", seen)
	}
}
