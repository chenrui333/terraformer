// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"fmt"
	"strings"

	idptypes "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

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
					reason = cognitoClientSecretReason
				}
			case "aws_cloudfront_distribution":
				if cloudFrontStateHasHeaders(r.InstanceState.Attributes) {
					reason = cloudFrontHeaderReason
				}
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
