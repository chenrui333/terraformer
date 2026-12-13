// SPDX-License-Identifier: Apache-2.0

// Package planconfig defines Kafka's public wire format without linking the
// Kafka client into builds that only need to export an existing plan.
package planconfig

// Config excludes credentials and the AWS container credential source.
type Config struct {
	BootstrapServers         []string
	KafkaVersion             string
	TLSEnabled               bool
	SkipTLSVerify            bool
	SASLMechanism            string
	SASLUsername             string
	SASLAWSRegion            string
	SASLAWSRoleARN           string
	SASLAWSExternalID        string
	SASLAWSProfile           string
	SASLAWSSharedConfigFiles []string
	SASLTokenURL             string
	SASLOAuthScopes          []string
	CACert                   string
	ClientCert               string
	Timeout                  int
}
