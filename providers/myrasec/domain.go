package myrasec

import (
	"context"
	"fmt"
	"runtime"
	"strconv"

	mgo "github.com/Myra-Security-GmbH/myrasec-go/v2"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/zclconf/go-cty/cty"
	"golang.org/x/sync/errgroup"
)

// DomainGenerator
type DomainGenerator struct {
	MyrasecService
}

// createDomainResource
func (g *DomainGenerator) createDomainResource(_ context.Context, _ *mgo.API, domain mgo.Domain) error {
	d := terraformutils.NewResource(
		strconv.Itoa(domain.ID),
		fmt.Sprintf("%s_%d", domain.Name, domain.ID),
		"myrasec_domain",
		"myrasec",
		map[string]string{},
		[]string{},
		map[string]interface{}{},
	)

	d.IgnoreKeys = append(d.IgnoreKeys, "^metadata")
	g.appendResource(d)

	return nil
}

func (g *DomainGenerator) ConfigureImportProvider(wrapper *providerwrapper.ProviderWrapper) error {
	schema := wrapper.GetSchema()
	if err := schema.Diagnostics.Err(); err != nil {
		return err
	}
	if block := schema.ResourceTypes["myrasec_domain"].Block; block != nil {
		g.seedDeprecatedPaused(block.Attributes["paused"])
	}
	return nil
}

// MyraSec 1.87.0 defaults paused to false but no longer reads or writes it.
// Seed only the state default: older schemas still manage the actual pause flag.
func (g *DomainGenerator) seedDeprecatedPaused(attr *configschema.Attribute) {
	if attr == nil || !attr.Deprecated || !attr.Optional || !attr.Type.Equals(cty.Bool) {
		return
	}
	for i := range g.Resources {
		r := &g.Resources[i]
		r.InstanceState.Attributes["paused"] = "false"
		r.IgnoreKeys = append(r.IgnoreKeys, "^paused$")
	}
}

// InitResources
func (g *DomainGenerator) InitResources() error {
	return g.InitResourcesContext(context.Background())
}

func (g *DomainGenerator) InitResourcesContext(ctx context.Context) error {
	api, err := g.initializeAPI()
	if err != nil {
		return err
	}
	return createResourcesPerDomain(ctx, api, g.createDomainResource)
}

func createResourcesPerDomain(ctx context.Context, api *mgo.API, create func(context.Context, *mgo.API, mgo.Domain) error) error {
	page := 1
	pageSize := 250
	params := map[string]string{
		"pageSize": strconv.Itoa(pageSize),
		"page":     strconv.Itoa(page),
	}

	for {
		params["page"] = strconv.Itoa(page)

		domains, err := api.ListDomainsContext(ctx, params)
		if err != nil {
			return err
		}

		for _, domain := range domains {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := create(ctx, api, domain); err != nil {
				return err
			}
		}
		if len(domains) < pageSize {
			break
		}
		page++
	}
	return nil
}

func maxConcurrentMyrasecRequests() int {
	limit := runtime.NumCPU() / 2
	if limit < 1 {
		return 1
	}
	return limit
}

type vhostLoader func(context.Context, *mgo.API, int, mgo.VHost) error

func createResourcesPerSubDomain(ctx context.Context, api *mgo.API, create vhostLoader, onDomainLevel bool) error {
	page := 1
	pageSize := 250
	params := map[string]string{
		"pageSize": strconv.Itoa(pageSize),
		"page":     strconv.Itoa(page),
	}

	limit := maxConcurrentMyrasecRequests()
	for {
		params["page"] = strconv.Itoa(page)

		domains, err := api.ListDomainsContext(ctx, params)
		if err != nil {
			return err
		}

		group, pageCtx := errgroup.WithContext(ctx)
		group.SetLimit(limit)
		for _, domain := range domains {
			if pageCtx.Err() != nil {
				break
			}
			if onDomainLevel {
				group.Go(func() error {
					all := mgo.VHost{Label: fmt.Sprintf("ALL-%d.", domain.ID)}
					if err := create(pageCtx, api, domain.ID, all); err != nil {
						return fmt.Errorf("create domain-level resources for domain %d: %w", domain.ID, err)
					}
					return nil
				})
			}
			group.Go(func() error {
				if err := createResourcesPerVHost(pageCtx, api, domain, create); err != nil {
					return fmt.Errorf("create subdomain resources for domain %d: %w", domain.ID, err)
				}
				return nil
			})
		}
		if err := group.Wait(); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(domains) < pageSize {
			break
		}
		page++
	}
	return nil
}

func createResourcesPerVHost(ctx context.Context, api *mgo.API, domain mgo.Domain, create vhostLoader) error {
	page := 1
	pageSize := 250
	params := map[string]string{
		"pageSize": strconv.Itoa(pageSize),
		"page":     strconv.Itoa(page),
	}

	limit := maxConcurrentMyrasecRequests()
	for {
		params["page"] = strconv.Itoa(page)

		vhosts, err := api.ListAllSubdomainsForDomainContext(ctx, domain.ID, params)
		if err != nil {
			return err
		}

		group, pageCtx := errgroup.WithContext(ctx)
		group.SetLimit(limit)
		for _, vhost := range vhosts {
			if pageCtx.Err() != nil {
				break
			}
			group.Go(func() error {
				if err := create(pageCtx, api, domain.ID, vhost); err != nil {
					return fmt.Errorf("create subdomain resources for domain %d subdomain %q: %w", domain.ID, vhost.Label, err)
				}
				return nil
			})
		}
		if err := group.Wait(); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(vhosts) < pageSize {
			break
		}
		page++
	}
	return nil
}
