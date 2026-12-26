// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestCompositeStateOnlyCoverage(t *testing.T) {
	const share = "arn:aws:ram:us-east-1:123456789012:resource-share/12345678-1234-1234-1234-123456789abc"
	const subnet = "arn:aws:ec2:us-east-1:123456789012:subnet/subnet-12345678"
	const task = "arn:aws:ecs:us-east-1:123456789012:task-definition/worker:2"
	const table = "tgw-rtb-0123456789abcdef0"
	for _, tc := range []struct{ kind, attrs, want string }{
		{"aws_sns_topic_subscription", `"id":"arn:aws:sns:us-east-1:123456789012:orders:12345678-1234-1234-1234-123456789012","pending_confirmation":true`, "unsupported"},
		{"aws_ec2_fleet", `"id":"fleet-12345678-1234-1234-1234-123456789012","type":"instant"`, "unsupported"},
		{"aws_s3_bucket_policy", `"id":"logs--use1-az1--x-s3","bucket":"logs--use1-az1--x-s3"`, "unsupported"},
		{"aws_s3_bucket_versioning", `"id":"audit","bucket":"audit","versioning_configuration":[{"status":"Disabled"}]`, "unsupported"},
		{"aws_s3_bucket_server_side_encryption_configuration", `"id":"logs--use1-az1--x-s3","bucket":"logs--use1-az1--x-s3"`, "unsupported"},
		{"aws_s3_bucket_lifecycle_configuration", `"id":"logs--use1-az1--x-s3","bucket":"logs--use1-az1--x-s3"`, "unsupported"},
		{"aws_ram_principal_association", `"id":"` + share + `,210987654321","resource_share_arn":"` + share + `","principal":"210987654321"`, "unsupported"},
		{"aws_ram_resource_association", `"id":"` + share + `,` + subnet + `","resource_share_arn":"` + share + `","resource_arn":"` + subnet + `"`, "unsupported"},
		{"aws_lb_target_group_attachment", `"id":"` + testGroup + `,i-12345678,80","target_group_arn":"` + testGroup + `","target_id":"i-12345678","port":80`, "unsupported"},
		{"aws_vpc_endpoint_service_allowed_principal", `"id":"vpce-svc-perm-0","vpc_endpoint_service_id":"` + testService + `","principal_arn":"*"`, "unsupported"},
		{"aws_sqs_queue", `"id":"https://sqs.us-east-1.amazonaws.com/123456789012/jobs"`, "absent"},
		{"aws_cloudwatch_event_rule", `"id":"orders/nightly"`, "absent"},
		{"aws_autoscaling_policy", `"id":"cpu","autoscaling_group_name":"blue"`, "absent"},
		{"aws_ec2_transit_gateway_route", `"id":"` + table + `_10.0.0.0/8"`, "unsupported"},
		{"aws_ec2_transit_gateway_route_table_propagation", `"id":"` + table + `_tgw-attach-0123456789abcdef0"`, "unsupported"},
		{"aws_ec2_transit_gateway_route_table_association", `"id":"` + table + `_tgw-attach-0123456789abcdef0"`, "absent"},
		{"aws_ecs_task_definition", `"id":"worker","family":"worker","revision":2,"arn":"` + task + `"`, "absent"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "owner.tfstate")
			state := fmt.Sprintf(`{"version":4,"resources":[{"mode":"managed","type":%q,"name":"old","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{%s}}]}]}`, tc.kind, tc.attrs)
			if err := os.WriteFile(path, []byte(state), 0600); err != nil {
				t.Fatal(err)
			}
			s := inventory.Snapshot{Version: inventory.Version, Provider: "aws", Account: "123456789012", Region: "us-east-1",
				Collections: []inventory.Collection{{Type: tc.kind, Status: inventory.Complete, Resources: []inventory.Resource{}}}}
			if err := s.Normalize(); err != nil {
				t.Fatal(err)
			}
			r, err := CompareSnapshot(s, []string{path}, []string{"1:aws:123456789012:us-east-1"}, nil, "")
			if err != nil || len(r.Findings) != 1 {
				t.Fatalf("unexpected report: %+v, %v", r, err)
			}
			f := r.Findings[0]
			if f.Status != tc.want || len(f.Owners) != 1 || f.Owners[0].Address != tc.kind+".old" || f.Block != "" || tc.want == "unsupported" && f.Readiness != "unsupported" {
				t.Fatalf("want %s with owner retained, got %+v", tc.want, f)
			}
		})
	}
}
