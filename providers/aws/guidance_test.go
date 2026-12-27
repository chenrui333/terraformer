// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/appsync"
	"github.com/aws/aws-sdk-go-v2/service/s3control"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// The import command withholds every discovery error that is not guidance.
func TestFilterRefusalsReachTheUser(t *testing.T) {
	daemon := (&EcsGenerator{}).addECSFilteredDaemon(nil, "my-daemon", "us-east-1", "123456789012", nil)

	s3 := S3ControlGenerator{AWSService: discoveryAnswers(func(string, string) (int, string) {
		return 200, `<PublicAccessBlockConfiguration><BlockPublicAcls>true</BlockPublicAcls><IgnorePublicAcls>true</IgnorePublicAcls>
			<BlockPublicPolicy>true</BlockPublicPolicy><RestrictPublicBuckets>true</RestrictPublicBuckets></PublicAccessBlockConfiguration>`
	})}
	if err := s3.ParseFilters([]string{"s3_account_public_access_block=123456789012"}); err != nil {
		t.Fatal(err)
	}
	config, err := s3.generateConfig()
	if err != nil {
		t.Fatal(err)
	}
	block := s3.addAccountPublicAccessBlock((*s3controlSDKReader)(s3control.NewFromConfig(config)), "123456789012")

	api := AppSyncGenerator{AWSService: discoveryAnswers(func(string, string) (int, string) {
		return 200, `{"apiKeys":[{"id":"da2-canary","expires":1}]}`
	})}
	if err := api.ParseFilters([]string{"appsync_api_key='api1:da2-canary'"}); err != nil {
		t.Fatal(err)
	}
	if config, err = api.generateConfig(); err != nil {
		t.Fatal(err)
	}
	key := api.addAPIKeys((*appsyncSDKReader)(appsync.NewFromConfig(config)), "api1")

	for _, tc := range []struct {
		err  error
		want string
	}{
		{daemon, "daemon/<cluster>/<name>"},
		{block, "remove it from state without destroying it"},
		{key, "their resource ID is the key itself"},
	} {
		if tc.err == nil {
			t.Fatalf("no refusal with %q", tc.want)
		}
		if shown := importreport.ProviderFailure("resource discovery", tc.err).Error(); !strings.Contains(shown, tc.want) {
			t.Errorf("users see %q, want %q", shown, tc.want)
		} else if strings.Contains(shown, "da2-canary") {
			t.Error("the message contains the API key")
		}
	}
}
