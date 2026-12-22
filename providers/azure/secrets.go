// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"encoding/json"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/typedjson"
)

// AzureRM fetches these access keys during a read, although no argument needs
// them. Terraform reads them again if a configuration refers to one.
var computedSecrets = map[string][]string{
	"azurerm_container_registry": {"admin_password"},
	"azurerm_cosmosdb_account": {
		"primary_key", "secondary_key", "primary_readonly_key", "secondary_readonly_key",
		"primary_sql_connection_string", "secondary_sql_connection_string",
		"primary_readonly_sql_connection_string", "secondary_readonly_sql_connection_string",
		"primary_mongodb_connection_string", "secondary_mongodb_connection_string",
		"primary_readonly_mongodb_connection_string", "secondary_readonly_mongodb_connection_string",
	},
	"azurerm_data_factory_integration_runtime_self_hosted": {"primary_authorization_key", "secondary_authorization_key"},
	"azurerm_eventhub_namespace": {
		"default_primary_key", "default_secondary_key",
		"default_primary_connection_string", "default_secondary_connection_string",
		"default_primary_connection_string_alias", "default_secondary_connection_string_alias",
	},
	"azurerm_eventhub_namespace_authorization_rule": {
		"primary_key", "secondary_key", "primary_connection_string", "secondary_connection_string",
		"primary_connection_string_alias", "secondary_connection_string_alias",
	},
	"azurerm_log_analytics_workspace": {"primary_shared_key", "secondary_shared_key"},
	"azurerm_purview_account":         {"atlas_kafka_endpoint_primary_connection_string", "atlas_kafka_endpoint_secondary_connection_string"},
	"azurerm_redis_cache":             {"primary_access_key", "secondary_access_key", "primary_connection_string", "secondary_connection_string"},
	"azurerm_storage_account": {
		"primary_access_key", "secondary_access_key", "primary_connection_string", "secondary_connection_string",
		"primary_blob_connection_string", "secondary_blob_connection_string",
	},
}

// PostRefreshCleanup runs once for every service, before any PostConvertHook
// adds an expression. Azure text can contain ${...}, which HCL would evaluate.
func (az *AzureService) PostRefreshCleanup() {
	az.Service.PostRefreshCleanup()
	terraformutils.EscapeResourceLiterals(az.Resources)
	for _, r := range az.Resources {
		secrets := computedSecrets[r.InstanceInfo.Type]
		if len(secrets) == 0 {
			continue
		}
		state := r.InstanceState
		for _, key := range secrets {
			delete(state.Attributes, key)
			delete(r.Item, key)
		}
		if len(state.TypedAttributes) == 0 {
			continue
		}
		attrs, err := typedjson.UnmarshalObject(state.TypedAttributes)
		if err == nil {
			for _, key := range secrets {
				if _, ok := attrs[key]; ok {
					attrs[key] = nil
				}
			}
			var raw json.RawMessage
			if raw, err = json.Marshal(attrs); err == nil {
				state.SetTypedAttributes(raw)
			}
		}
		if err != nil {
			// Conversion rebuilds typed state from the cleaned attributes.
			state.TypedAttributes = nil
		}
	}
}
