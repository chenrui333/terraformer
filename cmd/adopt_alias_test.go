// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"fmt"
	"testing"
)

func TestAdoptLoadBalancerAliases(t *testing.T) {
	const arn = "arn:aws:elasticloadbalancing:us-east-1:123456789012:"
	const lb = "app/web/1234567890abcdef"
	const child = "/1234567890abcdef"
	const cert = "arn:aws:acm:us-east-1:123456789012:certificate/11111111-2222-3333-4444-555555555555"
	const state = `{"version":4,"resources":[{"mode":"managed","type":%q,"name":"web","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":%q}}]}]}`
	const snapshot = `{"version":1,"provider":"aws","account":"123456789012","region":"us-east-1","collections":[{"type":%q,"status":"complete","resources":[{"id":%q,"ownership":"account"}]}]}`
	for suffix, id := range map[string]string{
		"":                      arn + "loadbalancer/" + lb,
		"_target_group":         arn + "targetgroup/web" + child,
		"_listener":             arn + "listener/" + lb + child,
		"_listener_rule":        arn + "listener-rule/" + lb + child + child,
		"_listener_certificate": arn + "listener/" + lb + child + "_" + cert,
	} {
		kind, alias := "aws_lb"+suffix, "aws_alb"+suffix
		t.Run(kind, func(t *testing.T) {
			r := readAdoption(t, "--inventory", adoptFile(t, fmt.Sprintf(snapshot, kind, id)),
				"--state", adoptFile(t, fmt.Sprintf(state, alias, id)), "--bind", networkScope,
				"--state", adoptFile(t, fmt.Sprintf(state, kind, id)), "--bind", "2:aws:123456789012:us-east-1",
				"--target", "1:"+kind+".new="+id)
			if len(r.Findings) != 1 || r.Unsupported != 0 {
				t.Fatalf("lost alias: %+v", r)
			}
			if f := r.Findings[0]; f.Status != "duplicate_owners" || len(f.Owners) != 2 || f.Owners[0].Address != alias+".web" || f.Withheld != "state_matching_only" || f.Block != "" {
				t.Fatalf("unsafe matching: %+v", f)
			}
		})
	}
}
