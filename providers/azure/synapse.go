// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/synapse/armsynapse"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type SynapseGenerator struct {
	AzureService
}

var synapseKinds = []string{"synapse_workspace", "synapse_sql_pool", "synapse_spark_pool", "synapse_firewall_rule", synapsePrivateEndpoint}

func (az *SynapseGenerator) listWorkspaces() ([]*armsynapse.Workspace, error) {
	subscriptionID, resourceGroup, credential, clientOptions := az.getClientArgs()
	client, err := armsynapse.NewWorkspacesClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	var resources []*armsynapse.Workspace
	if resourceGroup != "" {
		pager := client.NewListByResourceGroupPager(resourceGroup, nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			resources = append(resources, page.Value...)
		}
	} else {
		pager := client.NewListPager(nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			resources = append(resources, page.Value...)
		}
	}
	return unmanaged(&az.AzureService, resources, func(r *armsynapse.Workspace) *string { return r.ID }, synapseKinds...)
}

func (az *SynapseGenerator) appendWorkspace(workspace *armsynapse.Workspace) {
	az.AppendSimpleResource(*workspace.ID, *workspace.Name, "azurerm_synapse_workspace")
}

func (az *SynapseGenerator) appendSQLPools(workspace *armsynapse.Workspace, workspaceRg *ResourceID) error {
	subscriptionID, _, credential, clientOptions := az.getClientArgs()
	client, err := armsynapse.NewSQLPoolsClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return err
	}
	ctx := context.Background()
	pager := client.NewListByWorkspacePager(workspaceRg.ResourceGroup, *workspace.Name, nil)
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, item := range page.Value {
			az.AppendSimpleResource(*item.ID, *item.Name, "azurerm_synapse_sql_pool")
		}
	}
	return nil
}

func (az *SynapseGenerator) appendSparkPools(workspace *armsynapse.Workspace, workspaceRg *ResourceID) error {
	subscriptionID, _, credential, clientOptions := az.getClientArgs()
	client, err := armsynapse.NewBigDataPoolsClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return err
	}
	ctx := context.Background()
	pager := client.NewListByWorkspacePager(workspaceRg.ResourceGroup, *workspace.Name, nil)
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, item := range page.Value {
			az.AppendSimpleResource(*item.ID, *item.Name, "azurerm_synapse_spark_pool")
		}
	}
	return nil
}

func (az *SynapseGenerator) appendFirewallRule(workspace *armsynapse.Workspace, workspaceRg *ResourceID) error {
	subscriptionID, _, credential, clientOptions := az.getClientArgs()
	client, err := armsynapse.NewIPFirewallRulesClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return err
	}
	ctx := context.Background()
	pager := client.NewListByWorkspacePager(workspaceRg.ResourceGroup, *workspace.Name, nil)
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, item := range page.Value {
			az.AppendSimpleResource(*item.ID, *item.Name, "azurerm_synapse_firewall_rule")
		}
	}
	return nil
}

const synapsePrivateEndpoint = "synapse_managed_private_endpoint"

// synapseEndpoint returns the workspace's own API and the scope of its tokens.
func synapseEndpoint(workspace *armsynapse.Workspace) (endpoint, scope string, err error) {
	if dev := workspace.Properties.ConnectivityEndpoints["dev"]; dev != nil {
		u, err := url.Parse(*dev)
		if err == nil && u.Scheme == "https" && u.User == nil && u.Port() == "" {
			name, domain, _ := strings.Cut(u.Host, ".")
			if strings.EqualFold(name, *workspace.Name) && strings.HasPrefix(domain, "dev.azuresynapse.") {
				return "https://" + u.Host, "https://" + domain + "/.default", nil
			}
		}
	}
	return "", "", fmt.Errorf("synapse workspace %q has no usable development endpoint", *workspace.Name)
}

type managedPrivateEndpointPage struct {
	Value []struct {
		Name       string `json:"name"`
		Properties struct {
			IsReserved bool `json:"isReserved"`
		} `json:"properties"`
	} `json:"value"`
	NextLink string `json:"nextLink"`
}

func readManagedPrivateEndpoints(client *azcore.Client, link string) (*managedPrivateEndpointPage, error) {
	req, err := runtime.NewRequest(context.Background(), http.MethodGet, link)
	if err != nil {
		return nil, err
	}
	resp, err := client.Pipeline().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if !runtime.HasStatusCode(resp, http.StatusOK) {
		return nil, runtime.NewResponseError(resp)
	}
	var page managedPrivateEndpointPage
	if err := runtime.UnmarshalAsJSON(resp, &page); err != nil {
		return nil, err
	}
	if page.Value == nil {
		return nil, errors.New("the response has no list")
	}
	return &page, nil
}

