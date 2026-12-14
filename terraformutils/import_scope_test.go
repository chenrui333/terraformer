// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
)

func TestImportScopeDigest(t *testing.T) {
	valid := regexp.MustCompile(`^[a-f0-9]{64}$`)
	seen := map[string]bool{}
	for _, tuple := range [][3]string{{"one", "a/b", "c"}, {"one", "a", "b/c"}, {"two", "a/b", "c"}} {
		key, err := ImportScopeDigest(t.Context(), tuple[0], tuple[1:]...)
		if err != nil || !valid.MatchString(key) || seen[key] {
			t.Fatalf("missing or ambiguous scope for %q: %v", tuple, err)
		}
		seen[key] = true
	}
	for _, target := range []string{"", " ", "\xff", "https://user:marker@example.org", "https://example.org?marker", "https://example.org#marker", "https://%zz-marker"} {
		if key, err := ImportScopeDigest(t.Context(), "one", target); key != "" || err == nil || strings.Contains(err.Error(), "marker") {
			t.Fatal("accepted or echoed an unsafe selector")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if key, err := ImportScopeDigest(ctx, "one", "target"); key != "" || !errors.Is(err, context.Canceled) {
		t.Fatal("canceled scope verification produced a usable digest")
	}
}
