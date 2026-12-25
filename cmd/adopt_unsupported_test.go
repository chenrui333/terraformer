// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"fmt"
	"strings"
	"testing"
)

func TestAdoptExtendedIdentityGaps(t *testing.T) {
	const state = `{"version":4,"resources":[{"mode":"managed","type":%q,"name":"legacy","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":%q}}]}]}`
	const snapshot = `{"version":1,"provider":"aws","account":"123456789012","region":"us-east-1","collections":[{"type":"aws_vpc","status":"complete","resources":[{"id":"vpc-12345678","ownership":"account"}]},{"type":%q,"status":"complete","resources":[{"id":%q,"ownership":"account"}]}]}`
	const ecs = "arn:aws:ecs:us-east-1:123456789012:service/"
	const elb = "arn:aws:elasticloadbalancing:us-east-1:123456789012:"
	for _, tc := range []struct {
		typ, observed, recorded, want string
	}{
		{"aws_s3_bucket", "MyCompany_Logs", "MyCompany_Logs", "managed"},
		{"aws_s3_bucket", "invalid/bucket", "invalid/bucket", "unsupported"},
		{"aws_ecs_service", ecs + "app", ecs + "prod/app", "unsupported"},
		{"aws_ecs_service", ecs + "prod/app", ecs + "app", "unsupported"},
		{"aws_lb", elb + "loadbalancer/gwy/edge/1234567890abcdef", elb + "loadbalancer/gwy/edge/1234567890abcdef", "managed"},
		{"aws_lb_listener", elb + "listener/gwy/edge/1234567890abcdef/1234567890abcdef", elb + "listener/gwy/edge/1234567890abcdef/1234567890abcdef", "managed"},
		{"aws_lb", elb + "loadbalancer/other/edge/1234567890abcdef", elb + "loadbalancer/other/edge/1234567890abcdef", "unsupported"},
		{"aws_lb_listener", elb + "listener/gwy/edge/1234567890abcdef", elb + "listener/gwy/edge/1234567890abcdef", "unsupported"},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			inv := adoptFile(t, fmt.Sprintf(snapshot, tc.typ, tc.observed))
			raw := fmt.Sprintf(state, tc.typ, tc.recorded)
			args := []string{"--inventory", inv, "--bind", networkScope, "--state", adoptFile(t, raw)}
			r := readAdoption(t, args...)
			var vpc, reviewed bool
			for _, f := range r.Findings {
				if f.Type == "aws_vpc" {
					vpc = f.Status == "unmanaged"
					continue
				}
				if f.Type != tc.typ || f.Status != tc.want || f.Block != "" || f.Readiness != tc.want {
					t.Fatalf("expected %s without a proposal: %+v", tc.want, f)
				}
				if tc.want == "managed" && (len(f.Owners) != 1 || f.Owners[0].State != 1) {
					t.Fatalf("lost bound owner: %+v", f)
				}
				reviewed = true
			}
			if !vpc || !reviewed || (r.Unsupported > 0) != (tc.want == "unsupported") {
				t.Fatalf("lost partial review: %+v", r)
			}
			if strings.HasPrefix(tc.recorded, "arn:") {
				args[len(args)-1] = adoptFile(t, strings.Replace(raw, "us-east-1", "us-west-2", 1))
				if out, err := runAdopt(t, args...); err == nil || out != "" {
					t.Fatal("unsupported ID bypassed scope checks")
				}
			}
		})
	}
}
