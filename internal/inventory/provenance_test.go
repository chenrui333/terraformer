// SPDX-License-Identifier: Apache-2.0

package inventory_test

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

func golden(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name + ".golden.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSnapshotCanonicalVersions(t *testing.T) {
	for _, name := range []string{"v1", "v2"} {
		want := golden(t, name)
		s, err := inventory.Read(strings.NewReader(want))
		if err != nil {
			t.Fatal(err)
		}
		slices.Reverse(s.Collections)
		if p := s.Provenance; p != nil {
			slices.Reverse(p.SelectedTypes)
			p.StartedAt = p.StartedAt.In(time.FixedZone("offset", 3600))
		}
		if err := s.Normalize(); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := json.NewEncoder(&out).Encode(s); err != nil || out.String() != want {
			t.Fatalf("%s encoding: %v\n%s", name, err, out.String())
		}
	}
}

func TestSnapshotRejectsContradictions(t *testing.T) {
	input := golden(t, "v2")
	for _, tc := range [][2]string{
		{`"version":2`, `"version":1`},
		{`"partition":"aws-cn"`, `"partition":"aws"`},
		{`"partition":"aws-cn"`, `"partition":"aws-cn","partition":"aws-cn"`},
		{"03:04:06Z", "03:04:04Z"}, {"03:04:05Z", "invalid"},
		{"01234567", "unknown"}, {`"aws_iam_role",`, `"aws_route53_zone",`},
		{"route53:ListHostedZones", "route53:Other"}, {"iam:ListRoles", ""},
		{`"App"`, `"arn:aws:iam::123456789012:role/App"`},
		{`"App"`, `"App","links":[{"type":"aws_vpc","relation":"x","id":"vpc-a","region":"us-east-1"}]`},
	} {
		if _, err := inventory.Read(strings.NewReader(strings.Replace(input, tc[0], tc[1], 1))); err == nil {
			t.Errorf("accepted %q replaced with %q", tc[0], tc[1])
		}
	}
	if _, err := inventory.Read(strings.NewReader(strings.Replace(golden(t, "v1"), `"version":1`, `"version":2`, 1))); err == nil {
		t.Fatal("accepted missing provenance")
	}
	if _, err := inventory.Read(strings.NewReader(`{"version":3,"future":true}`)); err == nil || !strings.Contains(err.Error(), "unsupported inventory version") {
		t.Fatalf("unexpected future version error: %v", err)
	}
}

func TestGlobalSnapshotConsumers(t *testing.T) {
	cn := golden(t, "v2")
	commercial := strings.NewReplacer("aws-cn", "aws", "cn-north-1", "us-east-1", "123456789012", "222222222222").Replace(cn)
	read := func(raw string) inventory.Snapshot {
		t.Helper()
		s, err := inventory.Read(strings.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, other := range []string{commercial, strings.ReplaceAll(golden(t, "v1"), "123456789012", "222222222222")} {
		if _, err := comparison.Compare(strings.NewReader(cn), strings.NewReader(other), nil); err == nil {
			t.Fatal("compared global snapshots across incompatible partition evidence")
		}
		if _, err := relationships.Build([]inventory.Snapshot{read(cn), read(other)}, nil, "", false); err == nil {
			t.Fatal("joined global snapshots across incompatible partition evidence")
		}
	}
	later := strings.ReplaceAll(cn, "2026-01-02", "2026-02-01")
	report, err := comparison.Compare(strings.NewReader(cn), strings.NewReader(later), nil)
	if err != nil || report.Compared != 1 || len(report.Findings) != 1 || report.Findings[0].Kind != "unknown" {
		t.Fatalf("timestamps changed identity or denied coverage: %+v, %v", report, err)
	}
}
