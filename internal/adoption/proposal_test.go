// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestGlobalProposalProof(t *testing.T) {
	const policy = "arn:aws:iam::123456789012:policy/team/ReadOnlyAccess"
	const zone = "Z0123456789EXAMPLE"
	for _, tc := range []struct {
		kind, id, name, field, value, badValue, attrs, inconsistent string
	}{
		{"aws_iam_policy", policy, "ReadOnlyAccess", "path", "/team/", "/other/",
			`"arn":"` + policy + `","path":"/team/","name":"ReadOnlyAccess"`, `"path":"/other/"`},
		{"aws_route53_zone", zone, "fixture.example.test", "private", "false", "true",
			`"arn":"arn:aws:route53:::hostedzone/` + zone + `","zone_id":"` + zone + `"`, `"zone_id":"ZOTHER"`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			dir := t.TempDir()
			r := inventory.Resource{ID: tc.id, Name: tc.name, Ownership: "account", Evidence: []string{"caller-account"}, Config: map[string]string{tc.field: tc.value}}
			s := inventory.Snapshot{Version: inventory.Version, Provider: "aws", Account: "123456789012", Region: "global",
				Collections: []inventory.Collection{{Type: tc.kind, Status: inventory.Complete, Resources: []inventory.Resource{r}}}}
			if err := s.Normalize(); err != nil {
				t.Fatal(err)
			}
			state := func(name, attrs string) string {
				t.Helper()
				path := filepath.Join(dir, name+".tfstate")
				data := `{"version":4,"resources":[]}`
				if attrs != "" {
					data = fmt.Sprintf(`{"version":4,"resources":[{"mode":"managed","type":%q,"name":"original","provider":"provider[\"registry.opentofu.org/hashicorp/aws\"].admin","instances":[{"attributes":{"id":%q,%s}}]}]}`, tc.kind, tc.id, attrs)
				}
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
				return path
			}
			empty, owned := state("empty", ""), state("owned", tc.attrs)
			binding := []string{"1:aws:123456789012:global"}
			target := []string{"1:" + tc.kind + ".new=" + tc.id}
			if _, err := CompareSnapshot(s, []string{state("bad", tc.inconsistent)}, binding, target, ""); err == nil {
				t.Fatal("accepted conflicting state identity")
			}
			if _, err := CompareSnapshot(s, []string{owned}, nil, target, ""); err == nil {
				t.Fatal("unbound alias qualified for a proposal")
			}
			check := func(path string, targets []string, want string) {
				t.Helper()
				out, err := CompareSnapshot(s, []string{path}, binding, targets, "")
				if err != nil || len(out.Findings) != 1 {
					t.Fatalf("unexpected review: %+v %v", out, err)
				}
				f := out.Findings[0]
				if f.Block != want || want == "" && targets != nil && f.Withheld == "" {
					t.Fatalf("wanted %q, got %+v", want, f)
				}
			}
			check(empty, nil, "")
			check(owned, nil, "")
			check(empty, target, fmt.Sprintf("import {\n  to = %s.new\n  id = %q\n}", tc.kind, tc.id))
			check(owned, target, fmt.Sprintf("moved {\n  from = %[1]s.original\n  to   = %[1]s.new\n}", tc.kind))
			for _, change := range []func(*inventory.Resource){
				func(v *inventory.Resource) { v.Evidence = nil },
				func(v *inventory.Resource) { v.Evidence = []string{"caller-account", "controller-managed"} },
				func(v *inventory.Resource) { v.Ownership = "external" },
				func(v *inventory.Resource) { v.Config = nil },
				func(v *inventory.Resource) { v.Config = map[string]string{tc.field: tc.badValue} },
				func(v *inventory.Resource) { v.Name = "" },
			} {
				v := r
				change(&v)
				s.Collections[0].Resources[0] = v
				check(empty, target, "")
				check(owned, target, "")
			}
			if tc.kind == "aws_iam_policy" {
				managed := inventory.Resource{ID: "arn:aws:iam::aws:policy/ReadOnlyAccess", Name: r.Name, Config: map[string]string{"path": "/"}, Ownership: "external"}
				s.Collections[0].Resources[0] = managed
				out, err := CompareSnapshot(s, []string{owned}, binding, []string{"1:aws_iam_policy.new=" + managed.ID}, "")
				if err != nil || len(out.Findings) != 2 || out.Findings[0].Withheld != "foreign_owner" || out.Findings[0].Block != "" || len(out.Findings[0].Owners) != 0 {
					t.Fatalf("local name matched AWS-managed policy: %+v %v", out, err)
				}
				for _, path := range []string{"/service-role/", "/aws-service-role/", "/aws-reserved/sso.amazonaws.com/"} {
					v := r
					v.ID = strings.Replace(policy, "/team/", path, 1)
					v.Config = map[string]string{"path": path}
					s.Collections[0].Resources[0] = v
					check(empty, []string{"1:aws_iam_policy.new=" + v.ID}, "")
				}
			}
		})
	}
}
