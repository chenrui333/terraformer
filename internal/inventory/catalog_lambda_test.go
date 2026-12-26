// SPDX-License-Identifier: Apache-2.0

package inventory_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/inventory"
)

// Aliases and URLs come from an incomplete function list. A row must still
// find its state owner, and a state object with no row must not look deleted.
func TestLambdaStateOwners(t *testing.T) {
	const (
		function = "arn:aws:lambda:us-east-1:123456789012:function:worker"
		uuid     = "12345678-1234-4234-8234-123456789abc"
	)
	for _, tc := range []struct {
		name, kind, coverage, observed, state string
		owned                                 bool
	}{
		{"alias", "aws_lambda_alias", "incomplete", function + ":prod", `"id":"` + function + `:prod","arn":"` + function + `:prod","function_name":"worker","name":"prod"`, true},
		// A seeded import ID is not the state ID. It proves nothing by itself.
		{"alias import ID", "aws_lambda_alias", "incomplete", function + ":prod", `"id":"worker/prod","function_name":"worker","name":"prod"`, false},
		{"alias of another function", "aws_lambda_alias", "incomplete", function + ":prod", `"id":"` + function + `-2:prod","arn":"` + function + `-2:prod"`, false},
		{"URL", "aws_lambda_function_url", "incomplete", "worker", `"id":"worker","function_arn":"` + function + `"`, true},
		{"qualified URL", "aws_lambda_function_url", "incomplete", "worker/prod", `"id":"worker/prod","qualifier":"prod"`, true},
		{"URL of the alias", "aws_lambda_function_url", "incomplete", "worker", `"id":"worker/prod","qualifier":"prod"`, false},
		{"URL named by ARN", "aws_lambda_function_url", "incomplete", "worker", `"id":"` + function + `"`, false},
		{"mapping", "aws_lambda_event_source_mapping", "complete", uuid, `"id":"` + uuid + `","uuid":"` + uuid + `","arn":"arn:aws:lambda:us-east-1:123456789012:event-source-mapping:` + uuid + `"`, true},
		{"cluster providers", "aws_ecs_cluster_capacity_providers", "complete", "dev", `"id":"dev","cluster_name":"dev"`, true},
		// The importer accepts a cluster ARN and leaves it as the state ID.
		{"cluster providers by ARN", "aws_ecs_cluster_capacity_providers", "complete", "dev", `"id":"arn:aws:ecs:us-east-1:123456789012:cluster/dev","cluster_name":"dev"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			snapshot, state := filepath.Join(dir, "snapshot.json"), filepath.Join(dir, "state.json")
			for path, data := range map[string]string{
				snapshot: fmt.Sprintf(`{"version":1,"provider":"aws","account":"123456789012","region":"us-east-1","collections":[{"type":%q,"status":%q,"resources":[{"id":%q,"ownership":"account","evidence":["caller-account"]}]}]}`, tc.kind, tc.coverage, tc.observed),
				state:    fmt.Sprintf(`{"version":4,"resources":[{"mode":"managed","type":%q,"name":"old","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{%s}}]}]}`, tc.kind, tc.state),
			} {
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			report, err := adoption.Compare(snapshot, []string{state}, []string{"1:aws:123456789012:us-east-1"}, nil, "")
			if err != nil {
				t.Fatal(err)
			}
			owned := false
			for _, f := range report.Findings {
				if f.Status == "absent" || f.Status == "unmanaged" || f.Block != "" {
					t.Errorf("unproved claim: %+v", f)
				}
				owned = owned || f.Item != 0 && len(f.Owners) == 1
			}
			if owned != tc.owned {
				t.Errorf("owned=%t: %+v", owned, report.Findings)
			}
		})
	}
}

func TestLambdaAliasIdentity(t *testing.T) {
	const prefix = "arn:aws:lambda:us-east-1:123456789012:function:worker"
	spec, _ := inventory.Lookup("aws_lambda_alias")
	for id, want := range map[string]bool{
		prefix + ":prod": true, prefix + ":2-blue": true,
		"worker/prod": false, prefix: false, prefix + ":7": false, prefix + ":$LATEST": false,
	} {
		if spec.StateID.MatchString(id) != want {
			t.Errorf("%s: want match %t", id, want)
		}
	}
	// The inventory key is the ARN, which the importer rejects.
	if spec.ImportByID {
		t.Error("an alias ARN is not an import ID")
	}
}
