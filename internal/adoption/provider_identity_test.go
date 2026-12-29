// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

const (
	testAccount = "123456789012"
	testGroup   = "arn:aws:elasticloadbalancing:us-east-1:123456789012:targetgroup/web/0123456789abcdef"
	testPolicy  = "arn:aws:autoscaling:us-east-1:123456789012:scalingPolicy:11111111-2222-3333-4444-555555555555:autoScalingGroupName/blue:policyName/cpu"
	testService = "vpce-svc-0123456789abcdef0"
	testKey     = "00000000-0000-0000-0000-000000000000"
	testKeyARN  = "arn:aws:kms:us-east-1:123456789012:key/" + testKey
	testRole    = "arn:aws:iam::210987654321:role/consumer"
)

func identityState(t *testing.T, provider string, instances ...string) string {
	t.Helper()
	return lineageState(t, "fixture", provider, instances...)
}

// Two states of one review need different lineages.
func lineageState(t *testing.T, lineage, provider string, instances ...string) string {
	t.Helper()
	resources := make([]string, 0, len(instances))
	for n, raw := range instances {
		kind, body, _ := strings.Cut(raw, " ")
		resources = append(resources, fmt.Sprintf(`{"mode":"managed","type":%q,"name":"old%d","provider":%q,"instances":[{%s}]}`, kind, n, `provider["registry.terraform.io/hashicorp/aws"]`+provider, body))
	}
	path := filepath.Join(t.TempDir(), "state.json")
	data := `{"version":4,"lineage":"` + lineage + `","resources":[` + strings.Join(resources, ",") + `]}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func identitySnapshot(t *testing.T, region string, collections ...inventory.Collection) inventory.Snapshot {
	t.Helper()
	s := inventory.Snapshot{Version: inventory.Version, Provider: "aws", Account: testAccount, Region: region, Collections: collections}
	if err := s.Normalize(); err != nil {
		t.Fatal(err)
	}
	return s
}

func identityRows(kind string, ids ...string) inventory.Collection {
	c := inventory.Collection{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{}}
	for _, id := range ids {
		c.Resources = append(c.Resources, inventory.Resource{ID: id, Ownership: "account"})
	}
	return c
}

func TestProviderStateIdentities(t *testing.T) {
	const (
		queue   = "aws_sqs_queue"
		rule    = "aws_cloudwatch_event_rule"
		policy  = "aws_autoscaling_policy"
		target  = "aws_lb_target_group_attachment"
		grant   = "aws_vpc_endpoint_service_allowed_principal"
		jobs    = "arn:aws:sqs:us-east-1:123456789012:jobs"
		url     = "https://sqs.us-east-1.amazonaws.com/123456789012/"
		events  = "arn:aws:events:us-east-1:123456789012:"
		partner = "aws.partner/example.com/acct/feed"
		lambda  = "arn:aws:lambda:us-east-1:123456789012:function:web"
	)
	port := `"target_group_arn":"` + testGroup + `","target_id":"10.0.0.1","port":80`
	permission := `"vpc_endpoint_service_id":"` + testService + `","principal_arn":"` + testRole + `"`
	for _, tc := range []struct {
		name, kind, observed, instance, want string
	}{
		{"queue", queue, jobs, `"attributes":{"id":"` + url + `jobs","url":"` + url + `jobs","name":"jobs","arn":"` + jobs + `"},"identity":{"url":"` + url + `jobs"}`, "managed"},
		{"queue without URL or ARN", queue, jobs, `"attributes":{"id":"` + url + `jobs"}`, "managed"},
		{"legacy queue", queue, jobs, `"attributes":{"id":"https://queue.amazonaws.com/123456789012/jobs","arn":"` + jobs + `"}`, "managed"},
		{"mixed queue spellings", queue, jobs, `"attributes":{"id":"http://us-east-1.queue.amazonaws.com/123456789012/jobs","url":"` + url + `jobs"}`, "managed"},
		{"FIFO queue", queue, jobs + ".fifo", `"attributes":{"id":"` + url + `jobs.fifo","name":"jobs.fifo"}`, "managed"},
		{"queue case", queue, jobs, `"attributes":{"id":"` + url + `Jobs"}`, "absent"},
		{"custom queue endpoint", queue, jobs, `"attributes":{"id":"http://localhost:4566/123456789012/jobs","arn":"` + jobs + `"}`, "unsupported"},
		{"queue account", queue, jobs, `"attributes":{"id":"https://sqs.us-east-1.amazonaws.com/210987654321/jobs"}`, "unsupported"},
		{"queue region", queue, jobs, `"attributes":{"id":"https://sqs.us-west-2.amazonaws.com/123456789012/jobs"}`, "unsupported"},
		{"queue ARN", queue, jobs, `"attributes":{"id":"` + url + `jobs","arn":"` + jobs + `-dlq"}`, "error"},
		{"queue URL", queue, jobs, `"attributes":{"id":"` + url + `jobs","url":"` + url + `other"}`, "error"},
		{"queue name", queue, jobs, `"attributes":{"id":"` + url + `jobs","name":"other"}`, "unsupported"},
		{"queue identity", queue, jobs, `"attributes":{"id":"` + url + `jobs"},"identity":{"url":"` + url + `other"}`, "error"},

		{"default rule", rule, "nightly", `"attributes":{"id":"nightly","name":"nightly","event_bus_name":"default","arn":"` + events + `rule/nightly"}`, "managed"},
		{"rule before buses", rule, "nightly", `"attributes":{"id":"nightly","name":"nightly","arn":"` + events + `rule/nightly"}`, "managed"},
		{"explicit default rule", rule, "nightly", `"attributes":{"id":"default/nightly"}`, "managed"},
		{"default bus ARN", rule, "nightly", `"attributes":{"id":"` + events + `event-bus/default/nightly","event_bus_name":"` + events + `event-bus/default","arn":"` + events + `rule/nightly"}`, "managed"},
		{"custom rule", rule, "orders/nightly", `"attributes":{"id":"orders/nightly","event_bus_name":"orders","arn":"` + events + `rule/orders/nightly"},"identity":{"name":"nightly"}`, "managed"},
		{"custom bus ARN", rule, "orders/nightly", `"attributes":{"id":"` + events + `event-bus/orders/nightly","event_bus_name":"orders","name":"nightly","arn":"` + events + `rule/orders/nightly"}`, "managed"},
		{"partner rule", rule, partner + "/nightly", `"attributes":{"id":"` + partner + `/nightly","event_bus_name":"` + partner + `"}`, "managed"},
		{"partner bus ARN", rule, partner + "/nightly", `"attributes":{"id":"` + events + "event-bus/" + partner + `/nightly","arn":"` + events + "rule/" + partner + `/nightly"}`, "managed"},
		{"same rule on another bus", rule, "nightly", `"attributes":{"id":"orders/nightly"}`, "absent"},
		{"unparsable bus", rule, "nightly", `"attributes":{"id":"orders/team/nightly"}`, "unsupported"},
		{"empty bus", rule, "nightly", `"attributes":{"id":"/nightly"}`, "unsupported"},
		{"rule bus", rule, "nightly", `"attributes":{"id":"nightly","event_bus_name":"orders"}`, "error"},
		{"rule name", rule, "nightly", `"attributes":{"id":"nightly","name":"weekly"}`, "unsupported"},
		{"rule ARN", rule, "nightly", `"attributes":{"id":"nightly","arn":"` + events + `rule/orders/nightly"}`, "error"},
		{"foreign bus", rule, "orders/nightly", `"attributes":{"id":"arn:aws:events:us-east-1:210987654321:event-bus/orders/nightly"}`, "error"},
		{"foreign bus attribute", rule, "orders/nightly", `"attributes":{"id":"orders/nightly","event_bus_name":"arn:aws:events:us-east-1:210987654321:event-bus/orders"}`, "unsupported"},

		{"policy", policy, testPolicy, `"attributes":{"id":"cpu","name":"cpu","autoscaling_group_name":"blue","arn":"` + testPolicy + `"},"identity":{"autoscaling_group_name":"blue","name":"cpu"}`, "managed"},
		{"policy without ARN", policy, testPolicy, `"attributes":{"id":"cpu","autoscaling_group_name":"blue"}`, "managed"},
		{"seeded policy", policy, testPolicy, `"attributes":{"id":"blue/cpu","name":"cpu","autoscaling_group_name":"blue"}`, "managed"},
		{"recreated policy", policy, testPolicy, `"attributes":{"id":"cpu","autoscaling_group_name":"blue","arn":"` + strings.Replace(testPolicy, "1111", "9999", 1) + `"}`, "managed"},
		{"same policy on another group", policy, testPolicy, `"attributes":{"id":"cpu","autoscaling_group_name":"green"}`, "absent"},
		{"policy without group", policy, testPolicy, `"attributes":{"id":"cpu","name":"cpu"}`, "unsupported"},
		{"ambiguous slash", policy, testPolicy, `"attributes":{"id":"blue/cpu","autoscaling_group_name":"blue"}`, "unsupported"},
		{"policy ARN group", policy, testPolicy, `"attributes":{"id":"cpu","autoscaling_group_name":"green","arn":"` + testPolicy + `"}`, "error"},
		{"policy name", policy, testPolicy, `"attributes":{"id":"cpu","name":"memory","autoscaling_group_name":"blue"}`, "unsupported"},
		{"policy identity", policy, testPolicy, `"attributes":{"id":"cpu","autoscaling_group_name":"blue"},"identity":{"autoscaling_group_name":"green"}`, "error"},

		{"target", target, testGroup + ",10.0.0.1,80", `"attributes":{"id":"` + testGroup + `,10.0.0.1,80",` + port + `}`, "managed"},
		{"generated target ID", target, testGroup + ",10.0.0.1,80,us-east-1a", `"attributes":{"id":"` + testGroup + `-20260101000000000000000001",` + port + `}`, "managed"},
		{"seeded target", target, testGroup + ",10.0.0.1,80,us-east-1a", `"attributes":{"id":"` + testGroup + `,10.0.0.1,80,us-east-1a",` + port + `,"availability_zone":"us-east-1a"}`, "managed"},
		{"lambda target", target, testGroup + "," + lambda + ",,all", `"attributes":{"id":"` + testGroup + "," + lambda + `","target_group_arn":"` + testGroup + `","target_id":"` + lambda + `","port":null}`, "managed"},
		{"different zone", target, testGroup + ",10.0.0.1,80,us-east-1a", `"attributes":{"id":"` + testGroup + `,10.0.0.1,80,us-east-1b",` + port + `,"availability_zone":"us-east-1b"}`, "unsupported"},
		{"different port", target, testGroup + ",10.0.0.1,81", `"attributes":{"id":"` + testGroup + `,10.0.0.1,80",` + port + `}`, "unsupported"},
		{"default port", target, testGroup + ",10.0.0.1,80", `"attributes":{"id":"` + testGroup + `,10.0.0.1","target_group_arn":"` + testGroup + `","target_id":"10.0.0.1"}`, "unsupported"},
		{"port only in ID", target, testGroup + ",10.0.0.1,80", `"attributes":{"id":"` + testGroup + `,10.0.0.1,80","target_group_arn":"` + testGroup + `","target_id":"10.0.0.1"}`, "unsupported"},
		{"QUIC target", target, testGroup + ",10.0.0.1,80", `"attributes":{"id":"` + testGroup + `,10.0.0.1,80",` + port + `,"quic_server_id":"0x0123456789abcdef"}`, "unsupported"},
		{"target ID", target, testGroup + ",10.0.0.1,80", `"attributes":{"id":"` + testGroup + `,10.0.0.2,80",` + port + `}`, "error"},
		{"target identity", target, testGroup + ",10.0.0.1,80", `"attributes":{"id":"` + testGroup + `,10.0.0.1,80",` + port + `},"identity":{"port":81}`, "unsupported"},

		{"KMS key ARN", "aws_kms_key", testKey, `"attributes":{"id":"` + testKeyARN + `","arn":"` + testKeyARN + `"}`, "managed"},
		{"KMS key ID", "aws_kms_key", testKey, `"attributes":{"id":"` + testKey + `","arn":"` + testKeyARN + `"}`, "managed"},
		{"KMS alias as key ID", "aws_kms_key", testKey, `"attributes":{"id":"alias/app","arn":"` + testKeyARN + `"}`, "unsupported"},
		{"KMS sibling ARN", "aws_kms_key", testKey, `"attributes":{"id":"` + testKey + `","arn":"` + testKeyARN + `0"}`, "error"},

		{"permission", grant, memberKey(testService, "vpc-endpoint/"+testRole), `"attributes":{"id":"vpce-svc-perm-0123456789abcdef0",` + permission + `}`, "managed"},
		{"untyped permission", grant, memberKey(testService, "/"+testRole), `"attributes":{"id":"a-` + testService + `12345",` + permission + `}`, "managed"},
		{"another principal", grant, memberKey(testService, "vpc-endpoint/*"), `"attributes":{"id":"vpce-svc-perm-0123456789abcdef0",` + permission + `}`, "unsupported"},
		{"unknown permission type", grant, memberKey(testService, "future/"+testRole), `"attributes":{"id":"vpce-svc-perm-0123456789abcdef0",` + permission + `}`, "unsupported"},
		{"permission without principal", grant, memberKey(testService, "vpc-endpoint/"+testRole), `"attributes":{"id":"vpce-svc-perm-0123456789abcdef0","vpc_endpoint_service_id":"` + testService + `"}`, "unsupported"},
		{"permission service", grant, memberKey(testService, "vpc-endpoint/"+testRole), `"attributes":{"id":"a-vpce-svc-1111111112345",` + permission + `}`, "unsupported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identitySnapshot(t, "us-east-1", identityRows(tc.kind, tc.observed))
			path := identityState(t, "", tc.kind+" "+tc.instance)
			r, err := CompareSnapshot(s, []string{path}, []string{"1:aws:123456789012:us-east-1"}, []string{"1:" + tc.kind + ".new=" + tc.observed}, "")
			if tc.want == "error" {
				if err == nil {
					t.Fatalf("accepted conflicting evidence: %+v", r)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for n, f := range r.Findings {
				if f.Block != "" || n == 0 && f.Withheld == "" {
					t.Fatalf("matching authorized a proposal: %+v", f)
				}
				if tc.want != "absent" && f.Status == "absent" || tc.want == "unsupported" && f.Status == "unmanaged" {
					t.Fatalf("inferred absence from missing evidence: %+v", f)
				}
			}
			managed := len(r.Findings) == 1 && r.Findings[0].Status == "managed" && len(r.Findings[0].Owners) == 1 && r.Unsupported == 0
			if managed != (tc.want == "managed") {
				t.Fatalf("want %s, got %+v", tc.want, r)
			}
			if last := r.Findings[len(r.Findings)-1]; tc.want == "absent" && last.Status != "absent" {
				t.Fatalf("lost a proven absence: %+v", r)
			}
			if tc.want == "unsupported" && r.Unsupported == 0 {
				t.Fatalf("hid an unsupported identity: %+v", r)
			}
		})
	}
}

func TestQueueURLNormalization(t *testing.T) {
	for _, tc := range []struct{ url, want string }{
		{"https://sqs.us-west-2.amazonaws.com/123456789012/jobs", "arn:aws:sqs:us-west-2:123456789012:jobs"},
		{"HTTPS://SQS.us-west-2.AmazonAWS.com:443/123456789012/Jobs", "arn:aws:sqs:us-west-2:123456789012:Jobs"},
		{"http://us-west-2.queue.amazonaws.com:80/123456789012/jobs", "arn:aws:sqs:us-west-2:123456789012:jobs"},
		{"https://queue.amazonaws.com/123456789012/jobs.fifo", "arn:aws:sqs:us-east-1:123456789012:jobs.fifo"},
		{"https://sqs-fips.us-east-1.amazonaws.com/123456789012/jobs", "arn:aws:sqs:us-east-1:123456789012:jobs"},
		{"https://sqs.us-east-1.api.aws/123456789012/jobs", "arn:aws:sqs:us-east-1:123456789012:jobs"},
		{"https://sqs.us-gov-west-1.amazonaws.com/123456789012/jobs", "arn:aws-us-gov:sqs:us-gov-west-1:123456789012:jobs"},
		{"https://us-gov-west-1.queue.amazonaws.com/123456789012/jobs", "arn:aws-us-gov:sqs:us-gov-west-1:123456789012:jobs"},
		{"https://sqs.cn-north-1.amazonaws.com.cn/123456789012/jobs", "arn:aws-cn:sqs:cn-north-1:123456789012:jobs"},
		{"https://cn-north-1.queue.amazonaws.com.cn/123456789012/jobs", "arn:aws-cn:sqs:cn-north-1:123456789012:jobs"},
		{"https://cn-north-1.queue.amazonaws.com/123456789012/jobs", "arn:aws-cn:sqs:cn-north-1:123456789012:jobs"},
		{"https://sqs.us-iso-east-1.c2s.ic.gov/123456789012/jobs", "arn:aws-iso:sqs:us-iso-east-1:123456789012:jobs"},

		{"https443://sqs.us-east-1.amazonaws.com/123456789012/jobs", ""},
		{"http80://us-east-1.queue.amazonaws.com/123456789012/jobs", ""},
		{"https://sqs.us-east-1.amazonaws.com:80/123456789012/jobs", ""},
		{"https://sqs.cn-north-1.amazonaws.com/123456789012/jobs", ""},
		{"https://sqs.us-east-1.amazonaws.com.cn/123456789012/jobs", ""},
		{"https://queue.amazonaws.com.cn/123456789012/jobs", ""},
		{"https://us-east-1.queue.api.aws/123456789012/jobs", ""},
		{"https://sqs.us-east-1.amazonaws.com.example.com/123456789012/jobs", ""},
		{"https://vpce-0123.sqs.us-east-1.vpce.amazonaws.com/123456789012/jobs", ""},
		{"https://sqs.nowhere.amazonaws.com/123456789012/jobs", ""},
		{"https://sqs.us-east-1.amazonaws.com:8443/123456789012/jobs", ""},
		{"https://user@sqs.us-east-1.amazonaws.com/123456789012/jobs", ""},
		{"https://sqs.us-east-1.amazonaws.com/123456789012/jobs/", ""},
		{"https://sqs.us-east-1.amazonaws.com/123456789012/jobs?x=1", ""},
		{"https://sqs.us-east-1.amazonaws.com/123456789012/job%73", ""},
		{"https://sqs.us-east-1.amazonaws.com/1234/jobs", ""},
		{"https://sqs.us-east-1.amazonaws.com/123456789012/jobs.dlq", ""},
		{"arn:aws:sqs:us-east-1:123456789012:jobs", ""},
	} {
		if got := queueARN(tc.url); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.url, got, tc.want)
		}
	}
}

func TestQueueMatchAcrossPartitions(t *testing.T) {
	for region, url := range map[string]string{
		"us-gov-west-1": "https://sqs.us-gov-west-1.amazonaws.com/123456789012/jobs",
		"cn-north-1":    "https://cn-north-1.queue.amazonaws.com.cn/123456789012/jobs",
	} {
		s := identitySnapshot(t, region, identityRows("aws_sqs_queue", scope{testAccount, region}.arn("sqs")+"jobs"))
		r, err := CompareSnapshot(s, []string{identityState(t, "", `aws_sqs_queue "attributes":{"id":"`+url+`"}`)}, []string{"1:aws:123456789012:" + region}, nil, "")
		if err != nil || len(r.Findings) != 1 || r.Findings[0].Status != "managed" {
			t.Fatalf("%s: %+v, %v", region, r, err)
		}
	}
}

func westMapping(t *testing.T) string {
	t.Helper()
	const mapping = `{"version":1,"workspaces":[{"state":1,"workspace":"mixed","lineage":"fixture","providers":[
{"provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","account":"123456789012","region":"us-east-1"},
{"provider":"provider[\"registry.terraform.io/hashicorp/aws\"].west","account":"210987654321","region":"us-west-2"}]}]}`
	path := filepath.Join(t.TempDir(), "mapping.json")
	if err := os.WriteFile(path, []byte(mapping), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestProviderIdentityAliasClaims(t *testing.T) {
	const west = "210987654321"
	manifest := westMapping(t)
	move := strings.NewReplacer("us-east-1", "us-west-2", testAccount, west).Replace
	group, policy := move(testGroup), move(testPolicy)
	for _, tc := range []struct{ kind, instance, observed, other string }{
		{"aws_sqs_queue", `"attributes":{"id":"https://us-west-2.queue.amazonaws.com/210987654321/jobs"}`, "arn:aws:sqs:us-west-2:210987654321:jobs", "arn:aws:sqs:us-west-2:210987654321:other"},
		{"aws_cloudwatch_event_rule", `"attributes":{"id":"arn:aws:events:us-west-2:210987654321:event-bus/orders/nightly"}`, "orders/nightly", "nightly"},
		{"aws_autoscaling_policy", `"attributes":{"id":"cpu","autoscaling_group_name":"blue"}`, policy, strings.Replace(policy, "/blue:", "/green:", 1)},
		{"aws_alb_target_group_attachment", `"attributes":{"id":"` + group + `-1","target_group_arn":"` + group + `","target_id":"i-12345678","port":80}`, group + ",i-12345678,80,us-west-2a", group + ",i-12345678,81"},
		{"aws_vpc_endpoint_service_allowed_principal", `"attributes":{"id":"vpce-svc-perm-0","vpc_endpoint_service_id":"` + testService + `","principal_arn":"*"}`, memberKey(testService, "transit-gateway-attachment/*"), memberKey(testService, "vpc-endpoint/"+testRole)},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			kind := canonical(tc.kind)
			s := identitySnapshot(t, "us-east-1", identityRows(kind))
			r, err := CompareSnapshot(s, []string{identityState(t, ".west", tc.kind+" "+tc.instance)}, nil, nil, manifest)
			if err != nil || r.OutOfScope != 1 || len(r.Findings) != 0 {
				t.Fatalf("alias changed the local review: %+v, %v", r, err)
			}
			if got := outsideStates(&r, west, "us-west-2", kind, tc.observed); !slices.Equal(got, []int{1}) {
				t.Fatalf("lost opposite claim: %v", got)
			}
			for _, claim := range [][3]string{{west, "us-west-2", tc.other}, {testAccount, "us-west-2", tc.observed}, {west, "us-east-1", tc.observed}} {
				if got := outsideStates(&r, claim[0], claim[1], kind, claim[2]); len(got) != 0 {
					t.Fatalf("claimed %v: %v", claim, got)
				}
			}
		})
	}
}

func TestAmbiguousProviderObservations(t *testing.T) {
	const target = "aws_lb_target_group_attachment"
	const grant = "aws_vpc_endpoint_service_allowed_principal"
	registration := testGroup + ",10.0.0.1,80"
	for _, tc := range []struct {
		name, kind, instance string
		observed             []string
	}{
		{"zones", target, `"attributes":{"id":"` + registration + `","target_group_arn":"` + testGroup + `","target_id":"10.0.0.1","port":80}`,
			[]string{registration + ",us-east-1a", registration + ",us-east-1b"}},
		{"resolved and unresolved zone", target, `"attributes":{"id":"` + registration + `","target_group_arn":"` + testGroup + `","target_id":"10.0.0.1","port":80}`,
			[]string{registration, registration + ",us-east-1b"}},
		{"permission types", grant, `"attributes":{"id":"vpce-svc-perm-0","vpc_endpoint_service_id":"` + testService + `","principal_arn":"*"}`,
			[]string{memberKey(testService, "vpc-endpoint/*"), memberKey(testService, "transit-gateway-attachment/*")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identitySnapshot(t, "us-east-1", identityRows(tc.kind, tc.observed...))
			r, err := CompareSnapshot(s, []string{identityState(t, "", tc.kind+" "+tc.instance)}, []string{"1:aws:123456789012:us-east-1"}, nil, "")
			if err != nil || r.Unsupported == 0 {
				t.Fatalf("hid ambiguity: %+v, %v", r, err)
			}
			for _, f := range r.Findings {
				if f.Item != 0 && len(f.Owners) != 0 || f.Status == "absent" {
					t.Fatalf("guessed an owner or absence: %+v", f)
				}
			}

			// The opposite side of a migration resolves the same way.
			move := strings.NewReplacer("us-east-1", "us-west-2", testAccount, "210987654321").Replace
			r, err = CompareSnapshot(identitySnapshot(t, "us-east-1", identityRows(tc.kind)), []string{identityState(t, ".west", tc.kind+" "+move(tc.instance))}, nil, nil, westMapping(t))
			if err != nil {
				t.Fatal(err)
			}
			rows := make([]string, 0, len(tc.observed))
			for _, id := range tc.observed {
				rows = append(rows, move(id))
			}
			west := identityRows(tc.kind, rows...)
			slices.SortFunc(west.Resources, func(a, b inventory.Resource) int { return strings.Compare(a.ID, b.ID) })
			for _, id := range rows {
				if states, ambiguous := r.OutsideClaims(&west)("210987654321", "us-west-2", id); len(states) != 0 || !ambiguous {
					t.Fatalf("claimed one of several observations: %v, %t", states, ambiguous)
				}
				alone := identityRows(tc.kind, id)
				if states, ambiguous := r.OutsideClaims(&alone)("210987654321", "us-west-2", id); !slices.Equal(states, []int{1}) || ambiguous {
					t.Fatalf("lost the only observation: %v, %t", states, ambiguous)
				}
			}
		})
	}
}

// Newer readers record that an optional field has no value. Older snapshots
// omit it. Only the observed ID decides a match, so neither form can turn an
// unknown port or zone into evidence.
func TestOptionalFieldsDoNotDecideMatches(t *testing.T) {
	const lambda = "arn:aws:lambda:us-east-1:123456789012:function:web"
	const target = "aws_lb_target_group_attachment"
	attributes := func(member, rest string) string {
		return target + ` "attributes":{"id":"` + testGroup + `-1","target_group_arn":"` + testGroup + `","target_id":"` + member + `"` + rest + `}`
	}
	grant := `aws_vpc_endpoint_service_allowed_principal "attributes":{"id":"vpce-svc-perm-0","vpc_endpoint_service_id":"` + testService + `","principal_arn":"*"}`
	for _, tc := range []struct {
		name, observed, instance string
		fields                   []string
		managed                  bool
	}{
		{"lambda without a port", testGroup + "," + lambda, attributes(lambda, ""), []string{"port", "availability_zone"}, true},
		{"instance without a zone", testGroup + ",i-12345678,80", attributes("i-12345678", `,"port":80`), []string{"availability_zone"}, true},
		{"zone only in state", testGroup + ",i-12345678,80", attributes("i-12345678", `,"port":80,"availability_zone":"us-east-1a"`), []string{"availability_zone"}, false},
		{"port only in state", testGroup + ",i-12345678", attributes("i-12345678", `,"port":80`), []string{"port", "availability_zone"}, false},
		{"no port on either side", testGroup + ",i-12345678", attributes("i-12345678", ""), []string{"port", "availability_zone"}, false},
		{"principal without an account", memberKey(testService, "vpc-endpoint/*"), grant, []string{"principal_account"}, true},
	} {
		for _, recorded := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/recorded=%t", tc.name, recorded), func(t *testing.T) {
				kind, _, _ := strings.Cut(tc.instance, " ")
				c := identityRows(kind, tc.observed)
				c.Resources[0].Ownership = "unknown"
				c.Resources[0].Config = map[string]string{}
				if recorded {
					for _, field := range tc.fields {
						c.Resources[0].Config[field] = "(not set)"
					}
				}
				r, err := CompareSnapshot(identitySnapshot(t, "us-east-1", c), []string{identityState(t, "", tc.instance)}, []string{"1:aws:123456789012:us-east-1"}, nil, "")
				if err != nil || (r.Findings[0].Status == "managed") != tc.managed || (r.Unsupported == 0) != tc.managed {
					t.Fatalf("%+v, %v", r, err)
				}
				for _, f := range r.Findings {
					if f.Status == "absent" || f.Status == "unmanaged" {
						t.Fatalf("inferred absence: %+v", f)
					}
				}
			})
		}
	}
}

func TestRegistrationDuplicateOwners(t *testing.T) {
	const kind = "aws_lb_target_group_attachment"
	registration := testGroup + ",10.0.0.1,80"
	attributes := `"attributes":{"id":"` + registration + `%s","target_group_arn":"` + testGroup + `","target_id":"10.0.0.1","port":80%s}`
	path := identityState(t, "", "aws_alb_target_group_attachment "+fmt.Sprintf(attributes, "", ""), kind+" "+fmt.Sprintf(attributes, ",us-east-1a", `,"availability_zone":"us-east-1a"`))
	r, err := CompareSnapshot(identitySnapshot(t, "us-east-1", identityRows(kind, registration+",us-east-1a")), []string{path}, []string{"1:aws:123456789012:us-east-1"}, nil, "")
	if err != nil || len(r.Findings) != 1 || r.Findings[0].Status != "duplicate_owners" || len(r.Findings[0].Owners) != 2 {
		t.Fatalf("omitted zone hid a duplicate: %+v, %v", r, err)
	}
}

// Other resource types can manage the same remote object.
func TestEquivalentOwnerTypes(t *testing.T) {
	const multiRegion = "mrk-00000000000000000000000000000000"
	for _, tc := range []struct{ kind, owner, id string }{
		{"aws_db_subnet_group", "aws_docdb_subnet_group", "data"},
		{"aws_db_subnet_group", "aws_neptune_subnet_group", "data"},
		{"aws_rds_cluster_parameter_group", "aws_docdb_cluster_parameter_group", "tuned"},
		{"aws_rds_cluster_parameter_group", "aws_neptune_cluster_parameter_group", "tuned"},
		{"aws_db_parameter_group", "aws_neptune_parameter_group", "tuned"},
		{"aws_kms_key", "aws_kms_replica_key", multiRegion},
		{"aws_kms_key", "aws_kms_external_key", multiRegion},
		{"aws_kms_key", "aws_kms_replica_external_key", multiRegion},
	} {
		c := inventory.Collection{Type: tc.kind, Status: inventory.Complete, Resources: []inventory.Resource{{ID: tc.id, Name: tc.id, Ownership: "account", Evidence: []string{"caller-account"},
			Config: map[string]string{"key_manager": "CUSTOMER", "origin": "AWS_KMS", "key_state": "Enabled", "multi_region_key_type": "PRIMARY"}}}}
		path := identityState(t, "", tc.owner+` "attributes":{"id":"`+tc.id+`"}`)
		r, err := CompareSnapshot(identitySnapshot(t, "us-east-1", c), []string{path}, []string{"1:aws:123456789012:us-east-1"}, []string{"1:" + tc.kind + ".new=" + tc.id}, "")
		if err != nil || len(r.Findings) != 1 || r.Findings[0].Status != "managed" || r.Findings[0].Withheld != "state_matching_only" || r.Findings[0].Block != "" {
			t.Fatalf("%s: %+v, %v", tc.owner, r, err)
		}
	}
}

// An object that cannot be resolved must not hide the review of other types.
func TestUnresolvedIdentityKeepsReview(t *testing.T) {
	const vpc = "vpc-0123456789abcdef0"
	owner := `aws_vpc "attributes":{"id":"` + vpc + `","arn":"arn:aws:ec2:us-east-1:123456789012:vpc/` + vpc + `"}`
	for _, odd := range []string{
		`aws_kms_key "attributes":{"id":"` + testKeyARN + `","arn":"` + testKeyARN + `"}`,
		`aws_sqs_queue "attributes":{"id":"https://sqs.us-west-2.amazonaws.com/123456789012/jobs"}`,
		`aws_cloudwatch_event_rule "attributes":{"id":"orders/nightly","event_bus_name":"arn:aws:events:us-east-1:210987654321:event-bus/orders"}`,
		`aws_autoscaling_policy "attributes":{"id":"cpu","name":"memory","autoscaling_group_name":"blue"}`,
		`aws_lb_target_group_attachment "attributes":{"id":"imported","target_group_arn":"` + testGroup + `","target_id":"i-12345678","port":80}`,
		`aws_vpc_endpoint_service_allowed_principal "attributes":{"id":"a-vpce-svc-111111111","vpc_endpoint_service_id":"` + testService + `","principal_arn":"*"}`,
	} {
		r, err := CompareSnapshot(identitySnapshot(t, "us-east-1", identityRows("aws_vpc", vpc)), []string{identityState(t, "", owner, odd)}, []string{"1:aws:123456789012:us-east-1"}, nil, "")
		if err != nil || r.Findings[0].Type != "aws_vpc" || r.Findings[0].Status != "managed" {
			t.Errorf("%s: %+v, %v", odd, r, err)
		}
	}
}
