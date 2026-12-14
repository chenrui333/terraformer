//nolint:revive // lint triage: legacy provider/API/security baseline is tracked in #175.
package myrasec

import (
	"context"
	"fmt"
	"strconv"

	mgo "github.com/Myra-Security-GmbH/myrasec-go/v2"
	"github.com/chenrui333/terraformer/terraformutils"
)

// RedirectGenerator
type RedirectGenerator struct {
	MyrasecService
}

// createRedirectResources
func (g *RedirectGenerator) createRedirectResources(ctx context.Context, api *mgo.API, domainId int, vhost mgo.VHost) error {
	page := 1
	pageSize := 250
	params := map[string]string{
		"pageSize": strconv.Itoa(pageSize),
		"page":     strconv.Itoa(page),
	}

	for {
		params["page"] = strconv.Itoa(page)

		redirects, err := api.ListRedirectsContext(ctx, domainId, vhost.Label, params)
		if err != nil {
			return err
		}

		for _, redirect := range redirects {
			r := terraformutils.NewResource(
				strconv.Itoa(redirect.ID),
				fmt.Sprintf("%s_%d", redirect.SubDomainName, redirect.ID),
				"myrasec_redirect",
				"myrasec",
				map[string]string{
					"subdomain_name": redirect.SubDomainName,
				},
				[]string{},
				map[string]interface{}{},
			)
			g.appendResource(r)
		}
		if len(redirects) < pageSize {
			break
		}
		page++
	}
	return nil
}

// InitResources
func (g *RedirectGenerator) InitResources() error {
	return g.InitResourcesContext(context.Background())
}

func (g *RedirectGenerator) InitResourcesContext(ctx context.Context) error {
	api, err := g.initializeAPI()
	if err != nil {
		return err
	}

	return createResourcesPerSubDomain(ctx, api, g.createRedirectResources, true)
}
