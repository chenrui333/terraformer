// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// A claim that cannot be joined still limits which rows it could mean. Only a
// partial identity that is present and consistent narrows it.
func TestPartialIdentity(t *testing.T) {
	const (
		scope    = "us-east-1:123456789012:"
		endpoint = "https://vpce-0123456789abcdef0-demo.sqs.us-east-1.vpce.amazonaws.com/"
		sqs      = "arn:aws:sqs:" + scope
		policy   = "arn:aws:autoscaling:" + scope + "scalingPolicy:11111111-1111-1111-1111-111111111111:autoScalingGroupName/"
		schedule = "arn:aws:autoscaling:" + scope + "scheduledUpdateGroupAction:11111111-1111-1111-1111-111111111111:autoScalingGroupName/"
		ecs      = "arn:aws:ecs:" + scope
		share    = "arn:aws:ram:" + scope + "resource-share/11111111-1111-1111-1111-111111111111"
		table    = "tgw-rtb-11111111111111111"
	)
	all := []string{"*"}
	for _, tc := range []struct {
		name, kind, attributes string
		rows, want             []string
	}{
		{"queue", "aws_sqs_queue", `"id":"` + endpoint + `123456789012/jobs","name":"jobs","arn":"` + sqs + `jobs"`, []string{sqs + "jobs", sqs + "jobs2"}, []string{sqs + "jobs"}},
		{"queue path only", "aws_sqs_queue", `"id":"http://queues.internal:8080/proxy/123456789012/jobs"`, []string{sqs + "jobs", sqs + "other"}, []string{sqs + "jobs"}},
		{"queue in another region", "aws_sqs_queue", `"id":"https://sqs.us-west-2.amazonaws.com/123456789012/jobs"`, []string{sqs + "jobs", sqs + "other"}, []string{sqs + "jobs"}},
		{"queue without a match", "aws_sqs_queue", `"id":"` + endpoint + `123456789012/gone"`, []string{sqs + "jobs", sqs + "other"}, nil},
		{"queue name conflict", "aws_sqs_queue", `"id":"` + endpoint + `123456789012/jobs","name":"other"`, []string{sqs + "jobs", sqs + "third"}, all},
		{"queue ARN conflict", "aws_sqs_queue", `"id":"` + endpoint + `123456789012/jobs","arn":"` + sqs + `other"`, []string{sqs + "jobs", sqs + "third"}, all},
		{"queue URL conflict", "aws_sqs_queue", `"id":"` + endpoint + `123456789012/jobs","url":"` + endpoint + `123456789012/other"`, []string{sqs + "jobs", sqs + "third"}, all},
		{"queue of another account", "aws_sqs_queue", `"id":"` + endpoint + `210987654321/jobs"`, []string{sqs + "jobs", sqs + "other"}, all},
		{"queue without a path", "aws_sqs_queue", `"id":"https://queues.internal/jobs"`, []string{sqs + "jobs", sqs + "other"}, all},
		{"queue with a malformed name", "aws_sqs_queue", `"id":"` + endpoint + `123456789012/a%20b"`, []string{sqs + "jobs", sqs + "other"}, all},

		{"rule on an unreadable bus", "aws_cloudwatch_event_rule", `"id":"b!/run","name":"run","event_bus_name":"b!"`,
			[]string{"run", "b/run", "c/run", "b/other"}, []string{"run", "b/run", "c/run"}},
		{"rule bus conflict", "aws_cloudwatch_event_rule", `"id":"b/run","name":"run","event_bus_name":"arn:aws:events:us-west-2:123456789012:event-bus/b"`, []string{"run", "b/run", "c/other"}, all},
		{"rule name conflict", "aws_cloudwatch_event_rule", `"id":"b/run","name":"other","event_bus_name":"b"`, []string{"run", "b/run"}, all},

		{"policy without a group", "aws_autoscaling_policy", `"id":"up","name":"up"`, []string{policy + "a:policyName/up", policy + "b:policyName/up", policy + "a:policyName/down"}, []string{policy + "a:policyName/up", policy + "b:policyName/up"}},
		{"policy seeded without a name", "aws_autoscaling_policy", `"id":"a/up","autoscaling_group_name":"a"`, []string{policy + "a:policyName/up", policy + "a:policyName/a/up", policy + "b:policyName/up"},
			[]string{policy + "a:policyName/up", policy + "a:policyName/a/up"}},
		{"policy name conflict", "aws_autoscaling_policy", `"id":"down","name":"up","autoscaling_group_name":"a"`, []string{policy + "a:policyName/up", policy + "b:policyName/other"}, all},
		{"policy without any name", "aws_autoscaling_policy", `"id":"a/up"`, []string{policy + "a:policyName/up", policy + "b:policyName/other"}, all},
		{"schedule without a group", "aws_autoscaling_schedule", `"id":"night"`, []string{schedule + "a:scheduledActionName/night", schedule + "a:scheduledActionName/day"}, []string{schedule + "a:scheduledActionName/night"}},

		{"schedule before import", "aws_autoscaling_schedule", `"id":"a/night"`, []string{schedule + "a:scheduledActionName/night", schedule + "b:scheduledActionName/night", schedule + "b:scheduledActionName/a/night"},
			[]string{schedule + "a:scheduledActionName/night", schedule + "b:scheduledActionName/a/night"}},
		{"policy ARN conflict", "aws_autoscaling_policy", `"id":"up","arn":"` + policy + `b:policyName/down"`, []string{policy + "a:policyName/up", policy + "b:policyName/down"}, all},
		{"policy ARN of another name", "aws_autoscaling_policy", `"id":"up","name":"up","arn":"` + policy + `pool:policyName/down"`, []string{policy + "a:policyName/up", policy + "pool:policyName/down"}, all},
		{"policy ARN of the same name", "aws_autoscaling_policy", `"id":"up","name":"up","arn":"` + policy + `pool:policyName/up"`, []string{policy + "pool:policyName/up", policy + "pool:policyName/down"}, []string{policy + "pool:policyName/up"}},
		{"seeded policy ARN of another name", "aws_autoscaling_policy", `"id":"a/up","autoscaling_group_name":"a","arn":"` + policy + `a:policyName/down"`, []string{policy + "a:policyName/up", policy + "a:policyName/down"}, all},
		{"seeded policy ARN of another group", "aws_autoscaling_policy", `"id":"a/up","autoscaling_group_name":"a","arn":"` + policy + `b:policyName/up"`, []string{policy + "a:policyName/up", policy + "b:policyName/up"}, all},
		{"rule ARN of another name", "aws_cloudwatch_event_rule", `"id":"b!/run","name":"run","event_bus_name":"b!","arn":"arn:aws:events:us-east-1:123456789012:rule/b/other"`, []string{"b/run", "b/other"}, all},
		{"registration with a server ID", "aws_lb_target_group_attachment", `"id":"` + testGroup + `-1","target_group_arn":"` + testGroup + `","target_id":"10.0.0.1","port":80,"quic_server_id":"0x1"`,
			[]string{testGroup + ",10.0.0.1,80", testGroup + ",10.0.0.2,80"}, []string{testGroup + ",10.0.0.1,80"}},
		{"registration of an IPv6 address", "aws_lb_target_group_attachment", `"id":"` + testGroup + `-1","target_group_arn":"` + testGroup + `","target_id":"2001:0DB8:0000:0000:0000:0000:0000:0001"`,
			[]string{testGroup + ",2001:db8::1,443,us-east-1a", testGroup + ",2001:db8::2,443,us-east-1a"}, []string{testGroup + ",2001:db8::1,443,us-east-1a"}},
		{"registration without a target", "aws_lb_target_group_attachment", `"id":"` + testGroup + `-1","target_group_arn":"` + testGroup + `"`, []string{testGroup + ",10.0.0.1,80", testGroup + ",10.0.0.2,80"}, all},

		{"latest task definition", "aws_ecs_task_definition", `"id":"web","family":"web","track_latest":true,"arn":"` + ecs + `task-definition/web:3"`, []string{ecs + "task-definition/web:2", ecs + "task-definition/api:3"}, []string{ecs + "task-definition/web:2"}},
		{"task definition ARN conflict", "aws_ecs_task_definition", `"id":"web","family":"web","arn":"` + ecs + `task-definition/api:3"`, []string{ecs + "task-definition/web:2", ecs + "task-definition/api:3"}, all},
		{"legacy service ARN", "aws_ecs_service", `"id":"` + ecs + `service/web","name":"web"`, []string{ecs + "service/a/web", ecs + "service/b/web", ecs + "service/a/api"}, []string{ecs + "service/a/web", ecs + "service/b/web"}},
		{"legacy service ARN conflict", "aws_ecs_service", `"id":"` + ecs + `service/web","name":"api"`, []string{ecs + "service/a/web", ecs + "service/a/other"}, all},
		{"shared resource", "aws_ram_resource_association", `"id":"` + share + `,malformed","resource_share_arn":"` + share + `"`, []string{memberKey(share, "a"), memberKey(share[:len(share)-1]+"2", "a")}, []string{memberKey(share, "a")}},
		{"unnormalized route", "aws_ec2_transit_gateway_route", `"id":"` + table + `_10.0.0.1/16"`, []string{table + "/10.0.0.0/16", "tgw-rtb-22222222222222222/10.0.0.0/16"}, []string{table + "/10.0.0.0/16"}},
		{"another type", "aws_backup_vault", `"id":"!"`, []string{"one", "two"}, all},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.want != nil && tc.want[0] == "*" {
				tc.want = tc.rows
			}
			s := identitySnapshot(t, "us-east-1", identityRows(tc.kind, tc.rows...))
			r, err := CompareSnapshot(s, []string{identityState(t, "", tc.kind+` "attributes":{`+tc.attributes+`}`)}, []string{"1:aws:123456789012:us-east-1"}, nil, "")
			if err != nil {
				t.Fatal(err)
			}
			if r.Unsupported != 1 {
				t.Errorf("claim no longer counted: %d", r.Unsupported)
			}
			for _, f := range r.Findings {
				id := s.Collections[0].Resources[f.Item-1].ID
				if want := slices.Contains(tc.want, id); f.Unresolved != want || f.Status == "unmanaged" && want || len(f.Owners) != 0 {
					t.Errorf("%s: %+v, want unresolved %t", id, f, want)
				}
			}
			// The other side reads the same claim, wherever it is reviewed.
			states, ambiguous := r.OutsideClaims(&s.Collections[0])(testAccount, "us-east-1", tc.rows[0])
			if len(states) != 0 || ambiguous != slices.Contains(tc.want, tc.rows[0]) {
				t.Errorf("opposite side: %v %t", states, ambiguous)
			}
		})
	}
}