// appendManagedPrivateEndpoint asks the workspace, because Resource Manager
// does not list these endpoints.
func (az *SynapseGenerator) appendManagedPrivateEndpoint(workspace *armsynapse.Workspace) error {
	if workspace.Properties == nil || workspace.Properties.ManagedVirtualNetwork == nil || *workspace.Properties.ManagedVirtualNetwork == "" ||
		!az.wantsChildren(*workspace.ID, synapseKinds, synapsePrivateEndpoint) {
		return nil
	}
	endpoint, scope, err := synapseEndpoint(workspace)
	if err != nil {
		return err
	}
	_, _, credential, clientOptions := az.getClientArgs()
	client, err := azcore.NewClient("github.com/chenrui333/terraformer/providers/azure", "v1.0.0", runtime.PipelineOptions{
		PerRetry: []policy.Policy{runtime.NewBearerTokenPolicy(credential, []string{scope}, nil)},
	}, &clientOptions.ClientOptions)
	if err != nil {
		return err
	}
	collection := "/managedVirtualNetworks/" + *workspace.Properties.ManagedVirtualNetwork + "/managedPrivateEndpoints"
	seen := make(map[string]bool)
	for next := endpoint + collection + "?api-version=2020-12-01"; next != ""; {
		if !strings.HasPrefix(next, endpoint+"/") || seen[next] {
			return errors.New("invalid or repeated continuation of managed private endpoints")
		}
		seen[next] = true
		page, err := readManagedPrivateEndpoints(client, next)
		if err != nil {
			return fmt.Errorf("listing managed private endpoints of %q: %w", *workspace.Name, err)
		}
		for _, item := range page.Value {
			if !armSegment(item.Name) {
				return errors.New("managed private endpoint without a name")
			}
			id := *workspace.ID + collection + "/" + item.Name
			if item.Properties.IsReserved {
				if err := az.SkipResource(importreport.ReasonProviderManaged, "azurerm_"+synapsePrivateEndpoint, id, "Azure creates it with the workspace"); err != nil {
					return err
				}
				continue
			}
			az.AppendSimpleResource(id, item.Name, "azurerm_"+synapsePrivateEndpoint)
		}
		next = page.NextLink
	}
	return nil
}

func (az *SynapseGenerator) listPrivateLinkHubs() ([]*armsynapse.PrivateLinkHub, error) {
	subscriptionID, resourceGroup, credential, clientOptions := az.getClientArgs()
	client, err := armsynapse.NewPrivateLinkHubsClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	var resources []*armsynapse.PrivateLinkHub
	if resourceGroup != "" {
		pager := client.NewListByResourceGroupPager(resourceGroup, nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			resources = append(resources, page.Value...)
		}
	} else {
		pager := client.NewListPager(nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			resources = append(resources, page.Value...)
		}
	}
	return unmanaged(&az.AzureService, resources, func(r *armsynapse.PrivateLinkHub) *string { return r.ID }, "synapse_private_link_hub")
}

func (az *SynapseGenerator) appendPrivateLinkHub(hub *armsynapse.PrivateLinkHub) {
	az.AppendSimpleResource(*hub.ID, *hub.Name, "azurerm_synapse_private_link_hub")
}

func (az *SynapseGenerator) InitResources() error {
	workspaces, err := az.listWorkspaces()
	if err != nil {
		return err
	}
	for _, workspace := range workspaces {
		az.appendWorkspace(workspace)
		workspaceRg, err := ParseAzureResourceID(*workspace.ID)
		if err != nil {
			return err
		}
		err = az.appendSQLPools(workspace, workspaceRg)
		if err != nil {
			return err
		}
		err = az.appendSparkPools(workspace, workspaceRg)
		if err != nil {
			return err
		}
		err = az.appendFirewallRule(workspace, workspaceRg)
		if err != nil {
			return err
		}
		err = az.appendManagedPrivateEndpoint(workspace)
		if err != nil {
			return err
		}
	}

	hubs, err := az.listPrivateLinkHubs()
	if err != nil {
		return err
	}
	for _, hub := range hubs {
		az.appendPrivateLinkHub(hub)
	}
	return nil
}

// PostConvertHook leaves out the size of a Spark pool that scales.
func (az *SynapseGenerator) PostConvertHook() error {
	for _, r := range az.Resources {
		if r.InstanceInfo.Type == "azurerm_synapse_spark_pool" && r.Item["auto_scale"] != nil {
			delete(r.Item, "node_count")
		}
	}
	return nil
}
