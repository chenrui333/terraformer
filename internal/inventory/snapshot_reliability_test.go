// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

func snapshotSeed(t testing.TB, version string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + version + ".golden.json")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

func TestSnapshotMalformed(t *testing.T) {
	for _, version := range []string{"v1", "v2"} {
		seed := snapshotSeed(t, version)
		for name, input := range map[string]string{
			"invalid UTF-8":     strings.Replace(seed, "App", "A\xff", 1),
			"high surrogate":    strings.Replace(seed, "App", `\ud800`, 1),
			"low surrogate":     strings.Replace(seed, "App", `\udfff`, 1),
			"escaped duplicate": strings.Replace(seed, `"status":`, `"stat\u0075s":"denied","status":`, 1),
			"case variant":      strings.Replace(seed, `"status":`, `"STATUS":"denied","status":`, 1),
			"config duplicate":  strings.Replace(seed, `"App"`, `"App","config":{"é":"x","\u00e9":"y"}`, 1),
			"null config":       strings.Replace(seed, `"App"`, `"App","config":null`, 1),
			"null inference":    strings.Replace(seed, `"App"`, `"App","links":[{"id":"a","type":"t","relation":"x","inferred":null}]`, 1),
			"null owner":        strings.Replace(seed, `"App"`, `"App","owner_account":null`, 1),
			"nested arrays":     strings.Replace(seed, `"App"`, strings.Repeat("[", 512)+`"App"`+strings.Repeat("]", 512), 1),
			"second document":   seed + seed,
			"trailing junk":     seed + "!",
		} {
			t.Run(version+"/"+name, func(t *testing.T) {
				if got, err := Read(strings.NewReader(input)); err == nil || got.Collections != nil {
					t.Fatal("invalid input yielded inventory evidence")
				}
			})
		}
		for i := range seed {
			if _, err := Read(strings.NewReader(seed[:i])); err == nil {
				t.Fatalf("accepted truncated %s at byte %d", version, i)
			}
		}
	}
}

func TestSnapshotNullObservation(t *testing.T) {
	for _, version := range []string{"v1", "v2"} {
		input := strings.Replace(snapshotSeed(t, version), `"App"`, `"App","config":{"max_session_seconds":null}`, 1)
		s, err := Read(strings.NewReader(input))
		if err != nil {
			t.Fatal(err)
		}
		if value, ok := s.Collections[0].Resources[0].Config["max_session_seconds"]; !ok || value != "" {
			t.Fatalf("%s: lost unknown configuration observation", version)
		}
	}
}

func TestSnapshotProvenanceEncoding(t *testing.T) {
	if _, err := Read(strings.NewReader(strings.Replace(snapshotSeed(t, "v1"), `"version":1`, `"version":1,"provenance":null`, 1))); err == nil {
		t.Error("accepted null provenance on v1")
	}
	seed := snapshotSeed(t, "v2")
	for _, tc := range [][2]string{
		{`"iam:ListRoles"`, `"iam:Other","aws_iam_rol\u0065":"iam:ListRoles"`},
		{"2026-01-02T03:04:06Z", "9999-12-31T23:59:59-01:00"},
		{"2026-01-02T03:04:05Z", "0000-01-01T00:00:00+01:00"},
	} {
		if _, err := Read(strings.NewReader(strings.Replace(seed, tc[0], tc[1], 1))); err == nil {
			t.Errorf("accepted invalid provenance %s", tc[1])
		}
	}
}

func TestSnapshotUnicodeOrdering(t *testing.T) {
	for _, version := range []string{"v1", "v2"} {
		seed := snapshotSeed(t, version)
		const first = `{"id":"a","ownership":"account"}`
		const last = `{"id":"\ud834\udd1e","ownership":"account","config":{"Z":"\\ud800","z":"�"},"dependencies":["β","a"],"evidence":["z","b"],"links":[{"relation":"x","type":"t","id":"2"},{"relation":"x","type":"t","id":"1"}]}`
		input := strings.Replace(seed, `{"id":"App","ownership":"account"}`, last+","+first, 1)
		s, err := Read(strings.NewReader(input))
		if err != nil {
			t.Fatal(err)
		}
		r := s.Collections[0].Resources
		if len(r) != 2 || r[0].ID != "a" || r[1].ID != "𝄞" || r[1].Config["Z"] != `\ud800` || r[1].Config["z"] != "�" ||
			r[1].Dependencies[0] != "a" || r[1].Evidence[0] != "b" || r[1].Links[0].ID != "1" {
			t.Fatalf("lost or unordered evidence: %+v", r)
		}
	}
}

func TestSnapshotReadFailures(t *testing.T) {
	seed := snapshotSeed(t, "v2")
	if _, err := Read(io.MultiReader(strings.NewReader(seed), iotest.ErrReader(io.ErrUnexpectedEOF))); err == nil {
		t.Error("accepted read failure after complete JSON")
	}
	// The schema is non-recursive. A mismatched container must fail without
	// buffering an arbitrarily deep subtree.
	tail := strings.NewReader(strings.Repeat("[", 16384))
	if _, err := Read(io.MultiReader(strings.NewReader(`{"collections":[`), tail)); err == nil || tail.Len() == 0 {
		t.Error("did not stop at mismatched collection type")
	}
}

func TestSnapshotSizeBoundary(t *testing.T) {
	seed := snapshotSeed(t, "v2")
	limit := int64(len(seed))
	if err := decodeLimited(strings.NewReader(seed), &Snapshot{}, limit); err != nil {
		t.Fatal(err)
	}
	input := strings.NewReader(seed + "    ")
	if err := decodeLimited(input, &Snapshot{}, limit); err == nil || input.Len() != 3 {
		t.Fatal("oversized input accepted or read beyond the first excess byte")
	}
}

func FuzzSnapshotRead(f *testing.F) {
	for _, version := range []string{"v1", "v2"} {
		seed := snapshotSeed(f, version)
		f.Add(seed)
		f.Add(seed[:len(seed)-1])
		f.Add(strings.Replace(seed, "App", `\ud800`, 1))
		f.Add(strings.Replace(seed, `"id":`, `"id":"other","id":`, 1))
	}
	f.Fuzz(func(t *testing.T, input string) {
		if len(input) > 64<<10 {
			t.Skip()
		}
		s, err := Read(strings.NewReader(input))
		if err != nil {
			return
		}
		canonical, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		slices.Reverse(s.Collections)
		if s.Provenance != nil {
			slices.Reverse(s.Provenance.SelectedTypes)
		}
		for _, c := range s.Collections {
			slices.Reverse(c.Resources)
			for _, r := range c.Resources {
				slices.Reverse(r.Dependencies)
				slices.Reverse(r.Evidence)
				slices.Reverse(r.Links)
			}
		}
		if err := s.Normalize(); err != nil {
			t.Fatal(err)
		}
		if reordered, err := json.Marshal(s); err != nil || !bytes.Equal(canonical, reordered) {
			t.Fatal("reordering changed canonical evidence")
		}
		next, err := Read(bytes.NewReader(canonical))
		if err != nil {
			t.Fatal(err)
		}
		again, err := json.Marshal(next)
		if err != nil || !bytes.Equal(canonical, again) {
			t.Fatal("canonical snapshot changed on round trip")
		}
	})
}
