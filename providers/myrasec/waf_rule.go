//nolint:revive // lint triage: legacy provider/API/security baseline is tracked in #175.
package myrasec

import (
	"context"
	"fmt"
	"strconv"

	mgo "github.com/Myra-Security-GmbH/myrasec-go/v2"
	"github.com/chenrui333/terraformer/terraformutils"
)

// WafRuleGenerator
type WafRuleGenerator struct {
	MyrasecService
}

// createWafRuleResources
func (g *WafRuleGenerator) createWafRuleResources(ctx context.Context, api *mgo.API, domainId int, vhost mgo.VHost) error {
	page := 1
	pageSize := 250
	params := map[string]string{
		"page":     strconv.Itoa(page),
		"pageSize": strconv.Itoa(pageSize),
	}

	for {
		params["page"] = strconv.Itoa(page)
		if vhost.Label != "" {
			params["subDomain"] = vhost.Label
		}

		waf, err := api.ListWAFRulesContext(ctx, domainId, params)
		if err != nil {
			return err
		}

		for _, w := range waf {
			r := terraformutils.NewResource(
				strconv.Itoa(w.ID),
				fmt.Sprintf("%s_%d", w.SubDomainName, w.ID),
				"myrasec_waf_rule",
				"myrasec",
				map[string]string{
					"subdomain_name": w.SubDomainName,
				},
				[]string{},
				map[string]interface{}{},
			)
			g.appendResource(r)
		}

		if len(waf) < pageSize {
			break
		}
		page++
	}

	return nil
}

// InitResources
func (g *WafRuleGenerator) InitResources() error {
	return g.InitResourcesContext(context.Background())
}

func (g *WafRuleGenerator) InitResourcesContext(ctx context.Context) error {
	api, err := g.initializeAPI()
	if err != nil {
		return err
	}

	return createResourcesPerSubDomain(ctx, api, g.createWafRuleResources, true)
}
