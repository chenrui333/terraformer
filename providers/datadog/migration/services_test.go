// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"strings"
	"testing"
)

func TestCheckService(t *testing.T) {
	for _, tc := range []struct{ service, guidance string }{
		{"application_key", "removed import support"},
		{"integration_aws", "integration_aws_account"},
		{"integration_aws_lambda_arn", "integration_aws_account"},
		{"integration_aws_log_collection", "integration_aws_account"},
		{"integration_aws_account", ""},
		{"service_account_application_key", ""},
		{"monitor", ""},
	} {
		for _, name := range []string{tc.service, "datadog_" + tc.service} {
			t.Run(name, func(t *testing.T) {
				err := CheckService(name)
				if tc.guidance == "" {
					if err != nil {
						t.Fatalf("supported service rejected: %v", err)
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), tc.guidance) {
					t.Fatalf("expected migration guidance containing %q, got %v", tc.guidance, err)
				}
			})
		}
	}
}
