// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

// Only a recorded absence can align. A snapshot that never recorded the field
// stays insufficient, even against another one with the same gap.
func TestOptionalFieldEvidence(t *testing.T) {
	const field = "retention_in_days"
	recorded := func(value string) string { return `,"` + field + `":"` + value + `"` }
	const mapping = `{"left":{"account":"111111111111","region":"us-east-1"},"right":{"account":"222222222222","region":"us-east-1"},"pairs":[{"logical_id":"logs","type":"aws_cloudwatch_log_group","left":"app","right":"app"%s}]}`
	for _, tc := range []struct {
		name, left, right, status, expected, reason string
		code                                        int
	}{
		{"both not set", recorded(inventory.NotSet), recorded(inventory.NotSet), "complete", "", "ready_for_review", 0},
		{"one side set", recorded(inventory.NotSet), recorded("30"), "complete", "", "configuration_drift", 2},
		{"approved change", recorded(inventory.NotSet), recorded("30"), "complete", `,"expected":[{"field":"` + field + `","left":"(not set)","right":"30"}]`, "ready_for_review", 0},
		{"both unrecorded", "", "", "complete", "", "insufficient_discovery", 3},
		{"older source", "", recorded(inventory.NotSet), "complete", "", "insufficient_discovery", 3},
		{"older destination", recorded(inventory.NotSet), "", "complete", "", "insufficient_discovery", 3},
		{"blank is unknown", recorded(""), recorded(inventory.NotSet), "complete", "", "insufficient_discovery", 3},
		{"null is unknown", `,"` + field + `":null`, recorded(inventory.NotSet), "complete", "", "insufficient_discovery", 3},
		{"interrupted scan", recorded(inventory.NotSet), recorded(inventory.NotSet), "incomplete", "", "insufficient_discovery", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := func(account, config, status string) inventory.Snapshot {
				s, err := inventory.Read(strings.NewReader(`{"version":1,"provider":"aws","account":"` + account + `","region":"us-east-1","collections":[{"type":"aws_cloudwatch_log_group","status":"` + status + `","resources":[{"id":"app","ownership":"account","config":{"log_group_class":"STANDARD","deletion_protection_enabled":"false","kms_key_id":"(not set)"` + config + `}}]}]}`))
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			source, destination := read("111111111111", tc.left, "complete"), read("222222222222", tc.right, tc.status)
			diff, err := comparison.CompareMigration(source, destination, strings.NewReader(strings.Replace(mapping, "%s", tc.expected, 1)))
			if err != nil {
				t.Fatal(err)
			}
			graph, err := relationships.BuildMigration([]inventory.Snapshot{source})
			if err != nil {
				t.Fatal(err)
			}
			owners := adoption.Report{Findings: []adoption.Finding{{Type: "aws_cloudwatch_log_group", Item: 1, Coverage: inventory.Complete, Status: "managed", Owners: []adoption.Owner{{State: 1}}}}}
			r, err := Review(source, graph, &owners, diff, "", false)
			if err != nil {
				t.Fatal(err)
			}
			if r.ExitCode != tc.code || !slices.Contains(r.Nodes[0].Reasons, tc.reason) {
				t.Fatalf("want exit %d with %s: %+v", tc.code, tc.reason, r)
			}
			// The marker is a configuration value and stays out of reports.
			if out, err := json.Marshal(r); err != nil || strings.Contains(string(out), inventory.NotSet) {
				t.Fatal("report exposes configuration", err)
			}
		})
	}
}
