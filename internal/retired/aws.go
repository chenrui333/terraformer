// SPDX-License-Identifier: Apache-2.0

package retired

import (
	"errors"
	"fmt"
	"strings"
)

// AWSResource checks a resource type, with or without its prefix.
func AWSResource(name string) error {
	name = strings.TrimPrefix(name, "aws_")
	family, _, _ := strings.Cut(name, "_")
	switch {
	case name == "chimesdkvoice_voice_profile_domain", name == "sagemaker_device_fleet":
		return AWSService(name)
	case name == "connect_bot_association":
		return errors.New("aws_connect_bot_association used retired Lex V1 bots; regenerate the Connect plan without that association in a new output directory")
	case name == "main_route_table_association":
		return errors.New("aws_main_route_table_association cannot recover the original main route table; back up state, stop managing the association without destroying it, then regenerate the plan in a new output directory")
	case name == "appsync_api_key":
		return errors.New("the ID of aws_appsync_api_key is the key itself; secure old files, rotate the key and regenerate the plan in a new output directory")
	case strings.HasPrefix(name, "media_store_"):
		family = "media_store"
	case family == "wafregional":
		family = "waf_regional"
	}
	return AWSService(family)
}

// AWSService checks the name of a service.
func AWSService(service string) error {
	switch service {
	case "aws_chimesdkvoice_voice_profile_domain", "chimesdkvoice_voice_profile_domain":
		return errors.New("AWS shut down Chime SDK Voice Analytics; regenerate the plan without aws_chimesdkvoice_voice_profile_domain in a new output directory")
	case "aws_sagemaker_device_fleet", "sagemaker_device_fleet":
		return errors.New("AWS shut down SageMaker Edge Manager; regenerate the plan without aws_sagemaker_device_fleet in a new output directory")
	case "appmesh", "lex", "media_store", "opsworks", "pinpoint", "qldb", "waf", "waf_regional":
		return fmt.Errorf("AWS shut down %q; regenerate the plan without that service in a new output directory or use the original Terraformer build for offline recovery", service)
	}
	return nil
}
