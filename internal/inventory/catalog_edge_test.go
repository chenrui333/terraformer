// SPDX-License-Identifier: Apache-2.0

package inventory_test

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestEdgeStateIDs(t *testing.T) {
	const policy = "658327ea-f89d-4fab-a63d-7e88639e58f6"
	for _, tc := range []struct {
		kind, id string
		want     bool
	}{
		{"aws_iam_role_policy", "App@prod:read,write=1", true},
		{"aws_iam_role_policy", strings.Repeat("r", 64) + ":" + strings.Repeat("p", 128), true},
		{"aws_iam_role_policy", strings.Repeat("r", 65) + ":p", false},
		{"aws_iam_role_policy", "r:" + strings.Repeat("p", 129), false},
		{"aws_iam_role_policy", "App", false},
		{"aws_iam_role_policy", "App:read:write", false},
		{"aws_iam_role_policy", "App:", false},
		{"aws_cloudfront_distribution", "EDFDVBD632BHDS5", true},
		{"aws_cloudfront_distribution", "arn:aws:cloudfront::123456789012:distribution/EDFDVBD632BHDS5", false},
		{"aws_cloudfront_origin_access_control", "E327GJI25M56DG", true},
		{"aws_cloudfront_origin_access_control", policy, false},
		{"aws_cloudfront_cache_policy", policy, true},
		{"aws_cloudfront_cache_policy", "Managed-CachingOptimized", false},
	} {
		spec, ok := inventory.Lookup(tc.kind)
		if !ok || !spec.Global || spec.StateID.MatchString(tc.id) != tc.want {
			t.Errorf("%s %q: want match %t", tc.kind, tc.id, tc.want)
		}
	}
}

// Global version 2 evidence matches state in the same partition only, and an
// unmanaged edge resource never comes with a proposal.
func TestEdgeStateOwnership(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	snapshot := write("snapshot.json", `{"version":2,"provider":"aws","account":"123456789012","region":"global",
		"provenance":{"partition":"aws","endpoint_region":"us-east-1","started_at":"2026-01-01T00:00:00Z","completed_at":"2026-01-01T00:00:01Z","terraformer_version":"test",
			"selected_types":["aws_cloudfront_distribution","aws_iam_role_policy"],
			"read_permissions":{"aws_cloudfront_distribution":"cloudfront:ListDistributions","aws_iam_role_policy":"iam:ListRoles"}},
		"collections":[
			{"type":"aws_cloudfront_distribution","status":"complete","resources":[{"id":"E1","ownership":"account","evidence":["caller-account"]},{"id":"E2","ownership":"account","evidence":["caller-account"]}]},
			{"type":"aws_iam_role_policy","status":"complete","resources":[{"id":"App:read","ownership":"unknown"},{"id":"App:write","ownership":"unknown"}]}]}`)
	state := func(partition string) string {
		const provider = `"provider":"provider[\"registry.terraform.io/hashicorp/aws\"]"`
		return write(partition+".json", `{"version":4,"resources":[
			{"mode":"managed","type":"aws_cloudfront_distribution","name":"site",`+provider+`,"instances":[{"attributes":{"id":"E1","arn":"arn:`+partition+`:cloudfront::123456789012:distribution/E1"}}]},
			{"mode":"managed","type":"aws_iam_role_policy","name":"read",`+provider+`,"instances":[{"attributes":{"id":"App:read","role":"App","name":"read"}}]}]}`)
	}
	binding := []string{"1:aws:123456789012:global"}
	if _, err := adoption.Compare(snapshot, []string{state("aws-cn")}, binding, nil, ""); err == nil {
		t.Error("matched state from another partition")
	}
	report, err := adoption.Compare(snapshot, []string{state("aws")}, binding, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	type item struct {
		kind   string
		number int
	}
	owned := map[item]int{}
	for _, f := range report.Findings {
		if f.Block != "" {
			t.Errorf("proposed %s %d", f.Type, f.Item)
		}
		owned[item{f.Type, f.Item}] = len(f.Owners)
	}
	if want := map[item]int{
		{"aws_cloudfront_distribution", 1}: 1, {"aws_cloudfront_distribution", 2}: 0,
		{"aws_iam_role_policy", 1}: 1, {"aws_iam_role_policy", 2}: 0,
	}; !maps.Equal(owned, want) {
		t.Fatal(owned)
	}
}
