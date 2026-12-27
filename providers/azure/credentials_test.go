// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestLinkedServicesWithLoginsAreNotImported(t *testing.T) {
	connectionStringServices := []string{
		"azurerm_data_factory_linked_service_snowflake",
		"azurerm_data_factory_linked_service_sql_server",
		"azurerm_data_factory_linked_service_synapse",
	}
	vault := []map[string]any{{"linked_service_name": "vault", "secret_name": "password"}}
	for _, kind := range connectionStringServices {
		credentialtest.Run(t, "azurerm", func() terraformutils.ServiceGenerator { return &DataFactoryGenerator{} }, []credentialtest.Case{
			{Name: kind + " with a password", Type: kind, Skipped: true, Item: map[string]any{
				"connection_string": "Data Source=db;User ID=app;Password=" + credentialtest.Canary,
			}},
			{Name: kind + " with a password next to Key Vault", Type: kind, Skipped: true, Item: map[string]any{
				"connection_string": "Data Source=db;UID=app;PWD=" + credentialtest.Canary, "key_vault_password": vault,
			}},
			// Data Factory returns the string without its password.
			{Name: kind + " with a removed password", Type: kind, Skipped: true, Item: map[string]any{
				"connection_string": "Integrated Security=False;Data Source=db;User ID=app",
			}},
			{Name: kind + " with a removed URL password", Type: kind, Skipped: true, Item: map[string]any{
				"connection_string": "jdbc:snowflake://org.snowflakecomputing.com/?user=app&db=main",
			}},
			{Name: kind + " with Key Vault", Type: kind, Item: map[string]any{
				"connection_string": "jdbc:snowflake://org.snowflakecomputing.com/?user=app&db=main", "key_vault_password": vault,
			}},
			{Name: kind + " without a login", Type: kind, Item: map[string]any{
				"connection_string": "Integrated Security=True;Persist Security Info=False;Data Source=db;Initial Catalog=main",
			}},
		})
	}
	for _, kind := range connectionStringServices {
		credentialtest.Run(t, "azurerm", func() terraformutils.ServiceGenerator { return &DataFactoryGenerator{} }, []credentialtest.Case{
			{Name: kind + " with a hidden string", Type: kind, Skipped: true, Item: map[string]any{"name": "db", "key_vault_password": vault}},
		})
	}
	credentialtest.Run(t, "azurerm", func() terraformutils.ServiceGenerator { return &DataFactoryGenerator{} }, []credentialtest.Case{
		{Name: "hidden string read as Key Vault", Type: "azurerm_data_factory_linked_service_sql_server", Skipped: true, Item: map[string]any{
			"key_vault_connection_string": []map[string]any{{}},
		}},
		{Name: "string in Key Vault with a login", Type: "azurerm_data_factory_linked_service_sql_server", Skipped: true, Item: map[string]any{
			"key_vault_connection_string": vault, "user_name": "domain\\app",
		}},
		{Name: "string in Key Vault", Type: "azurerm_data_factory_linked_service_sql_server", Item: map[string]any{"key_vault_connection_string": vault}},
		{Name: "account key", Type: "azurerm_data_factory_linked_service_azure_blob_storage", Skipped: true, Item: map[string]any{
			"connection_string_insecure": "DefaultEndpointsProtocol=https;AccountName=app;AccountKey=" + credentialtest.Canary,
		}},
		// Data Factory returns the string without its account key.
		{Name: "removed account key", Type: "azurerm_data_factory_linked_service_azure_blob_storage", Skipped: true, Item: map[string]any{
			"connection_string_insecure": "DefaultEndpointsProtocol=https;AccountName=app;",
		}},
		{Name: "managed identity", Type: "azurerm_data_factory_linked_service_azure_blob_storage", Item: map[string]any{
			"service_endpoint": "https://app.blob.core.windows.net", "use_managed_identity": true,
		}},
		{Name: "Windows login", Type: "azurerm_data_factory_linked_service_sql_server", Skipped: true, Item: map[string]any{
			"connection_string": "Integrated Security=True;Data Source=db", "user_name": "domain\\app",
		}},
	})
}
