// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kafka"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

func TestMskVpcConnectionName(t *testing.T) {
	testCases := []struct {
		name         string
		arn          string
		expectedName string
	}{
		{
			name:         "standard vpc connection arn",
			arn:          "arn:aws:kafka:us-east-1:123456789012:vpc-connection/123456789012/my-connection/abc123-def456",
			expectedName: "my-connection-abc123-def456",
		},
		{
			name:         "different region and account",
			arn:          "arn:aws:kafka:eu-west-1:987654321098:vpc-connection/987654321098/test-vpc-conn/xyz789",
			expectedName: "test-vpc-conn-xyz789",
		},
		{
			name:         "no slashes fallback",
			arn:          "no-slashes",
			expectedName: "no-slashes",
		},
		{
			name:         "empty string",
			arn:          "",
			expectedName: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := mskVpcConnectionName(tc.arn); got != tc.expectedName {
				t.Errorf("mskVpcConnectionName(%q) = %q, want %q", tc.arn, got, tc.expectedName)
			}
		})
	}
}

func TestMskClusterPolicyName(t *testing.T) {
	testCases := []struct {
		name         string
		arn          string
		expectedName string
	}{
		{
			name:         "standard cluster arn",
			arn:          "arn:aws:kafka:us-east-1:123456789012:cluster/my-cluster/abc123-def456",
			expectedName: "my-cluster-policy",
		},
		{
			name:         "different region and account",
			arn:          "arn:aws:kafka:eu-west-1:987654321098:cluster/production-kafka/xyz789",
			expectedName: "production-kafka-policy",
		},
		{
			name:         "no slashes fallback",
			arn:          "no-slashes",
			expectedName: "no-slashes",
		},
		{
			name:         "empty string",
			arn:          "",
			expectedName: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := mskClusterPolicyName(tc.arn); got != tc.expectedName {
				t.Errorf("mskClusterPolicyName(%q) = %q, want %q", tc.arn, got, tc.expectedName)
			}
		})
	}
}

func TestMskSecretName(t *testing.T) {
	testCases := []struct {
		name         string
		secretArn    string
		expectedName string
	}{
		{
			name:         "standard secret arn",
			secretArn:    "arn:aws:secretsmanager:us-east-1:123456789012:secret:my-secret-AbCdEf",
			expectedName: "my-secret-AbCdEf",
		},
		{
			name:         "secret with different suffix",
			secretArn:    "arn:aws:secretsmanager:us-east-1:123456789012:secret:kafka-credentials-XyZ123",
			expectedName: "kafka-credentials-XyZ123",
		},
		{
			name:         "secret name ending in -prod",
			secretArn:    "arn:aws:secretsmanager:us-east-1:123456789012:secret:my-secret-prod",
			expectedName: "my-secret-prod",
		},
		{
			name:         "secret name with colons",
			secretArn:    "arn:aws:secretsmanager:us-east-1:123456789012:secret:path/to:name:with:colons",
			expectedName: "path/to:name:with:colons",
		},
		{
			name:         "short arn fallback",
			secretArn:    "short:arn",
			expectedName: "short:arn",
		},
		{
			name:         "empty string",
			secretArn:    "",
			expectedName: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := mskSecretName(tc.secretArn); got != tc.expectedName {
				t.Errorf("mskSecretName(%q) = %q, want %q", tc.secretArn, got, tc.expectedName)
			}
		})
	}
}

func TestMskScramSecretErrors(t *testing.T) {
	const cluster = "arn:aws:kafka:us-east-1:123456789012:cluster/orders/abc"
	const secrets = "arn:aws:secretsmanager:us-east-1:123456789012:secret:AmazonMSK_"
	const enabled = `,"clientAuthentication":{"sasl":{"scram":{"enabled":true}}}`
	const first = `{"secretArnList":["` + secrets + `a"],"nextToken":"more"}`
	type reply struct {
		status     int
		code, body string
	}
	for _, tt := range []struct {
		name, auth string
		pages      []reply
		want       []string
		fails      bool
	}{
		{"two pages", enabled, []reply{{200, "", first}, {200, "", `{"secretArnList":["` + secrets + `b"]}`}},
			[]string{cluster, cluster + "," + secrets + "a", cluster + "," + secrets + "b"}, false},
		{"no secrets", enabled, []reply{{200, "", `{"secretArnList":[]}`}}, nil, false},
		{"SCRAM not enabled", "", []reply{{400, "BadRequestException", `{"message":"private"}`}}, nil, false},
		{"rejected with SCRAM enabled", enabled, []reply{{400, "BadRequestException", `{"message":"private"}`}}, nil, true},
		{"denied", enabled, []reply{{403, "ForbiddenException", `{"message":"private"}`}}, nil, true},
		{"denied without SCRAM", "", []reply{{403, "AccessDeniedException", `{"message":"private"}`}}, nil, true},
		{"continuation denied", enabled, []reply{{200, "", first}, {403, "ForbiddenException", `{"message":"private"}`}}, nil, true},
		{"continuation rejected", "", []reply{{200, "", first}, {400, "BadRequestException", `{"message":"private"}`}}, nil, true},
		{"cluster deleted", enabled, []reply{{200, "", first}, {404, "NotFoundException", `{"message":"private"}`}}, nil, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pages := tt.pages
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/v1/clusters" {
					_, _ = w.Write([]byte(`{"clusterInfoList":[{"clusterArn":"` + cluster + `","clusterName":"orders"` + tt.auth + `}]}`))
					return
				}
				if len(pages) == 0 || !strings.HasSuffix(r.URL.Path, "/scram-secrets") {
					t.Errorf("unexpected request %s", r.URL)
					http.NotFound(w, r)
					return
				}
				page := pages[0]
				pages = pages[1:]
				if page.code != "" {
					w.Header().Set("X-Amzn-ErrorType", page.code)
				}
				w.WriteHeader(page.status)
				_, _ = w.Write([]byte(page.body))
			}))
			t.Cleanup(server.Close)
			client := kafka.NewFromConfig(aws.Config{Region: "us-east-1", Credentials: aws.AnonymousCredentials{}, BaseEndpoint: &server.URL,
				Retryer: func() aws.Retryer { return aws.NopRetryer{} }})
			g := MskGenerator{}
			err := g.loadMskScramSecretAssociations((*kafkaSDKReader)(client))
			var got []string
			for _, r := range g.Resources {
				got = append(got, r.InstanceState.ID)
			}
			if !slices.Equal(got, tt.want) || (err != nil) != tt.fails || len(pages) != 0 {
				t.Fatalf("got %v and error %v with %d pages unread", got, err, len(pages))
			}
			if tt.fails {
				shown := importreport.ProviderFailure("resource discovery", err).Error()
				if !strings.Contains(shown, `MSK cluster "orders"`) || strings.Contains(shown, "private") {
					t.Fatalf("unclear or unsafe message: %s", shown)
				}
			}
		})
	}
}