func TestPartialRecordIdentity(t *testing.T) {
	record := func(rest string) string { return `"zone_id":"Z11111111","type":"A",` + rest }
	rows := []string{"Z11111111/www.example.com/A", "Z11111111/www.example.com/AAAA", "Z11111111/api.example.com/A", "Z22222222/www.example.com/A"}
	for _, tc := range []struct {
		name, attributes string
		want             []string
	}{
		{"relative name", record(`"id":"Z11111111_www_A","name":"www","fqdn":"www.example.com"`), rows[:1]},
		{"wildcard", record(`"id":"Z11111111_*.example.com_A","name":"*.example.com","fqdn":"*.example.com"`), nil},
		{"escaped", record(`"id":"Z11111111_\\141.example.com_A","name":"\\141.example.com","fqdn":"\\141.example.com"`), []string{rows[0], rows[2]}},
		{"no FQDN", record(`"id":"Z11111111_www_A","name":"www"`), []string{rows[0], rows[2]}},
		{"name conflict", record(`"id":"Z11111111_api.example.com_A","name":"api.example.com","fqdn":"www.example.com"`), []string{rows[0], rows[2]}},
		{"no zone", `"id":"x","name":"www","type":"A"`, rows},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identitySnapshot(t, "global", identityRows("aws_route53_record", rows...))
			r, err := CompareSnapshot(s, []string{identityState(t, "", `aws_route53_record "attributes":{`+tc.attributes+`}`)}, []string{"1:aws:123456789012:global"}, nil, "")
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, f := range r.Findings {
				if f.Unresolved {
					got = append(got, s.Collections[0].Resources[f.Item-1].ID)
				}
			}
			slices.Sort(got)
			want := slices.Sorted(slices.Values(tc.want))
			if !slices.Equal(got, want) || r.Unsupported != 1 {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}

// An unresolved claim is counted once per resource, whether or not a row
// matches what it names. It does not matter which side scanned the type.
func TestUnresolvedClaimsCount(t *testing.T) {
	const (
		queue = "aws_sqs_queue"
		grant = "aws_vpc_endpoint_service_allowed_principal"
		vpc   = "aws_vpc"
		local = "us-east-1"
		away  = "us-west-2"
	)
	gone := queue + ` "attributes":{"id":"https://queues.internal/123456789012/gone"}`
	permission := grant + ` "attributes":{"id":"vpce-svc-perm-0","vpc_endpoint_service_id":"` + testService + `","principal_arn":"*"}`
	registration := `aws_lb_target_group_attachment "attributes":{"id":"` + testGroup + `-1","target_group_arn":"` + testGroup + `","target_id":"10.0.0.1","port":80}`
	target := "aws_lb_target_group_attachment"
	mapping := filepath.Join(t.TempDir(), "mapping.json")
	const provider = `provider[\"registry.opentofu.org/hashicorp/aws\"].by`
	if err := os.WriteFile(mapping, []byte(`{"version":1,"workspaces":[{"state":1,"workspace":"mixed","lineage":"fixture","providers":[
{"provider":"`+provider+`[\"here\"]","account":"123456789012","region":"us-east-1"},
{"provider":"`+provider+`[\"there\"]","account":"123456789012","region":"us-west-2"}]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	mixed := func(kind string, here, there string) string {
		path := filepath.Join(t.TempDir(), "state.json")
		data := `{"version":4,"lineage":"fixture","resources":[{"mode":"managed","type":"` + kind + `","name":"old","instances":[
{"index_key":"a","provider":"` + provider + `[\"here\"]","attributes":` + here + `},{"index_key":"b","provider":"` + provider + `[\"there\"]","attributes":` + there + `}]}]}`
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	principal := func(id string) string {
		return `{"id":"` + id + `","vpc_endpoint_service_id":"` + testService + `","principal_arn":"*"}`
	}
	for _, tc := range []struct {
		name, state, mapping string
		here, there          []inventory.Collection
		want                 int
	}{
		{"no matching row", identityState(t, "", gone), "", []inventory.Collection{identityRows(queue)}, nil, 1},
		{"type scanned by the other side", identityState(t, "", gone), "", []inventory.Collection{identityRows(vpc)}, []inventory.Collection{identityRows(queue)}, 1},
		{"type scanned by neither side", identityState(t, "", gone), "", []inventory.Collection{identityRows(vpc)}, []inventory.Collection{identityRows(vpc)}, 0},
		{"unknown type", identityState(t, "", `aws_unknown_type "attributes":{"id":"x"}`), "", []inventory.Collection{identityRows(vpc)}, nil, 0},
		{"unobserved permission", identityState(t, "", permission), "", []inventory.Collection{identityRows(grant)}, nil, 1},
		{"observed permission", identityState(t, "", permission), "", []inventory.Collection{identityRows(grant, memberKey(testService, "vpc-endpoint/*"))}, nil, 0},
		{"unobserved registration", identityState(t, "", registration), "", []inventory.Collection{identityRows(target)}, nil, 1},
		{"unobserved vpc", identityState(t, "", vpc+` "attributes":{"id":"vpc-11111111"}`), "", []inventory.Collection{identityRows(vpc)}, nil, 0},
		{"one unresolved instance", mixed(queue, `{"id":"https://queues.internal/123456789012/gone"}`, `{"id":"https://sqs.us-west-2.amazonaws.com/123456789012/jobs"}`), mapping,
			[]inventory.Collection{identityRows(queue)}, []inventory.Collection{identityRows(queue)}, 1},
		{"unresolved in both scopes", mixed(queue, `{"id":"https://queues.internal/123456789012/gone"}`, `{"id":"https://queues.internal/123456789012/gone2"}`), mapping,
			[]inventory.Collection{identityRows(queue)}, []inventory.Collection{identityRows(queue)}, 1},
		{"unobserved there", mixed(grant, principal("vpce-svc-perm-0"), principal("vpce-svc-perm-1")), mapping,
			[]inventory.Collection{identityRows(grant, memberKey(testService, "vpc-endpoint/*"))}, []inventory.Collection{identityRows(grant)}, 1},
		{"observed there", mixed(grant, principal("vpce-svc-perm-0"), principal("vpce-svc-perm-1")), mapping,
			[]inventory.Collection{identityRows(grant, memberKey(testService, "vpc-endpoint/*"))}, []inventory.Collection{identityRows(grant, memberKey(testService, "/*"))}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identitySnapshot(t, local, tc.here...)
			var bind []string
			if tc.mapping == "" {
				bind = []string{"1:aws:123456789012:us-east-1"}
			}
			r, err := CompareSnapshot(s, []string{tc.state}, bind, nil, tc.mapping)
			if err != nil {
				t.Fatal(err)
			}
			if tc.there == nil {
				tc.there = []inventory.Collection{identityRows(vpc)}
			}
			other := identitySnapshot(t, away, tc.there...)
			if got := r.UnresolvedClaims(s, other); got != tc.want {
				t.Errorf("got %d, want %d: %+v", got, tc.want, r)
			}
			other.Account = "210987654321"
			if got := r.UnresolvedClaims(other); tc.name != "unobserved permission" && tc.name != "unobserved registration" && got != 0 {
				t.Errorf("reached another account: %d", got)
			}
		})
	}
}

// Whatever a state object leaves out or contradicts, it owns or marks every
// observed row that one of its fields names. If there is none, it is counted.
func TestPartialIdentityIsASuperset(t *testing.T) {
	const (
		scope = "us-east-1:123456789012:"
		url   = "https://sqs.us-east-1.amazonaws.com/123456789012/"
		ecs   = "arn:aws:ecs:" + scope
		share = "arn:aws:ram:" + scope + "resource-share/11111111-1111-1111-1111-11111111111"
		group = "arn:aws:elasticloadbalancing:" + scope + "targetgroup/"
	)
	scaling := func(kind, group, field, name string) string {
		return "arn:aws:autoscaling:" + scope + kind + ":11111111-1111-1111-1111-111111111111:autoScalingGroupName/" + group + ":" + field + "/" + name
	}
	type object = map[string]any
	type fixture struct {
		attributes object
		row        string
	}
	for kind, pair := range map[string][2]fixture{
		"aws_sqs_queue": {
			{object{"id": url + "a", "url": url + "a", "name": "a", "arn": "arn:aws:sqs:" + scope + "a"}, "arn:aws:sqs:" + scope + "a"},
			{object{"id": url + "b", "url": url + "b", "name": "b", "arn": "arn:aws:sqs:" + scope + "b"}, "arn:aws:sqs:" + scope + "b"}},
		"aws_cloudwatch_event_rule": {
			{object{"id": "x/a", "name": "a", "event_bus_name": "x", "arn": "arn:aws:events:" + scope + "rule/x/a"}, "x/a"},
			{object{"id": "y/b", "name": "b", "event_bus_name": "y", "arn": "arn:aws:events:" + scope + "rule/y/b"}, "y/b"}},
		"aws_autoscaling_policy": {
			{object{"id": "a", "name": "a", "autoscaling_group_name": "x", "arn": scaling("scalingPolicy", "x", "policyName", "a")}, scaling("scalingPolicy", "x", "policyName", "a")},
			{object{"id": "b", "name": "b", "autoscaling_group_name": "y", "arn": scaling("scalingPolicy", "y", "policyName", "b")}, scaling("scalingPolicy", "y", "policyName", "b")}},
		"aws_autoscaling_schedule": {
			{object{"id": "a", "scheduled_action_name": "a", "autoscaling_group_name": "x", "arn": scaling("scheduledUpdateGroupAction", "x", "scheduledActionName", "a")}, scaling("scheduledUpdateGroupAction", "x", "scheduledActionName", "a")},
			{object{"id": "b", "scheduled_action_name": "b", "autoscaling_group_name": "y", "arn": scaling("scheduledUpdateGroupAction", "y", "scheduledActionName", "b")}, scaling("scheduledUpdateGroupAction", "y", "scheduledActionName", "b")}},
		"aws_lb_target_group_attachment": {
			{object{"id": group + "a/0123456789abcdef-1", "target_group_arn": group + "a/0123456789abcdef", "target_id": "2001:db8:0::1", "port": 80}, group + "a/0123456789abcdef,2001:db8::1,80,us-east-1a"},
			{object{"id": group + "b/0123456789abcdef-1", "target_group_arn": group + "b/0123456789abcdef", "target_id": "2001:db8:0::2", "port": 81}, group + "b/0123456789abcdef,2001:db8::2,81,us-east-1a"}},
		"aws_ecs_task_definition": {
			{object{"id": "a", "family": "a", "revision": 1, "arn": ecs + "task-definition/a:1"}, ecs + "task-definition/a:1"},
			{object{"id": "b", "family": "b", "revision": 2, "arn": ecs + "task-definition/b:2"}, ecs + "task-definition/b:2"}},
		"aws_ecs_service": {
			{object{"id": ecs + "service/a", "name": "a", "arn": ecs + "service/x/a"}, ecs + "service/x/a"},
			{object{"id": ecs + "service/b", "name": "b", "arn": ecs + "service/y/b"}, ecs + "service/y/b"}},
		"aws_vpc_endpoint_service_allowed_principal": {
			{object{"id": "vpce-svc-perm-0", "vpc_endpoint_service_id": "vpce-svc-11111111", "principal_arn": "*"}, memberKey("vpce-svc-11111111", "future/*")},
			{object{"id": "vpce-svc-perm-1", "vpc_endpoint_service_id": "vpce-svc-22222222", "principal_arn": testRole}, memberKey("vpce-svc-22222222", "future/"+testRole)}},
		"aws_ram_resource_association": {
			{object{"id": share + "1,arn:aws:ec2:" + scope + "subnet/subnet-1", "resource_share_arn": share + "1", "resource_arn": "arn:aws:ec2:" + scope + "subnet/subnet-1"}, memberKey(share+"1", "arn:aws:ec2:"+scope+"subnet/subnet-1")},
			{object{"id": share + "2,arn:aws:ec2:" + scope + "subnet/subnet-2", "resource_share_arn": share + "2", "resource_arn": "arn:aws:ec2:" + scope + "subnet/subnet-2"}, memberKey(share+"2", "arn:aws:ec2:"+scope+"subnet/subnet-2")}},
		"aws_ec2_transit_gateway_route": {
			{object{"id": "tgw-rtb-11111111111111111_10.1.0.0/16", "transit_gateway_route_table_id": "tgw-rtb-11111111111111111", "destination_cidr_block": "10.1.0.0/16"}, "tgw-rtb-11111111111111111/10.1.0.0/16"},
			{object{"id": "tgw-rtb-22222222222222222_10.2.0.0/16", "transit_gateway_route_table_id": "tgw-rtb-22222222222222222", "destination_cidr_block": "10.2.0.0/16"}, "tgw-rtb-22222222222222222/10.2.0.0/16"}},
		"aws_eks_pod_identity_association": {
			{object{"id": "a-11111111111111111", "association_id": "a-11111111111111111", "cluster_name": "x", "association_arn": "arn:aws:eks:" + scope + "podidentityassociation/x/a-11111111111111111"}, "x,a-11111111111111111"},
			{object{"id": "a-22222222222222222", "association_id": "a-22222222222222222", "cluster_name": "y", "association_arn": "arn:aws:eks:" + scope + "podidentityassociation/y/a-22222222222222222"}, "y,a-22222222222222222"}},
		"aws_route53_record": {
			{object{"id": "Z11111111_a.example.com_A", "zone_id": "Z11111111", "name": "a.example.com", "fqdn": "a.example.com", "type": "A"}, "Z11111111/a.example.com/A"},
			{object{"id": "Z11111111_b.example.com_A", "zone_id": "Z11111111", "name": "b.example.com", "fqdn": "b.example.com", "type": "A"}, "Z11111111/b.example.com/A"}},
		"aws_iam_role_policy_attachment": {
			{object{"id": "opaque", "role": "a", "policy_arn": "arn:aws:iam::123456789012:policy/a"}, "a/arn:aws:iam::123456789012:policy/a"},
			{object{"id": "opaque", "role": "b", "policy_arn": "arn:aws:iam::123456789012:policy/b"}, "b/arn:aws:iam::123456789012:policy/b"}},
	} {
		t.Run(kind, func(t *testing.T) {
			region := "us-east-1"
			if kind == "aws_route53_record" || strings.HasPrefix(kind, "aws_iam_") {
				region = "global"
			}
			compare := func(attributes object, rows ...string) (Report, inventory.Snapshot, bool) {
				data, err := json.Marshal(attributes)
				if err != nil {
					t.Fatal(err)
				}
				s := identitySnapshot(t, region, identityRows(kind, rows...))
				r, err := CompareSnapshot(s, []string{identityState(t, "", kind+` "attributes":`+string(data))}, []string{"1:aws:123456789012:" + region}, nil, "")
				return r, s, err == nil // a stopped review cannot pass a gate
			}
			check := func(name string, attributes object, named ...string) {
				t.Helper()
				if r, s, ok := compare(attributes, pair[0].row, pair[1].row); ok {
					for _, f := range r.Findings {
						if f.Item == 0 || len(f.Owners) != 0 || f.Unresolved {
							continue
						}
						id := s.Collections[0].Resources[f.Item-1].ID
						owned := slices.ContainsFunc(r.Findings, func(f Finding) bool { return f.Item != 0 && len(f.Owners) != 0 })
						if slices.Contains(named, id) && !owned {
							t.Errorf("%s: missed %s", name, id)
						}
					}
				}
				if r, s, ok := compare(attributes); ok && r.UnresolvedClaims(s) != 1 &&
					!slices.ContainsFunc(r.Findings, func(f Finding) bool { return f.Status == "absent" }) {
					t.Errorf("%s: forgot the claim: %+v", name, r)
				}
			}
			check("complete", pair[0].attributes, pair[0].row)
			fields := slices.Sorted(maps.Keys(pair[0].attributes))
			for mask := range 1 << len(fields) {
				partial, mixed := maps.Clone(pair[0].attributes), maps.Clone(pair[0].attributes)
				for n, field := range fields {
					if mask&(1<<n) == 0 {
						continue
					}
					if field != "id" {
						delete(partial, field)
					}
					mixed[field] = pair[1].attributes[field]
				}
				name := strings.Join(slices.DeleteFunc(slices.Clone(fields), func(f string) bool { _, ok := partial[f]; return ok }), ",")
				check("without "+name, partial, pair[0].row)
				// An ARN names a whole object. Whatever else is missing, it
				// contradicts the ID of another one.
				for _, field := range []string{"arn", "association_arn"} {
					if other, recorded := pair[1].attributes[field]; recorded {
						foreign := maps.Clone(partial)
						foreign[field] = other
						check("foreign "+field+" without "+name, foreign, pair[0].row, pair[1].row)
					}
				}
				// These record every component once. A mix is another object.
				independent := kind == "aws_lb_target_group_attachment" || kind == "aws_vpc_endpoint_service_allowed_principal" ||
					kind == "aws_eks_pod_identity_association" || kind == "aws_iam_role_policy_attachment"
				if !independent && mask != 0 && mask != 1<<len(fields)-1 {
					check("contradicting "+name, mixed, pair[0].row, pair[1].row)
				}
			}
		})
	}
}
