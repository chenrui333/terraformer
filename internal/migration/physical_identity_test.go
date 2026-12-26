// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

func TestBilateralPhysicalIdentity(t *testing.T) {
	const account = "111111111111"
	const policy = "/arn:aws:iam::aws:policy/team/ReadOnlyAccess"
	const legacy = "aws_dynamodb_global_table"
	type side struct{ account, region, id, attrs string }
	review := func(t *testing.T, kind string, left, right side, conflict bool) {
		t.Helper()
		dir := t.TempDir()
		prepare := func(name string, scope side) (inventory.Snapshot, relationships.Report, adoption.Report) {
			t.Helper()
			s := inventory.Snapshot{Version: 1, Provider: "aws", Account: scope.account, Region: scope.region,
				Collections: []inventory.Collection{{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{{ID: scope.id, Ownership: "account"}}}}}
			attrs := fmt.Sprintf(`"id":%q`, scope.id)
			if scope.attrs != "" {
				attrs = scope.attrs
			}
			if scope.region == "global" {
				stamp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
				s.Version = inventory.Version2
				s.Provenance = &inventory.Provenance{Partition: "aws", EndpointRegion: "us-east-1", StartedAt: stamp, CompletedAt: stamp,
					TerraformerVersion: "test", SelectedTypes: []string{kind}, ReadPermissions: map[string]string{kind: "iam:ListPolicies"}}
				principal, arn, _ := strings.Cut(scope.id, "/")
				entity := strings.TrimSuffix(strings.TrimPrefix(kind, "aws_iam_"), "_policy_attachment")
				attrs += fmt.Sprintf(`,%q:%q,"policy_arn":%q`, entity, principal, arn)
			}
			if err := s.Normalize(); err != nil {
				t.Fatal(err)
			}
			g, err := relationships.BuildMigration([]inventory.Snapshot{s})
			if err != nil {
				t.Fatal(err)
			}
			state := fmt.Sprintf(`{"version":4,"lineage":%q,"resources":[{"mode":"managed","type":%q,"name":"owner","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{%s}}]}]}`, name, kind, attrs)
			path := filepath.Join(dir, name+".tfstate")
			if err := os.WriteFile(path, []byte(state), 0600); err != nil {
				t.Fatal(err)
			}
			owners, err := adoption.CompareSnapshot(s, []string{path}, []string{"1:aws:" + scope.account + ":" + scope.region}, nil, "")
			if err != nil || len(owners.Findings) != 1 || owners.Findings[0].Status != "managed" {
				t.Fatalf("unverified %s owner: %+v, %v", name, owners, err)
			}
			return s, g, owners
		}
		a, l, source := prepare("source", left)
		b, r, destination := prepare("destination", right)
		out, err := Bilateral(a, b, l, r, &source, &destination, comparison.Report{}, "", true)
		if err != nil {
			t.Fatal(err)
		}
		for i, report := range []*Report{&out, out.Destination} {
			n := report.Nodes[0]
			if slices.Contains(n.Reasons, "cross_state_conflict") != conflict || n.Blocked != conflict || (report.ExitCode == 6) != conflict {
				t.Fatalf("side %d: want conflict=%t; got exit %d, node %+v", i, conflict, report.ExitCode, n)
			}
			if n.Key != []string{l.Nodes[0].Key, r.Nodes[0].Key}[i] {
				t.Fatalf("physical comparison changed displayed key: %s", n.Key)
			}
		}
	}
	for _, entity := range []string{"role", "user", "group"} {
		t.Run(entity, func(t *testing.T) {
			kind := "aws_iam_" + entity + "_policy_attachment"
			left := side{account, "global", "App+Ops" + policy, ""}
			review(t, kind, left, side{account, "global", "app+ops" + policy, ""}, true)
			review(t, kind, left, side{account, "global", "app+ops" + strings.ToLower(policy), ""}, false)
		})
	}
	east := side{account, "us-east-1", "orders", ""}
	west := side{account, "us-west-2", "orders", ""}
	t.Run("legacy replicas", func(t *testing.T) { review(t, legacy, east, west, true) })
	t.Run("regional tables", func(t *testing.T) { review(t, "aws_dynamodb_table", east, west, false) })
	t.Run("different partition", func(t *testing.T) {
		review(t, legacy, east, side{account, "cn-north-1", "orders", ""}, false)
	})
	t.Run("different account", func(t *testing.T) {
		review(t, legacy, east, side{"222222222222", west.region, "orders", ""}, false)
	})
	t.Run("different table", func(t *testing.T) {
		review(t, legacy, east, side{account, west.region, "Orders", ""}, false)
	})
	const events = "arn:aws:events:us-east-1:111111111111:event-bus/orders"
	const group = "arn:aws:elasticloadbalancing:us-east-1:111111111111:targetgroup/web/0123456789abcdef"
	scaling := func(uid, name string) side {
		return side{account, "us-east-1", "arn:aws:autoscaling:us-east-1:111111111111:scalingPolicy:" + uid + ":autoScalingGroupName/" + name + ":policyName/cpu",
			`"id":"cpu","name":"cpu","autoscaling_group_name":"` + name + `"`}
	}
	queue := func(url string) side {
		return side{account, "us-east-1", "arn:aws:sqs:us-east-1:111111111111:jobs", `"id":"` + url + `/111111111111/jobs"`}
	}
	rule := func(id string) side { return side{account, "us-east-1", "orders/nightly", `"id":"` + id + `"`} }
	target := func(id string) side {
		return side{account, "us-east-1", group + ",i-12345678,80", `"id":"` + group + id + `","target_group_arn":"` + group + `","target_id":"i-12345678","port":80`}
	}
	permission := func(id string) side {
		digest := sha256.Sum256([]byte("vpc-endpoint/*"))
		return side{account, "us-east-1", fmt.Sprintf("vpce-svc-12345678/%x", digest), `"id":"` + id + `","vpc_endpoint_service_id":"vpce-svc-12345678","principal_arn":"*"`}
	}
	for _, tc := range []struct {
		name, kind  string
		left, right side
		conflict    bool
	}{
		{"recreated policy", "aws_autoscaling_policy", scaling("1111", "blue"), scaling("2222", "blue"), true},
		{"policies on two groups", "aws_autoscaling_policy", scaling("1111", "blue"), scaling("1111", "green"), false},
		{"queue URL spellings", "aws_sqs_queue", queue("https://queue.amazonaws.com"), queue("https://sqs.us-east-1.amazonaws.com"), true},
		{"rule bus spellings", "aws_cloudwatch_event_rule", rule("orders/nightly"), rule(events + "/nightly"), true},
		{"target ID formats", "aws_lb_target_group_attachment", target("-20260101"), target(",i-12345678,80"), true},
		{"permission ID formats", "aws_vpc_endpoint_service_allowed_principal", permission("a-vpce-svc-123456781"), permission("vpce-svc-perm-0"), true},
	} {
		t.Run(tc.name, func(t *testing.T) { review(t, tc.kind, tc.left, tc.right, tc.conflict) })
	}
}
