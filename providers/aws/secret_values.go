// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"fmt"
	"strings"

	idptypes "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

// credentialArguments must never be written. Imports skip the resource or clear
// the argument; an edited plan or one from another source build can hold it.
var credentialArguments = map[string]func(*terraformutils.Resource) bool{
	"aws_api_gateway_api_key":              terraformutils.HoldsAny("value"),
	"aws_codepipeline_webhook":             codepipelineTokenRedacted,
	"aws_dms_endpoint":                     terraformutils.HoldsAny("kafka_settings.ssl_client_key_password"),
	"aws_dx_private_virtual_interface":     terraformutils.HoldsAny("bgp_auth_key"),
	"aws_dx_public_virtual_interface":      terraformutils.HoldsAny("bgp_auth_key"),
	"aws_dx_transit_virtual_interface":     terraformutils.HoldsAny("bgp_auth_key"),
	"aws_kinesis_firehose_delivery_stream": terraformutils.HoldsAny("splunk_configuration.hec_token"),
	"aws_vpn_connection":                   terraformutils.HoldsAny("tunnel1_preshared_key", "tunnel2_preshared_key"),
}

// ValidateImportPlan repeats the discovery checks on what the provider read
// later, before any of it is written. Never include a value in the error.
func (*AWSProvider) ValidateImportPlan(services map[string][]terraformutils.Resource) error {
	for _, resources := range services {
		for i := range resources {
			r := &resources[i]
			if r.InstanceInfo == nil || r.InstanceState == nil {
				continue // The common inventory validator reports these.
			}
			reason := ""
			switch r.InstanceInfo.Type {
			case "aws_ssm_parameter":
				if !ssmPlaintextType(r.InstanceState.Attributes["type"]) {
					reason = ssmDecryptedReason
				}
			case "aws_cognito_identity_provider":
				if r.InstanceState.Attributes["provider_type"] != string(idptypes.IdentityProviderTypeTypeSaml) {
					reason = cognitoSAMLOnlyReason
				}
			case "aws_cloudfront_distribution":
				if cloudFrontStateHasHeaders(r.InstanceState.Attributes) {
					reason = cloudFrontHeaderReason
				}
			}
			if unsafe := credentialArguments[r.InstanceInfo.Type]; unsafe != nil && unsafe(r) {
				reason = "it holds a credential, or its redacted text"
			}
			if reason != "" {
				return fmt.Errorf("cannot publish %s %q: %s; run the import again to leave it out", r.InstanceInfo.Type, r.InstanceState.ID, reason)
			}
		}
	}
	return nil
}

func cloudFrontStateHasHeaders(attributes map[string]string) bool {
	for path, value := range attributes {
		if value != "" && strings.HasPrefix(path, "origin.") && strings.Contains(path, ".custom_header.") && strings.HasSuffix(path, ".value") {
			return true
		}
	}
	return false
}
