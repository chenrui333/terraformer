// SPDX-License-Identifier: Apache-2.0

package retired

import (
	"errors"
	"fmt"
	"strings"
)

// Datadog accepts Terraformer service names and Terraform resource types.
func Datadog(name string) error {
	service := strings.TrimPrefix(name, "datadog_")
	switch service {
	case "application_key":
		return errors.New("datadog: provider v4 removed import support for application_key; exclude it and regenerate the plan")
	case "integration_aws", "integration_aws_lambda_arn", "integration_aws_log_collection":
		return fmt.Errorf("datadog: provider v4 removed %s; regenerate the plan with integration_aws_account using Datadog AWS account configuration IDs", service)
	}
	return nil
}
