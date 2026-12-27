// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type DataFactoryGenerator struct {
	AzureService
}

// Maps item.Properties.Type -> terraform.ResourceType
// Information extracted from
//
//	SupportedResources are in:
//	@ github.com/azure/azure-sdk-for-go@v42.3.0+incompatible/services/datafactory/mgmt/2018-06-01/datafactory/models.go
//	PossibleTypeBasicDatasetValues, PossibleTypeBasicIntegrationRuntimeValues, PossibleTypeBasicLinkedServiceValues, PossibleTypeBasicTriggerValues
//	TypeBasicDataset,TypeBasicIntegrationRuntime, TypeBasicLinkedService, TypeBasicTrigger, TypeBasicDataFlow
var (
	SupportedResources = map[string]string{
		"AzureBlob":                "azurerm_data_factory_dataset_azure_blob",
		"Binary":                   "azurerm_data_factory_dataset_binary",
		"CosmosDbSqlApiCollection": "azurerm_data_factory_dataset_cosmosdb_sqlapi",
		"CustomDataset":            "azurerm_data_factory_custom_dataset",
		"DelimitedText":            "azurerm_data_factory_dataset_delimited_text",
		"HttpFile":                 "azurerm_data_factory_dataset_http",
		"Json":                     "azurerm_data_factory_dataset_json",
		"MySqlTable":               "azurerm_data_factory_dataset_mysql",
		"Parquet":                  "azurerm_data_factory_dataset_parquet",
		"PostgreSqlTable":          "azurerm_data_factory_dataset_postgresql",
		"SnowflakeTable":           "azurerm_data_factory_dataset_snowflake",
		"SqlServerTable":           "azurerm_data_factory_dataset_sql_server_table",
		"IntegrationRuntime":       "azurerm_data_factory_integration_runtime_azure",
		"Managed":                  "azurerm_data_factory_integration_runtime_azure_ssis",
		"SelfHosted":               "azurerm_data_factory_integration_runtime_self_hosted",
		"AzureBlobStorage":         "azurerm_data_factory_linked_service_azure_blob_storage",
		"AzureDatabricks":          "azurerm_data_factory_linked_service_azure_databricks",
		"AzureFileStorage":         "azurerm_data_factory_linked_service_azure_file_storage",
		"AzureFunction":            "azurerm_data_factory_linked_service_azure_function",
		"AzureSearch":              "azurerm_data_factory_linked_service_azure_search",
		"AzureSqlDatabase":         "azurerm_data_factory_linked_service_azure_sql_database",
		"AzureTableStorage":        "azurerm_data_factory_linked_service_azure_table_storage",
		"CosmosDb":                 "azurerm_data_factory_linked_service_cosmosdb",
		"CustomDataSource":         "azurerm_data_factory_linked_custom_service",
		"AzureBlobFS":              "azurerm_data_factory_linked_service_data_lake_storage_gen2",
		"AzureKeyVault":            "azurerm_data_factory_linked_service_key_vault",
		"AzureDataExplorer":        "azurerm_data_factory_linked_service_kusto",
		"MySql":                    "azurerm_data_factory_linked_service_mysql",
		"OData":                    "azurerm_data_factory_linked_service_odata",
		"PostgreSql":               "azurerm_data_factory_linked_service_postgresql",
		"Sftp":                     "azurerm_data_factory_linked_service_sftp",
		"Snowflake":                "azurerm_data_factory_linked_service_snowflake",
		"SqlServer":                "azurerm_data_factory_linked_service_sql_server",
		"AzureSqlDW":               "azurerm_data_factory_linked_service_synapse",
		"Web":                      "azurerm_data_factory_linked_service_web",
		"BlobEventsTrigger":        "azurerm_data_factory_trigger_blob_event",
		"ScheduleTrigger":          "azurerm_data_factory_trigger_schedule",
		"TumblingWindowTrigger":    "azurerm_data_factory_trigger_tumbling_window",
	}
)

// dataFactoryKinds returns every type that a factory listing can produce.
func dataFactoryKinds() []string {
	kinds := []string{"data_factory", "data_factory_pipeline", "data_factory_data_flow"}
	for _, kind := range SupportedResources {
		kinds = append(kinds, strings.TrimPrefix(kind, "azurerm_"))
	}
	return kinds
}

func getResourceTypeFrom(azureResourceName string) string {
	return SupportedResources[azureResourceName]
}

func (az *AzureService) appendResourceAs(resources []terraformutils.Resource, itemID string, itemName string, resourceType string, abbreviation string) []terraformutils.Resource {
	prefix := strings.ReplaceAll(resourceType, resourceType, abbreviation)
	suffix := strings.ReplaceAll(itemName, "-", "_")
	resourceName := prefix + "_" + suffix
	res := terraformutils.NewSimpleResource(itemID, resourceName, resourceType, az.ProviderName, []string{})
	resources = append(resources, res)
	return resources
}

