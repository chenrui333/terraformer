// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"fmt"
	"strings"
	"testing"
)

func TestAdoptUnboundUncollectedTypes(t *testing.T) {
	const vpc = `{"mode":"managed","type":"aws_vpc","name":"main","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":"vpc-12345678","arn":"arn:aws:ec2:us-east-1:123456789012:vpc/vpc-12345678"}}]}`
	const gateway = `{"mode":"managed","type":"aws_internet_gateway","name":"edge","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":"igw-12345678","arn":"arn:aws:ec2:us-east-1:123456789012:internet-gateway/igw-12345678"}}]}`
	const member = `{"mode":"managed","type":"aws_rds_cluster_instance","name":"reader","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":"reader","arn":"arn:aws:rds:us-east-1:123456789012:db:reader"}}]}`
	const bucket = `{"mode":"managed","type":"aws_s3_bucket","name":"logs","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":"example-logs"}}]}`
	const snapshot = `{"version":1,"provider":"aws","account":"123456789012","region":"us-east-1","collections":[{"type":"aws_vpc","status":"complete","resources":[{"id":"vpc-12345678","ownership":"account"}]}]}`
	inv := adoptFile(t, snapshot)
	state := func(resources ...string) string {
		return adoptFile(t, `{"version":4,"resources":[`+strings.Join(resources, ",")+`]}`)
	}
	path := state(gateway, vpc, bucket, member)
	r := readAdoption(t, "--inventory", inv, "--state", path)
	if r.Unsupported != 3 || len(r.Findings) != 1 || r.Findings[0].Status != "managed" || r.Findings[0].Owners[0].Address != "aws_vpc.main" {
		t.Fatalf("unrelated catalog types changed VPC review: %+v", r)
	}
	for _, tc := range []struct {
		name  string
		flags []string
		code  int
	}{
		{"unbound", nil, 5},
		{"bound", []string{"--bind", networkScope}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"--inventory", inv, "--state", path, "--detailed-exitcode"}
			out, err := runAdopt(t, append(args, tc.flags...)...)
			if code, diagnostic := ExitStatus(err); code != tc.code || diagnostic != nil || !strings.Contains(out, "aws_vpc.main") {
				t.Fatalf("expected review with code %d, got %d: %v, %q", tc.code, code, diagnostic, out)
			}
		})
	}
	for name, path := range map[string]string{
		"no verified scope": state(gateway),
		"foreign region":    state(vpc, strings.Replace(gateway, "us-east-1", "us-west-2", 1)),
		"foreign account":   state(vpc, strings.Replace(gateway, "123456789012", "210987654321", 1)),
		"foreign provider":  state(vpc, strings.Replace(gateway, "hashicorp/aws", "other/aws", 1)),
		"duplicate address": state(vpc, gateway, gateway),
	} {
		t.Run(name, func(t *testing.T) {
			if out, err := runAdopt(t, "--inventory", inv, "--state", path); err == nil || out != "" {
				t.Fatalf("unsafe scope or address accepted: %q, %v", out, err)
			}
		})
	}
	selected := adoptFile(t, strings.Replace(snapshot, `"collections":[`, `"collections":[{"type":"aws_internet_gateway","status":"denied","resources":[]},`, 1))
	if out, err := runAdopt(t, "--inventory", selected, "--state", state(vpc, gateway)); err == nil || out != "" {
		t.Fatal("unbound selected type accepted")
	}
}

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
