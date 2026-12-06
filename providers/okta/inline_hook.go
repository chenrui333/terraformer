// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/okta/okta-sdk-golang/v9/okta"
)

type InlineHookGenerator struct {
	OktaService
}

func (g InlineHookGenerator) createResources(inlineHookList []okta.InlineHook) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, inlineHook := range inlineHookList {
		resources = append(resources, terraformutils.NewSimpleResource(
			inlineHook.GetId(),
			"inline_hook_"+inlineHook.GetName(),
			"okta_inline_hook",
			"okta",
			[]string{}))
	}
	return resources
}

func (g *InlineHookGenerator) InitResources() error {
	ctx, client, e := g.discoveryClient()
	if e != nil {
		return e
	}

	output, resp, err := client.InlineHookAPI.ListInlineHooks(ctx).Execute()
	if err != nil {
		return err
	}

	for resp.HasNextPage() {
		var nextInlineHookSet []okta.InlineHook
		resp, err = resp.Next(&nextInlineHookSet)
		if err != nil {
			return err
		}
		output = append(output, nextInlineHookSet...)
	}

	g.Resources = g.createResources(output)
	return nil
}
