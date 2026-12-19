// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/DataDog/datadog-api-client-go/v2/api/datadogV2"
)

// SDK v2.69.0 dropped the typed blocking field; policies the API still lists
// there must keep owning the rule.
func TestCSMThreatsAgentRulePoliciesReadsUntypedBlocking(t *testing.T) {
	var rule datadogV2.CloudWorkloadSecurityAgentRuleData
	body := `{"id":"rule-1","type":"agent_rule","attributes":{"blocking":["policy-b","policy-a"],"monitoring":["policy-a","policy-m"],"disabled":["policy-d"]}}`
	if err := json.Unmarshal([]byte(body), &rule); err != nil {
		t.Fatal(err)
	}

	got := csmThreatsAgentRulePolicies(rule)
	want := []string{"policy-b", "policy-a", "policy-m", "policy-d"}
	if !slices.Equal(got, want) {
		t.Fatalf("policies = %v, want %v", got, want)
	}
}
