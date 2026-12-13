// SPDX-License-Identifier: Apache-2.0

package kafka

import (
	"fmt"
	"strings"
	"testing"
)

func TestKafkaPlanCredentials(t *testing.T) {
	t.Setenv("KAFKA_BOOTSTRAP_SERVERS", "broker:9092")
	t.Setenv("KAFKA_SASL_PASSWORD", "discovery-only")
	t.Setenv("KAFKA_CLIENT_KEY", "discovery-only")
	t.Setenv("AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE", "/run/discovery-only")
	t.Setenv("AWS_CONTAINER_CREDENTIALS_FULL_URI", "https://example.org/discovery-only")
	encoded := EncodeConfig(ConfigFromEnv())
	if strings.Contains(encoded, "discovery-only") {
		t.Fatal("encoded configuration retained credentials")
	}
	var p Provider
	if err := p.Init([]string{encoded}); err != nil {
		t.Fatal(err)
	}
	refresh := p.GetConfig()
	assertStringConfigAttr(t, refresh, "sasl_aws_container_authorization_token_file", "/run/discovery-only")
	assertStringConfigAttr(t, refresh, "sasl_aws_container_credentials_full_uri", "https://example.org/discovery-only")
	if strings.Contains(fmt.Sprint(p.GetProviderData()), "discovery-only") {
		t.Fatal("provider configuration retained credentials")
	}
	if err := p.InitPlan([]string{encoded}); err != nil {
		t.Fatal(err)
	}
	if got := p.config; got.SASLPassword != "" || got.ClientKey != "" || got.SASLAWSContainerCredentialsFullURI != "" || got.SASLAWSContainerAuthorizationTokenFile != "" {
		t.Fatal("replay attached environment credentials to saved configuration")
	}
	if !strings.Contains(fmt.Sprint(p.GetProviderData()), "broker:9092") {
		t.Fatal("replay lost the saved broker")
	}
}
