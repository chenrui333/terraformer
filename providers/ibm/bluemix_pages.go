// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	bluemix "github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/authentication"
	"github.com/IBM-Cloud/bluemix-go/client"
	bxhttp "github.com/IBM-Cloud/bluemix-go/http"
	"github.com/IBM-Cloud/bluemix-go/models"
	"github.com/IBM-Cloud/bluemix-go/rest"
	"github.com/IBM-Cloud/bluemix-go/session"
)

// Bluemix GetPaginated follows next URLs indefinitely. Use its authenticated
// client for single requests and keep control of the cursor and original scope.
func inventoryClient(sess *session.Session, service bluemix.ServiceName, endpoint func() (string, error)) (*client.Client, error) {
	config := sess.Config.Copy()
	if config.HTTPClient == nil {
		config.HTTPClient = bxhttp.NewHTTPClient(config)
	}
	refresher, err := authentication.NewIAMAuthRepository(config, &rest.Client{
		DefaultHeader: http.Header{"User-Agent": []string{bxhttp.UserAgent()}},
		HTTPClient:    config.HTTPClient,
	})
	if err != nil {
		return nil, err
	}
	if config.IAMAccessToken == "" {
		if err := authentication.PopulateTokens(refresher, config); err != nil {
			return nil, err
		}
	}
	if config.Endpoint == nil {
		ep, err := endpoint()
		if err != nil {
			return nil, err
		}
		config.Endpoint = &ep
	}
	return client.New(config, service, refresher), nil
}

func resourcePages[T any](c *client.Client, path string, query url.Values, key string, id func(*T) *string) ([]T, error) {
	return cursorPages(func(token *string) (page[T], error) {
		if token != nil {
			query.Set(key, *token)
		}
		var list struct {
			Resources []T     `json:"resources"`
			NextURL   *string `json:"next_url"`
			Next      *string `json:"next"`
			Total     *int64  `json:"total_count"`
		}
		if _, err := c.Get(path+"?"+query.Encode(), &list); err != nil { //nolint:bodyclose // Bluemix closes the body.
			return page[T]{}, err
		}
		if list.Resources == nil {
			return page[T]{}, fmt.Errorf("missing resources in %s", path)
		}
		p := page[T]{items: list.Resources, total: list.Total}
		next := list.NextURL
		if next == nil {
			next = list.Next
		}
		if next != nil {
			var err error
			p.next, err = linkToken(next, key)
			if err != nil {
				return p, err
			}
			if key == "_offset" {
				offset, err := strconv.ParseInt(p.next, 10, 64)
				if err != nil || offset <= 0 {
					return p, fmt.Errorf("invalid catalog offset")
				}
				p.next = strconv.FormatInt(offset, 10)
			}
		}
		return p, nil
	}, id)
}

func serviceInstances(sess *session.Session, name string) ([]models.ServiceInstanceV2, error) {
	locator := sess.Config.EndpointLocator
	catalog, err := inventoryClient(sess, bluemix.ResourceControllerService, locator.ResourceCatalogEndpoint)
	if err != nil {
		return nil, err
	}
	services, err := resourcePages(catalog, "/api/v1/", url.Values{"q": {name}, "include": {"*"}}, "_offset", func(s *models.Service) *string { return &s.ID })
	if err != nil {
		return nil, fmt.Errorf("listing catalog for %s: %w", name, err)
	}
	// Match ResourceCatalog.FindByName, including nested services and COS.
	var ids []string
	var visit func([]models.Service)
	visit = func(entries []models.Service) {
		for i := range entries {
			s := &entries[i]
			if s.Name == name && (s.Kind == "service" || s.Kind == "iaas" || s.Kind == "composite") {
				ids = append(ids, s.ID)
			}
			visit(s.Children)
		}
	}
	visit(services)
	if len(ids) == 0 {
		return nil, fmt.Errorf("service %q not found in catalog", name)
	}
	controller, err := inventoryClient(sess, bluemix.ResourceControllerServicev2, locator.ResourceControllerEndpoint)
	if err != nil {
		return nil, err
	}
	var all []models.ServiceInstanceV2
	for _, serviceID := range ids {
		if serviceID == "" {
			return nil, fmt.Errorf("missing catalog ID for %s", name)
		}
		instances, err := resourcePages(controller, "/v2/resource_instances", url.Values{"resource_id": {serviceID}}, "start", func(s *models.ServiceInstanceV2) *string {
			if s.MetadataType == nil {
				return nil
			}
			return &s.ID
		})
		if err != nil {
			return nil, fmt.Errorf("listing %s instances: %w", name, err)
		}
		all = append(all, instances...)
	}
	return all, nil
}

func listAccessGroups(sess *session.Session, accountID string) ([]models.AccessGroupV2, error) {
	c, err := inventoryClient(sess, bluemix.IAMUUMServicev2, sess.Config.EndpointLocator.IAMEndpoint)
	if err != nil {
		return nil, err
	}
	return cursorPages(func(token *string) (page[models.AccessGroupV2], error) {
		path := "/v2/groups?account_id=" + url.QueryEscape(accountID)
		var offset int64
		if token != nil {
			path += "&offset=" + *token
			offset, err = strconv.ParseInt(*token, 10, 64)
			if err != nil {
				return page[models.AccessGroupV2]{}, err
			}
		}
		var list struct {
			Groups []models.AccessGroupV2 `json:"groups"`
			Total  *int64                 `json:"total_count"`
			Next   *struct {
				Href *string `json:"href"`
			} `json:"next"`
		}
		if _, err := c.Get(path, &list); err != nil { //nolint:bodyclose // Bluemix closes the body.
			return page[models.AccessGroupV2]{}, err
		}
		p := page[models.AccessGroupV2]{items: list.Groups, total: list.Total}
		if list.Next != nil {
			p.next, err = offsetToken(list.Next.Href, offset)
		}
		return p, err
	}, func(group *models.AccessGroupV2) *string { return &group.ID })
}
