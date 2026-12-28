// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/DataDog/datadog-api-client-go/v2/api/datadog"
	"github.com/DataDog/datadog-api-client-go/v2/api/datadogV2"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// IntegrationAWSAccountGenerator imports the unified v4 AWS integration.
type IntegrationAWSAccountGenerator struct {
	DatadogService
}

var awsAccountNumber = lazyregexp.New(`^[0-9]{12}$`)

func (g *IntegrationAWSAccountGenerator) InitResources() error {
	api := datadogV2.NewAWSIntegrationApi(g.Args["datadogClient"].(*datadog.APIClient))
	auth := g.Args["auth"].(context.Context)
	g.Resources = nil
	seen := make(map[string]bool)
	for i := range g.Filter {
		filter := &g.Filter[i]
		filter.ServiceName = strings.TrimPrefix(filter.ServiceName, "datadog_")
		if filter.FieldPath != "id" || !filter.IsApplicable("integration_aws_account") {
			continue
		}
		for _, id := range filter.AcceptableValues {
			if seen[id] {
				continue
			}
			seen[id] = true
			account, resp, err := api.GetAWSAccount(auth, id)
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
			if err != nil {
				return fmt.Errorf("get Datadog AWS account configuration: %w", err)
			}
			g.addAccount(account.GetData())
		}
	}
	if len(seen) != 0 {
		return nil
	}

	// ListAWSAccounts returns the complete collection without pagination.
	accounts, resp, err := api.ListAWSAccounts(auth)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		return fmt.Errorf("list Datadog AWS accounts: %w", err)
	}
	for _, account := range accounts.GetData() {
		if !seen[account.GetId()] {
			g.addAccount(account)
			seen[account.GetId()] = true
		}
	}
	return nil
}

func (g *IntegrationAWSAccountGenerator) addAccount(account datadogV2.AWSAccountResponseData) {
	attrs := account.GetAttributes()
	auth := attrs.GetAuthConfig()
	// Key-based auth needs a write-only secret. Never seed credentials from discovery.
	if auth.AWSAuthConfigKeys != nil || auth.AWSAuthConfigRole == nil || auth.AWSAuthConfigRole.GetRoleName() == "" ||
		!awsAccountNumber.MatchString(attrs.GetAwsAccountId()) || !attrs.GetAwsPartition().IsValid() || account.GetId() == "" {
		log.Printf("Skipping Datadog AWS configuration %s: incomplete or not role-based", account.GetId())
		reason := importreport.ReasonUnsupported
		if auth.AWSAuthConfigKeys != nil {
			reason = importreport.ReasonCredential
		}
		g.CountSkipped(reason, "datadog_integration_aws_account", account.GetId())
		return
	}
	id := account.GetId()
	g.Resources = append(g.Resources, terraformutils.NewSimpleResource(id, "integration_aws_account_"+id, "datadog_integration_aws_account", "datadog", nil))
}

// PostConvertHook uses the provider's typed single blocks. Flatmap conversion
// loses empty blocks and cannot distinguish include_only = [] from null.
func (g *IntegrationAWSAccountGenerator) PostConvertHook() error {
	kept := g.Resources[:0]
	for i := range g.Resources {
		r := &g.Resources[i]
		var item map[string]any
		if err := json.Unmarshal(r.InstanceState.TypedAttributes, &item); err != nil || !validAWSAccountState(item) {
			log.Printf("Skipping Datadog AWS configuration %s: incomplete or non-role refresh", r.InstanceState.ID)
			g.CountSkipped(importreport.ReasonUnsupported, "datadog_integration_aws_account", r.InstanceState.ID)
			continue
		}
		delete(item, "id")
		cleanAWSBlock(item)
		r.Item = item
		kept = append(kept, *r)
	}
	g.Resources = kept
	return nil
}

func validAWSAccountState(item map[string]any) bool {
	accountID, _ := item["aws_account_id"].(string)
	partition, _ := item["aws_partition"].(string)
	auth, _ := item["auth_config"].(map[string]any)
	role, _ := auth["aws_auth_config_role"].(map[string]any)
	roleName, _ := role["role_name"].(string)
	logs, _ := item["logs_config"].(map[string]any)
	metrics, _ := item["metrics_config"].(map[string]any)
	traces, _ := item["traces_config"].(map[string]any)
	tagFilters, _ := metrics["tag_filters"].([]any)
	resourceFilters, _ := metrics["resource_type_tag_filters"].([]any)
	if len(tagFilters) > 0 && len(resourceFilters) > 0 {
		// Datadog forbids configuring both tag-filter models on one account.
		return false
	}
	return awsAccountNumber.MatchString(accountID) && datadogV2.AWSAccountPartition(partition).IsValid() &&
		auth["aws_auth_config_keys"] == nil && roleName != "" && item["aws_regions"] != nil && item["resources_config"] != nil &&
		logs["lambda_forwarder"] != nil && metrics["namespace_filters"] != nil && traces["xray_services"] != nil
}

func cleanAWSBlock(block map[string]any) {
	for key, value := range block {
		switch v := value.(type) {
		case nil:
			delete(block, key)
		case map[string]any:
			cleanAWSBlock(v)
		case []any:
			// Empty repeated blocks are omitted; empty list attributes are meaningful.
			switch key {
			case "tag_filters", "resource_type_tag_filters", "metric_name_filters":
				if len(v) == 0 {
					delete(block, key)
				}
				for _, entry := range v {
					if child, ok := entry.(map[string]any); ok {
						cleanAWSBlock(child)
					}
				}
			}
		}
	}
}
