// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
)

type credentialBlock = []map[string]any

func TestStreamsWithSplunkTokensAreNotImported(t *testing.T) {
	const stream = "aws_kinesis_firehose_delivery_stream"
	credentialtest.Run(t, "aws", func() terraformutils.ServiceGenerator { return &FirehoseGenerator{} }, []credentialtest.Case{
		{Name: "token", Type: stream, Skipped: true, Item: map[string]any{
			"name": "logs", "splunk_configuration": credentialBlock{{"hec_endpoint": "https://splunk.example.com", "hec_token": credentialtest.Canary}},
		}},
		{Name: "secrets manager", Type: stream, Item: map[string]any{
			"name": "logs", "splunk_configuration": credentialBlock{{"hec_endpoint": "https://splunk.example.com", "secrets_manager_configuration": credentialBlock{{"enabled": true}}}},
		}},
		{Name: "bucket", Type: stream, Item: map[string]any{"name": "logs", "extended_s3_configuration": credentialBlock{{"bucket_arn": "arn:aws:s3:::logs"}}}},
	})
}

// AWS redacts the token, so the skip cannot depend on seeing a value.
func TestSignedPipelineWebhooksAreNotImported(t *testing.T) {
	const webhook = "aws_codepipeline_webhook"
	credentialtest.Run(t, "aws", func() terraformutils.ServiceGenerator { return &CodePipelineGenerator{} }, []credentialtest.Case{
		{Name: "redacted", Type: webhook, Skipped: true, Item: map[string]any{
			"authentication": "GITHUB_HMAC", "authentication_configuration": credentialBlock{{"secret_token": "****"}},
		}},
		{Name: "omitted", Type: webhook, Skipped: true, Item: map[string]any{"authentication": "GITHUB_HMAC"}},
		{Name: "address range", Type: webhook, Item: map[string]any{
			"authentication": "IP", "authentication_configuration": credentialBlock{{"allowed_ip_range": "192.0.2.0/24"}},
		}},
		{Name: "pipeline", Type: "aws_codepipeline", Item: map[string]any{"name": "release"}},
	})
}

func TestKafkaEndpointsWithKeyPasswordsAreNotImported(t *testing.T) {
	credentialtest.Run(t, "aws", func() terraformutils.ServiceGenerator { return &DmsGenerator{} }, []credentialtest.Case{
		{Name: "password", Type: dmsEndpointResourceType, Skipped: true, Item: map[string]any{
			"engine_name": "kafka", "kafka_settings": credentialBlock{{"broker": "b:9092", "ssl_client_key_password": credentialtest.Canary}},
		}},
		{Name: "no password", Type: dmsEndpointResourceType, Item: map[string]any{
			"engine_name": "kafka", "kafka_settings": credentialBlock{{"broker": "b:9092", "ssl_client_key_arn": "arn:aws:dms:us-east-1:123456789012:cert:key"}},
		}},
	})
}
