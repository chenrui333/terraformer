// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoveryConfigBoundToImportScope(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "fixture")
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_REGION", "")
	t.Setenv("AWS_DEFAULT_REGION", "")
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_DEFAULT_PROFILE", "")

	var provider AWSProvider
	for _, region := range []string{"us-west-2", "us-east-1"} {
		t.Setenv("AWS_ACCESS_KEY_ID", "fixture-"+region)
		if err := provider.Init([]string{region, ""}); err != nil {
			t.Fatal(err)
		}
		if err := provider.InitService("sqs", false); err != nil {
			t.Fatal(err)
		}
		queue := provider.GetService().(*AwsFacade).service.(*SqsGenerator)
		cfg, err := queue.generateConfig()
		if err != nil {
			t.Fatal(err)
		}
		creds, err := cfg.Credentials.Retrieve(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Region != region || creds.AccessKeyID != "fixture-"+region {
			t.Fatalf("%s reused discovery from another region or identity", region)
		}
	}
}

func TestAWSServiceBuildBaseConfigReturnsRegionEnvError(t *testing.T) {
	const probe = "REDACT_PROBE_AWS_REGION"
	service := &AWSService{}
	service.SetArgs(map[string]interface{}{
		"profile": "",
		"region":  probe + "\x00region",
	})

	_, err := service.buildBaseConfig()
	if err == nil {
		t.Fatal("expected region env error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "failed to set env AWS_REGION") {
		t.Fatalf("buildBaseConfig error = %q, want AWS_REGION context", msg)
	}
	if strings.Contains(msg, probe) {
		t.Fatalf("buildBaseConfig error = %q, want env value redacted", msg)
	}
}
