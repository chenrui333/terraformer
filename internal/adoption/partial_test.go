// SPDX-License-Identifier: Apache-2.0

package adoption

import (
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

		{"registration with a server ID", "aws_lb_target_group_attachment", `"id":"` + testGroup + `-1","target_group_arn":"` + testGroup + `","target_id":"10.0.0.1","port":80,"quic_server_id":"0x1"`,
			[]string{testGroup + ",10.0.0.1,80", testGroup + ",10.0.0.2,80"}, []string{testGroup + ",10.0.0.1,80"}},
		{"registration without a target", "aws_lb_target_group_attachment", `"id":"` + testGroup + `-1","target_group_arn":"` + testGroup + `"`, []string{testGroup + ",10.0.0.1,80", testGroup + ",10.0.0.2,80"}, all},

		{"latest task definition", "aws_ecs_task_definition", `"id":"web","family":"web","track_latest":true,"arn":"` + ecs + `task-definition/web:3"`, []string{ecs + "task-definition/web:2", ecs + "task-definition/api:3"}, []string{ecs + "task-definition/web:2"}},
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

// The gate has to know about a claim even if no row matches what it names.
func TestUnresolvedAggregateConcernsScannedTypes(t *testing.T) {
	const kind = "aws_sqs_queue"
	claim := kind + ` "attributes":{"id":"https://queues.internal/123456789012/gone"}`
	s := identitySnapshot(t, "us-east-1", identityRows(kind, "arn:aws:sqs:us-east-1:123456789012:jobs"))
	inputs := StateInputs{Aggregates: true}
	r, err := inputs.Compare(s, []string{identityState(t, "", claim, `aws_unknown_type "attributes":{"id":"x"}`)}, []string{"1:aws:123456789012:us-east-1"}, nil, "")
	if err != nil || len(r.Aggregates) != 2 {
		t.Fatalf("%v %+v", err, r)
	}
	unscanned := identitySnapshot(t, "us-east-1", identityRows("aws_vpc"))
	elsewhere := identitySnapshot(t, "us-west-2", identityRows(kind))
	foreign := elsewhere
	foreign.Account = "210987654321"
	for _, a := range r.Aggregates {
		unresolved := strings.Contains(a.Address, kind)
		for _, tc := range []struct {
			snapshot inventory.Snapshot
			want     bool
		}{{s, unresolved}, {elsewhere, unresolved}, {unscanned, false}, {foreign, false}} {
			if a.Concerns(tc.snapshot) != tc.want {
				t.Errorf("%s in %s/%s: want %t", a.Address, tc.snapshot.Account, tc.snapshot.Region, tc.want)
			}
		}
	}
}
