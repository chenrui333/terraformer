// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/storage/armstorage/v4"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blob"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/typedjson"
)

type StorageBlobGenerator struct {
	AzureService
}

func (g *StorageBlobGenerator) ParseFilters(raw []string) error {
	if err := g.AzureService.ParseFilters(raw); err != nil {
		return err
	}
	for i := range g.Filter {
		f := &g.Filter[i]
		if f.ServiceName == "azurerm_storage_blob" {
			f.ServiceName = "storage_blob"
		}
		if f.FieldPath != "id" || !f.IsApplicable("storage_blob") {
			continue
		}
		for j, id := range f.AcceptableValues {
			if f.ServiceName == "" && !strings.HasPrefix(id, "https://") {
				continue // Global ID filters can also contain ARM IDs.
			}
			u, err := url.Parse(id)
			if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
				return fmt.Errorf("storage_blob requires a quoted HTTPS blob URL without credentials, query or fragment")
			}
			container, name, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
			if container == "" || name == "" {
				return fmt.Errorf("storage_blob requires a container and blob name")
			}
			// InitialCleanup compares the literal ID. Serialize the decoded
			// path exactly as discovery does, even for escaped slashes.
			u.RawPath = ""
			f.AcceptableValues[j] = u.String()
		}
	}
	return nil
}

func (g *StorageBlobGenerator) InitResources() error {
	// AzureRM defaults to Shared Key on refresh. Don't let a read-only
	// inventory unexpectedly retrieve account keys through the provider.
	if enabled, _ := strconv.ParseBool(os.Getenv("ARM_STORAGE_USE_AZUREAD")); !enabled {
		return fmt.Errorf("storage_blob requires ARM_STORAGE_USE_AZUREAD=true and Storage Blob Data Reader access")
	}
	ctx := context.Background()
	subscription, group, credential, options := g.getClientArgs()
	containers := NewStorageContainerGenerator(subscription, credential, options, group)
	var client *azblob.Client
	var previous *armstorage.Account
	var endpoint *url.URL
	return containers.walkContainers(ctx, func(account *armstorage.Account, container *armstorage.ListContainerItem) error {
		if account != previous {
			if account.Properties == nil || account.Properties.PrimaryEndpoints == nil || account.Properties.PrimaryEndpoints.Blob == nil {
				return fmt.Errorf("storage account %q has no primary blob endpoint", *account.Name)
			}
			var err error
			endpoint, err = url.Parse(*account.Properties.PrimaryEndpoints.Blob)
			if err != nil || endpoint.Scheme != "https" || !strings.HasPrefix(endpoint.Host, *account.Name+".") ||
				endpoint.User != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" ||
				(endpoint.Path != "" && endpoint.Path != "/") {
				return fmt.Errorf("invalid primary blob endpoint for storage account %q", *account.Name)
			}
			client, err = azblob.NewClient(endpoint.String(), credential, &azblob.ClientOptions{ClientOptions: options.ClientOptions})
			if err != nil {
				return err
			}
			previous = account
		}
		return g.listBlobs(ctx, client, *endpoint, container)
	})
}

func (g *StorageBlobGenerator) listBlobs(ctx context.Context, client *azblob.Client, endpoint url.URL, container *armstorage.ListContainerItem) error {
	endpoint.Path = "/" + *container.Name + "/"
	prefix := endpoint.String()
	for i := range g.Filter {
		filter := &g.Filter[i]
		if filter.FieldPath != "id" || !filter.IsApplicable("storage_blob") {
			continue
		}
		// Each ID is a complete name, not a directory prefix. The first
		// applicable filter limits discovery; cleanup intersects any others.
		seen := make(map[string]bool)
		for _, id := range filter.AcceptableValues {
			path, ok := strings.CutPrefix(id, prefix)
			if !ok || seen[id] {
				continue
			}
			seen[id] = true
			name, err := url.PathUnescape(path)
			if err != nil || name == "" {
				return fmt.Errorf("storage_blob requires a valid URL-escaped blob name")
			}
			if err := g.listBlobPages(ctx, client, endpoint, container, &name); err != nil {
				return err
			}
		}
		return nil
	}
	if *container.Name == "$root" {
		return nil
	}
	return g.listBlobPages(ctx, client, endpoint, container, nil)
}

func (g *StorageBlobGenerator) listBlobPages(ctx context.Context, client *azblob.Client, endpoint url.URL, container *armstorage.ListContainerItem, exact *string) error {
	// Default listing excludes snapshots, deleted objects and prior versions.
	pager := client.NewListBlobsFlatPager(*container.Name, &azblob.ListBlobsFlatOptions{Prefix: exact})
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, item := range page.Segment.BlobItems {
			if item.Name == nil || item.Properties == nil || item.Properties.BlobType == nil {
				return fmt.Errorf("incomplete blob inventory for container %q", *container.ID)
			}
			if exact != nil && *item.Name != *exact {
				continue
			}
			// Do not clean the path: repeated slashes are part of the blob name.
			endpoint.Path = "/" + *container.Name + "/" + *item.Name
			id := endpoint.String()
			attrs := map[string]string{
				"storage_container_id": *container.ID,
				"name":                 *item.Name,
				"type":                 strings.TrimSuffix(string(*item.Properties.BlobType), "Blob"),
			}
			if *item.Properties.BlobType == blob.BlobTypePageBlob && item.Properties.ContentLength != nil {
				attrs["size"] = strconv.FormatInt(*item.Properties.ContentLength, 10)
			}
			name := fmt.Sprintf("%s_%x", *container.Name, sha256.Sum256([]byte(id)))
			g.Resources = append(g.Resources, terraformutils.NewResource(id, name, "azurerm_storage_blob", g.ProviderName, attrs, nil, nil))
			if exact != nil {
				return nil
			}
		}
	}
	return nil
}

// AzureRM may return a copy source URI with an embedded SAS. It is not the
// identity of the current blob and must not be published in a plan or state.
func (g *StorageBlobGenerator) PostConvertHook() error {
	for i := range g.Resources {
		resource := &g.Resources[i]
		delete(resource.Item, "source_uri")
		state := resource.InstanceState
		delete(state.Attributes, "source_uri")
		if len(state.TypedAttributes) == 0 {
			continue
		}
		attrs, err := typedjson.UnmarshalObject(state.TypedAttributes)
		if err != nil {
			return err
		}
		delete(attrs, "source_uri")
		raw, err := json.Marshal(attrs)
		if err != nil {
			return err
		}
		state.SetTypedAttributes(raw)
	}
	return nil
}
