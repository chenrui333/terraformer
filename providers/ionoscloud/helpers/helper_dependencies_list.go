package helpers

import (
	"context"
	"errors"
	"strconv"

	containerRegistry "github.com/ionos-cloud/sdk-go-container-registry"
	ionoscloud "github.com/ionos-cloud/sdk-go/v6"
)

func GetAllDatacenters(unread func(), client ionoscloud.APIClient) ([]ionoscloud.Datacenter, error) {
	return AllItems(unread, client.DataCentersApi.DatacentersGet(context.TODO()).Depth(1), (*ionoscloud.Datacenters).GetItems, (*ionoscloud.Datacenters).GetLinks)
}

// GetAllRegistries follows page tokens. This list has no offset.
func GetAllRegistries(unread func(), client *containerRegistry.APIClient) ([]containerRegistry.RegistryResponse, error) {
	var registries []containerRegistry.RegistryResponse
	request := client.RegistriesApi.RegistriesGet(context.TODO())
	seen := map[string]bool{}
	for {
		page, _, err := request.Execute()
		if err != nil {
			return nil, err
		}
		if page.Items != nil {
			registries = append(registries, *page.Items...)
		} else {
			unread()
		}
		token := page.Pagination.GetToken()
		if token == nil || *token == "" {
			return registries, nil
		}
		if seen[*token] {
			return nil, errors.New("ionoscloud: repeated pagination token")
		}
		seen[*token] = true
		request = request.PaginationToken(*token)
	}
}

// RegistryTokens adapts the only list request with textual positions.
type RegistryTokens struct {
	containerRegistry.ApiRegistriesTokensGetRequest
}

func (r RegistryTokens) Limit(limit int32) RegistryTokens {
	return RegistryTokens{r.ApiRegistriesTokensGetRequest.Limit(strconv.Itoa(int(limit)))}
}

func (r RegistryTokens) Offset(offset int32) RegistryTokens {
	return RegistryTokens{r.ApiRegistriesTokensGetRequest.Offset(strconv.Itoa(int(offset)))}
}