func (az *DataFactoryGenerator) appendResourceFrom(resources []terraformutils.Resource, id string, name string, typeValue string) []terraformutils.Resource {
	if typeValue != "" {
		resourceType := getResourceTypeFrom(typeValue)
		if resourceType == "" {
			msg := fmt.Sprintf(`azurerm_data_factory: resource "%s" id: %s type: %s not handled yet by terraform or terraformer`, name, id, typeValue)
			log.Println(msg)
			az.CountSkipped(importreport.ReasonUnsupported, "", id)
		} else {
			resources = az.appendResourceAs(resources, id, name, resourceType, "adf")
		}
	}
	return resources
}

// factoryItem is a factory or one of its objects. The SDK for Data Factory
// decodes every property of some 400 activity and connector types, and adds
// more than 5 MiB to each binary. An importer needs only what is here.
type factoryItem struct {
	ID         string
	Name       string
	Properties struct {
		Type           string
		TypeProperties struct {
			SsisProperties json.RawMessage
		}
	}
}

// listItems reads one collection below a provider namespace.
func (az *DataFactoryGenerator) listItems(client *arm.Client, path string) ([]*factoryItem, error) {
	var items []*factoryItem
	seen := map[string]bool{}
	for next := strings.TrimRight(client.Endpoint(), "/") + path + "?api-version=2018-06-01"; next != ""; {
		if seen[next] {
			return nil, errors.New("repeated Data Factory continuation")
		}
		seen[next] = true
		var page struct {
			Value    []*factoryItem
			NextLink string
		}
		if err := readARM(client, next, &page); err != nil {
			return nil, err
		}
		for _, item := range page.Value {
			if item == nil || item.ID == "" || item.Name == "" {
				return nil, errors.New("incomplete Data Factory inventory")
			}
		}
		items = append(items, page.Value...)
		// Like the SDK: the service can return characters that need escaping.
		var err error
		if next, err = runtime.EncodeQueryParams(page.NextLink); err != nil {
			return nil, err
		}
	}
	return items, nil
}

// readARM returns the errors of the Azure SDK, which tell a refusal from an
// interrupted connection.
func readARM(client *arm.Client, endpoint string, result any) error {
	req, err := runtime.NewRequest(context.Background(), http.MethodGet, endpoint)
	if err != nil {
		return err
	}
	req.Raw().Header.Set("Accept", "application/json")
	resp, err := client.Pipeline().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return runtime.NewResponseError(resp)
	}
	return runtime.UnmarshalAsJSON(resp, result)
}

func integrationRuntimeType(item *factoryItem) string {
	switch properties := item.Properties; {
	case properties.Type == "SelfHosted":
		return "azurerm_data_factory_integration_runtime_self_hosted"
	case properties.Type == "Managed" && len(properties.TypeProperties.SsisProperties) != 0 && string(properties.TypeProperties.SsisProperties) != "null":
		return "azurerm_data_factory_integration_runtime_azure_ssis"
	default:
		return "azurerm_data_factory_integration_runtime_azure"
	}
}

func (az *DataFactoryGenerator) InitResources() error {
	subscriptionID, resourceGroup, credential, clientOptions := az.getClientArgs()
	client, err := arm.NewClient("github.com/chenrui333/terraformer/providers/azure", "v1.0.0", credential, clientOptions)
	if err != nil {
		return err
	}
	scope := func(group string) string {
		path := "/subscriptions/" + url.PathEscape(subscriptionID)
		if group != "" {
			path += "/resourceGroups/" + url.PathEscape(group)
		}
		return path + "/providers/Microsoft.DataFactory/factories"
	}
	factories, err := az.listItems(client, scope(resourceGroup))
	if err != nil {
		return err
	}
	factories, err = unmanaged(&az.AzureService, factories, func(r *factoryItem) *string { return &r.ID }, dataFactoryKinds()...)
	if err != nil {
		return err
	}
	for _, factory := range factories {
		az.Resources = az.appendResourceAs(az.Resources, factory.ID, factory.Name, "azurerm_data_factory", "adf")
	}
	for _, collection := range []struct {
		name string
		add  func(*factoryItem)
	}{
		{"integrationRuntimes", func(item *factoryItem) {
			az.Resources = az.appendResourceAs(az.Resources, item.ID, item.Name, integrationRuntimeType(item), "adfr")
		}},
		{"linkedservices", az.addByType},
		{"pipelines", func(item *factoryItem) {
			az.Resources = az.appendResourceAs(az.Resources, item.ID, item.Name, "azurerm_data_factory_pipeline", "adfp")
		}},
		{"triggers", az.addByType},
		{"datasets", az.addByType},
		{"dataflows", func(item *factoryItem) {
			az.Resources = az.appendResourceAs(az.Resources, item.ID, item.Name, "azurerm_data_factory_data_flow", "adfl")
		}},
	} {
		for _, factory := range factories {
			id, err := ParseAzureResourceID(factory.ID)
			if err != nil {
				return err
			}
			items, err := az.listItems(client, scope(id.ResourceGroup)+"/"+url.PathEscape(factory.Name)+"/"+collection.name)
			if err != nil {
				return err
			}
			for _, item := range items {
				collection.add(item)
			}
		}
	}
	return nil
}

