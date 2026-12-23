//go:build tfm_select && tfm_aws && tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/version"
)

func TestAWSCoreCatalog(t *testing.T) {
	want := strings.Fields(`alb auto_scaling cloudfront customer_gateway ebs ec2 ec2_instance ecr eip eks
		elasticache eni iam igw kms nacl nat networkfirewall ram rds route53 route_table s3 sg sns sqs subnet transit_gateway
		vpc vpc_endpoint vpc_endpoint_service vpc_network vpc_peering vpn_connection vpn_gateway`)
	provider := newAWSProvider()
	if got := providerServices(provider); !slices.Equal(got, want) {
		t.Fatalf("AWS core services = %v, want %v", got, want)
	}
	for _, service := range want {
		if err := provider.InitService(service, false); err != nil {
			t.Errorf("%s: %v", service, err)
		}
	}
	if err := provider.InitService("quicksight", false); err == nil || provider.GetService() != nil {
		t.Fatal("unavailable service kept a previous import active")
	}
}

func TestAWSCoreRejectsPartialScopesBeforeInit(t *testing.T) {
	t.Setenv("AWS_SDK_LOAD_CONFIG", "must-not-initialize")
	for _, args := range [][]string{
		{"import", "aws", "--resources=iam,quicksight"},
		{"plan", "aws", "--resources=iam,quicksight", "--excludes=quicksight"},
		{"import", "aws", "--resources=iam", "--excludes=quicksight"},
		{"plan", "aws", "--resources=*"},
		{"import", "aws", "--resources=*,vpc"},
	} {
		out := t.TempDir()
		root := NewCmdRoot()
		root.SetArgs(append(args, "--regions=us-west-2", "--path-output="+out))
		if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "-aws-core") {
			t.Errorf("%v: expected core build guidance before global discovery, got %v", args, err)
		}
		if files, err := os.ReadDir(out); err != nil || len(files) != 0 {
			t.Errorf("%v: unexpected output %v, %v", args, files, err)
		}
	}
	if err := Import(newAWSProvider(), ImportOptions{Resources: []string{"*"}}, nil); err == nil || !strings.Contains(err.Error(), "-aws-core") {
		t.Fatalf("Go import expanded a partial catalog: %v", err)
	}
}

func TestAWSCoreRejectsUnavailableReplayBeforeInit(t *testing.T) {
	t.Setenv("AWS_SDK_LOAD_CONFIG", "must-not-initialize")
	out := t.TempDir()
	plan := ImportPlan{
		Provider: "aws", Version: version.Version, VerifiedScope: strings.Repeat("a", 64), Args: []string{"us-west-2", "default"},
		Options:          ImportOptions{Resources: []string{"vpc", "quicksight"}, Profile: "default", PathPattern: DefaultPathPattern, PathOutput: out, Output: "hcl", State: "local"},
		ImportedResource: map[string][]terraformutils.Resource{"vpc": {}, "quicksight": {}},
	}
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	root := NewCmdRoot()
	root.SetArgs([]string{"import", "plan", path})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "quicksight") || !strings.Contains(err.Error(), "-aws-core") {
		t.Fatalf("expected incompatible plan refusal before AWS initialization, got %v", err)
	}
	if files, err := os.ReadDir(out); err != nil || len(files) != 0 {
		t.Fatalf("unsupported replay wrote output %v, %v", files, err)
	}
}
