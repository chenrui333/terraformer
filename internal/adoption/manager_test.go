// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// Every type with a proposal needs a decision about how to detect another
// manager. Discovery vets the tagged types; the others always carry a note.
func TestProposalManagerEvidence(t *testing.T) {
	const (
		policy = "arn:aws:iam::123456789012:policy/team/Read"
		secret = "arn:aws:secretsmanager:us-east-1:123456789012:secret:team/db-AbC123"
		vpc    = "vpc-0123456789abcdef0"
	)
	decisions := map[string]struct {
		resource inventory.Resource
		move     bool // No import is proposed.
		withheld bool // Tags must have been inspected.
		untagged bool // The list response never includes tags.
	}{
		"aws_vpc":                          {resource: inventory.Resource{ID: vpc}},
		"aws_subnet":                       {resource: inventory.Resource{ID: "subnet-0123456789abcdef0"}},
		"aws_security_group":               {resource: inventory.Resource{ID: "sg-0123456789abcdef0", Name: "app"}},
		"aws_db_instance":                  {resource: inventory.Resource{ID: "db-ABCDEFGHIJKLMNOPQRSTUVWXYZ"}, move: true},
		"aws_rds_cluster":                  {resource: inventory.Resource{ID: "orders"}},
		"aws_eks_pod_identity_association": {resource: inventory.Resource{ID: "dev,a-123", Config: map[string]string{"cluster_name": "dev"}}},
		"aws_secretsmanager_secret":        {resource: inventory.Resource{ID: secret, Name: "team/db"}, withheld: true},
		"aws_internet_gateway":             {resource: inventory.Resource{ID: "igw-0123456789abcdef0", Links: []inventory.Link{{Relation: "vpc", Type: "aws_vpc", ID: vpc, Account: testAccount}}}, withheld: true},
		"aws_efs_file_system":              {resource: inventory.Resource{ID: "fs-0123456789abcdef0"}, withheld: true},
		"aws_iam_role":                     {resource: inventory.Resource{ID: "app"}, untagged: true},
		"aws_iam_policy":                   {resource: inventory.Resource{ID: policy, Name: "Read", Config: map[string]string{"path": "/team/"}}, untagged: true},
		"aws_kms_alias":                    {resource: inventory.Resource{ID: "alias/app", Config: map[string]string{"target_key_id": testKey}}, untagged: true},
		"aws_route53_zone":                 {resource: inventory.Resource{ID: "Z0123456789EXAMPLE", Name: "example.test", Config: map[string]string{"private": "false"}}, untagged: true},
	}
	for _, kind := range inventory.Kinds() {
		canImport, canMove := ProposalEligibility(kind)
		if _, decided := decisions[kind]; decided != (canImport || canMove) {
			t.Errorf("%s: decide how proposals detect another manager", kind)
		}
	}
	for kind, tc := range decisions {
		t.Run(kind, func(t *testing.T) {
			spec, _ := inventory.Lookup(kind)
			region := "us-east-1"
			if spec.Global {
				region = "global"
			}
			state := identityState(t, "")
			attributes := `"id":"` + tc.resource.ID + `"`
			if kind == "aws_eks_pod_identity_association" {
				attributes = `"id":"a-123","association_id":"a-123","cluster_name":"dev"`
			}
			if tc.move {
				state = identityState(t, "", kind+` "attributes":{`+attributes+`}`)
			}
			review := func(r inventory.Resource) (Report, Finding) {
				t.Helper()
				collections := []inventory.Collection{{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{r}}}
				if kind == "aws_internet_gateway" {
					collections = append(collections, inventory.Collection{Type: "aws_vpc", Status: inventory.Complete, Resources: []inventory.Resource{{ID: vpc, Ownership: "account", Evidence: []string{"caller-account"}}}})
				}
				out, err := CompareSnapshot(identitySnapshot(t, region, collections...), []string{state}, []string{"1:aws:123456789012:" + region}, []string{"1:" + kind + ".new=" + r.ID}, "")
				if err != nil {
					t.Fatal(err)
				}
				return out, out.Findings[0]
			}
			observe := func(tags map[string]string) inventory.Resource {
				r := tc.resource
				r.Ownership, r.Evidence = "account", []string{"caller-account"}
				r.VetControllers(tags)
				return r
			}

			// Inspecting tags does not show which account owns the object.
			unproven := observe(map[string]string{})
			unproven.Evidence = []string{inventory.TagsInspected}
			if _, f := review(unproven); f.Block != "" || f.Ownership == "account" {
				t.Fatalf("tag inspection replaced caller evidence: %+v", f)
			}
			out, f := review(observe(nil))
			if tc.withheld {
				if f.Block != "" || f.Withheld != "unverified_ownership_or_coverage" || f.Note != "" {
					t.Fatalf("proposed without tag evidence: %+v", f)
				}
			} else {
				if f.Block == "" || f.Note != "manager_unverified" {
					t.Fatalf("hid the missing evidence or a shipped proposal: %+v", f)
				}
				var human bytes.Buffer
				if err := out.Human(&human); err != nil {
					t.Fatal(err)
				}
				note, block := strings.Index(human.String(), "manager_unverified: "), strings.Index(human.String(), "review for state")
				if note < 0 || note > block {
					t.Fatalf("note does not precede the block:\n%s", &human)
				}
				if raw, err := json.Marshal(out); err != nil || !bytes.Contains(raw, []byte(`"note":"manager_unverified"`)) {
					t.Fatalf("note missing from JSON: %s, %v", raw, err)
				}
			}
			if _, f := review(observe(map[string]string{"managed-by": "platform-team"})); tc.withheld != (f.Block == "") || !tc.withheld && f.Note != "manager_unverified" {
				t.Fatalf("ignored an unfamiliar manager: %+v", f)
			}
			if tc.untagged {
				return
			}
			if _, f := review(observe(map[string]string{"team": "data"})); f.Block == "" || f.Note != "" {
				t.Fatalf("inspected tags still need a note: %+v", f)
			}
			for _, tags := range []map[string]string{
				{"aws:cloudformation:stack-id": "x"}, {"aws:servicecatalog:provisionedProductArn": "x"}, {"managed-by": "external-secrets"}, {"services.k8s.aws/namespace": "x"},
			} {
				if _, f := review(observe(tags)); f.Block != "" || f.Withheld != "unverified_ownership_or_coverage" || f.Ownership != "external" || f.Note != "" {
					t.Fatalf("proposed an object with another manager: %+v", f)
				}
			}
		})
	}
}