func (az *DataFactoryGenerator) addByType(item *factoryItem) {
	az.Resources = az.appendResourceFrom(az.Resources, item.ID, item.Name, item.Properties.Type)
}

// The provider reads the connection string of these linked services.
var connectionStringServices = []string{
	"azurerm_data_factory_linked_service_snowflake",
	"azurerm_data_factory_linked_service_sql_server",
	"azurerm_data_factory_linked_service_synapse",
}

var (
	connectionSecret = regexp.MustCompile(`(?i)(?:^|[;?&])\s*[^=;?&]*(?:password|pwd|passcode|token|secret|private_?key|account_?key)\s*=`)
	connectionUser   = regexp.MustCompile(`(?i)(?:^|[;?&])\s*(?:user|user ?id|user ?name|uid)\s*=`)
)

// needsUnreadPassword selects a linked service that signs in with a password
// outside Key Vault. Data Factory returns the connection string without its
// password. An update sends the whole linked service, so it would remove the
// password that is stored there. A SecureString hides the whole string, and
// AzureRM reads it as empty. Only SQL Server can keep the string in Key Vault.
func needsUnreadPassword(r *terraformutils.Resource) bool {
	text, _ := r.Item["connection_string"].(string)
	if text == "" && !terraformutils.HoldsAny("key_vault_connection_string.secret_name")(r) {
		return true
	}
	if connectionSecret.MatchString(text) {
		return true
	}
	user, _ := r.Item["user_name"].(string)
	return r.Item["key_vault_password"] == nil && (user != "" || connectionUser.MatchString(text))
}

// PostConvertHook skips linked services that depend on a password, and formats
// the pipeline activities as a heredoc.
func (az *DataFactoryGenerator) PostConvertHook() error {
	az.OmitZero("azurerm_data_factory_pipeline", "concurrency")
	az.OmitZero("azurerm_data_factory_trigger_schedule", "schedule.monthly.week")
	az.OmitZero("azurerm_data_factory_linked_service_azure_databricks",
		"instance_pool.max_number_of_workers",
		"new_cluster_config.max_number_of_workers",
	)
	az.OmitZero("azurerm_data_factory_integration_runtime_azure_ssis",
		"copy_compute_scale.data_integration_unit",
		"copy_compute_scale.time_to_live",
		"pipeline_external_compute_scale.number_of_external_nodes",
		"pipeline_external_compute_scale.number_of_pipeline_nodes",
		"pipeline_external_compute_scale.time_to_live",
	)
	for _, kind := range connectionStringServices {
		if err := az.SkipRefreshed(importreport.ReasonCredential, kind, "Data Factory does not return its password, and an update would remove it; store the password in Key Vault", needsUnreadPassword); err != nil {
			return err
		}
	}
	// A readable connection string needs an account key or a shared access
	// signature. Every other login of Blob storage uses another argument.
	if err := az.SkipRefreshed(importreport.ReasonCredential, "azurerm_data_factory_linked_service_azure_blob_storage", "Data Factory does not return the account key of its connection string, and an update would remove it; use a managed identity or a service principal", terraformutils.HoldsAny("connection_string_insecure")); err != nil {
		return err
	}
	for i, resource := range az.Resources {
		// AzureRM also reads the first pipeline into the older arguments.
		if resource.InstanceInfo.Type == "azurerm_data_factory_trigger_schedule" && resource.Item["pipeline"] != nil {
			delete(resource.Item, "pipeline_name")
			delete(resource.Item, "pipeline_parameters")
		}
		if resource.InstanceInfo.Type == "azurerm_data_factory_pipeline" {
			if val, ok := az.Resources[i].Item["activities_json"]; ok {
				if val != nil {
					json := val.(string)
					hereDoc := asHereDoc(json)
					az.Resources[i].Item["activities_json"] = hereDoc
				}
			}
		}
	}
	return nil
}
