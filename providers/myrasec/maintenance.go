//nolint:revive // lint triage: legacy provider/API/security baseline is tracked in #175.
package myrasec

import (
	"context"
	"fmt"
	"strconv"

	mgo "github.com/Myra-Security-GmbH/myrasec-go/v2"
	"github.com/chenrui333/terraformer/terraformutils"
)

// MaintenanceGenerator
type MaintenanceGenerator struct {
	MyrasecService
}

// createMaintenanceResources
func (g *MaintenanceGenerator) createMaintenanceResources(ctx context.Context, api *mgo.API, domainId int, vhost mgo.VHost) error {
	page := 1
	pageSize := 250
	params := map[string]string{
		"page":     strconv.Itoa(page),
		"pageSize": strconv.Itoa(pageSize),
	}

	for {
		params["page"] = strconv.Itoa(page)

		maintenance, err := api.ListMaintenancesContext(ctx, domainId, vhost.Label, params)
		if err != nil {
			return err
		}

		for _, m := range maintenance {
			r := terraformutils.NewResource(
				strconv.Itoa(m.ID),
				fmt.Sprintf("%s_%d", vhost.Label, m.ID),
				"myrasec_maintenance",
				"myrasec",
				map[string]string{
					"subdomain_name": vhost.Label,
				},
				[]string{},
				map[string]interface{}{},
			)
			g.appendResource(r)
		}
		if len(maintenance) < pageSize {
			break
		}
		page++
	}
	return nil
}

// InitResources
func (g *MaintenanceGenerator) InitResources() error {
	return g.InitResourcesContext(context.Background())
}

func (g *MaintenanceGenerator) InitResourcesContext(ctx context.Context) error {
	api, err := g.initializeAPI()
	if err != nil {
		return err
	}

	return createResourcesPerSubDomain(ctx, api, g.createMaintenanceResources, false)
}
