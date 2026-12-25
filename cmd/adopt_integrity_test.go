// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const singleVPC = `{"version":1,"provider":"aws","account":"123456789012","region":"us-east-1","collections":[{"type":"aws_vpc","status":"complete","resources":[{"id":"vpc-12345678","ownership":"account"}]}]}`

func TestAdoptRejectsConflictingStateEvidence(t *testing.T) {
	const first = `{"index_key":0,"provider":"provider[\"registry.opentofu.org/hashicorp/aws\"].env[\"east\"]","attributes":{"id":"vpc-12345678"}}`
	const second = `{"index_key":1,"provider":"provider[\"registry.opentofu.org/hashicorp/aws\"].env[\"west\"]","attributes":{"id":"vpc-87654321"}}`
	const resource = `{"mode":"managed","type":"aws_vpc","name":"app","instances":[`
	const prefix = `{"version":4,"resources":[` + resource + first + `,`
	const end = `]}]}`
	inv := adoptFile(t, singleVPC)
	for name, state := range map[string]string{
		"mixed provider modes":     prefix + strings.Replace(second, `[\"west\"]`, "", 1) + end,
		"mixed provider key types": prefix + strings.Replace(second, `[\"west\"]`, "[1]", 1) + end,
		"split resource aliases":   `{"version":4,"resources":[` + resource + first + `]},` + resource + strings.Replace(second, ".env", ".other", 1) + end,
		"conflicting identity ARN": prefix + strings.Replace(second, `"attributes"`, `"identity":{"arn":"arn:aws:ec2:us-west-2:123456789012:vpc/vpc-87654321"},"attributes"`, 1) + end,
		"conflicting identity VPC": prefix + strings.Replace(second, `"attributes"`, `"identity":{"vpc_id":"vpc-12345678"},"attributes"`, 1) + end,
	} {
		t.Run(name, func(t *testing.T) {
			out, err := runAdopt(t, "--inventory", inv, "--state", adoptFile(t, state), "--bind", networkScope, "--target", "1:aws_vpc.new=vpc-12345678")
			if err == nil || out != "" {
				t.Fatalf("accepted inconsistent state: %q, %v", out, err)
			}
		})
	}
}

func TestAdoptRejectsRepeatedInputs(t *testing.T) {
	inv := adoptFile(t, singleVPC)
	state := adoptFile(t, `{"version":4,"resources":[]}`)
	alias := filepath.Join(filepath.Dir(state), "backup.tfstate")
	if err := os.Link(state, alias); err != nil {
		t.Fatal(err)
	}
	for _, extra := range [][]string{
		{"--state", alias, "--bind", "2:aws:123456789012:us-east-1"},
		{"--inventory", adoptFixtures + "inventory.json"},
	} {
		args := []string{"--inventory", inv, "--state", state, "--bind", networkScope, "--target", "1:aws_vpc.new=vpc-12345678"}
		if out, err := runAdopt(t, append(args, extra...)...); err == nil || out != "" {
			t.Fatalf("accepted repeated input: %q, %v", out, err)
		}
	}
}

func TestAdoptUnsupportedVersion(t *testing.T) {
	path := adoptFile(t, `{"version":99,"SECRET":true}`)
	out, err := runAdopt(t, "--inventory", path)
	if out != "" || err == nil || !strings.Contains(err.Error(), "unsupported inventory version") {
		t.Fatalf("lost inventory version diagnostic: %q, %v", out, err)
	}
}

func TestAdoptBlockedOwnerDetailedExit(t *testing.T) {
	const instance = `{"attributes":{"id":"vpc-12345678"}}`
	for name, instances := range map[string]string{
		"tainted":     `{"status":"tainted","attributes":{"id":"vpc-12345678"}}`,
		"replacement": instance + `,{"deposed":"abc12345","attributes":{"id":"vpc-12345678"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			state := adoptFile(t, `{"version":4,"resources":[{"mode":"managed","type":"aws_vpc","name":"app","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[`+instances+`]}]}`)
			out, err := runAdopt(t, "--inventory", adoptFile(t, singleVPC), "--state", state, "--bind", networkScope, "--detailed-exitcode")
			if code, diagnostic := ExitStatus(err); code != 6 || diagnostic != nil || !strings.Contains(out, "readiness=blocked") {
				t.Fatalf("blocked owner returned %d: %q, %v", code, out, diagnostic)
			}
		})
	}
}
