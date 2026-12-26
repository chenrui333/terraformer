// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// InstanceTemplateGenerator ...
type InstanceTemplateGenerator struct {
	IBMService
}

func (g InstanceTemplateGenerator) createInstanceTemplateResources(templateID, templateName string) terraformutils.Resource {
	resources := terraformutils.NewSimpleResource(
		templateID,
		normalizeResourceName(templateName, false),
		"ibm_is_instance_template",
		"ibm",
		[]string{})
	return resources
}

// InitResources ...
func (g *InstanceTemplateGenerator) InitResources() error {
	region := g.Args["region"].(string)
	apiKey := os.Getenv("IC_API_KEY")
	if apiKey == "" {
		return fmt.Errorf("no API key set")
	}

	isURL := GetVPCEndPoint(region)
	iamURL := GetAuthEndPoint()
	vpcoptions := &vpcv1.VpcV1Options{
		URL: isURL,
		Authenticator: &core.IamAuthenticator{
			ApiKey: apiKey,
			URL:    iamURL,
		},
	}
	vpcclient, err := vpcv1.NewVpcV1(vpcoptions)
	if err != nil {
		return err
	}
	// The SDK's collection has Next and TotalCount but its request options
	// lack Start. Use the same authenticated service and API version, reading
	// just the common fields of all template variants.
	type template struct {
		ID   *string `json:"id"`
		Name *string `json:"name"`
	}
	templates, err := cursorPages(func(start *string) (page[template], error) {
		builder := core.NewRequestBuilder(core.GET)
		if _, err := builder.ResolveRequestURL(vpcclient.Service.Options.URL, "/instance/templates", nil); err != nil {
			return page[template]{}, err
		}
		builder.AddHeader("Accept", "application/json")
		builder.AddQuery("version", *vpcclient.Version)
		builder.AddQuery("generation", fmt.Sprint(*vpcclient.Generation))
		if start != nil {
			builder.AddQuery("start", *start)
		}
		request, err := builder.Build()
		if err != nil {
			return page[template]{}, err
		}
		var list struct {
			Templates  []template      `json:"templates"`
			Next       *vpcv1.PageLink `json:"next"`
			TotalCount *int64          `json:"total_count"`
		}
		if _, err := vpcclient.Service.Request(request, &list); err != nil {
			return page[template]{}, err
		}
		return vpcPage(list.Templates, list.Next, list.TotalCount)
	}, func(item *template) *string { return item.ID })
	if err != nil {
		return fmt.Errorf("listing instance templates: %w", err)
	}
	for _, item := range templates {
		g.Resources = append(g.Resources, g.createInstanceTemplateResources(*item.ID, *item.Name))
	}
	return g.finishInventory()
}
