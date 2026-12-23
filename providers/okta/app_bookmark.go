// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"encoding/json"
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/okta/okta-sdk-golang/v9/okta"
)

type AppBookmarkGenerator struct {
	OktaService
}

func (g *AppBookmarkGenerator) createResources(appList []okta.ListApplications200ResponseInner) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, app := range appList {
		if app.BookmarkApplication != nil {
			if id, label := app.BookmarkApplication.Id, app.BookmarkApplication.Label; id != nil && label != "" {
				// Read consults this provider-only default, but never sets it.
				resources = append(resources, terraformutils.NewResource(
					*id,
					normalizeResourceName(*id+"_"+label),
					"okta_app_bookmark",
					"okta",
					map[string]string{"skip_authentication_policy": "false"},
					nil,
					nil,
				))
			}
		}
	}
	return resources
}

// Flatmap discovery seeds an all-null SDK timeout object. Both CLIs
// otherwise plan to delete that block after every import.
func (g *AppBookmarkGenerator) PostConvertHook() error {
	for _, r := range g.Resources {
		state := r.InstanceState
		if len(state.TypedAttributes) == 0 {
			continue
		}
		var attrs map[string]json.RawMessage
		if err := json.Unmarshal(state.TypedAttributes, &attrs); err != nil {
			return err
		}
		raw := attrs["timeouts"]
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		var timeouts map[string]*string
		if err := json.Unmarshal(raw, &timeouts); err != nil {
			return err
		}
		if timeouts["create"] != nil || timeouts["read"] != nil || timeouts["update"] != nil || timeouts["delete"] != nil {
			continue
		}
		attrs["timeouts"] = json.RawMessage("null")
		data, err := json.Marshal(attrs)
		if err != nil {
			return err
		}
		state.SetTypedAttributes(data)
		delete(r.Item, "timeouts")
	}
	return nil
}

func (g *AppBookmarkGenerator) InitResources() error {
	ctx, client, err := g.Client()
	if err != nil {
		return err
	}

	appList, resp, err := client.ApplicationAPI.ListApplications(ctx).Execute()
	if err != nil {
		return fmt.Errorf("error listing applications: %w", err)
	}

	allApplications := appList

	for resp.HasNextPage() {
		var nextAppList []okta.ListApplications200ResponseInner
		resp, err = resp.Next(&nextAppList)
		if err != nil {
			return fmt.Errorf("error fetching next page: %w", err)
		}
		allApplications = append(allApplications, nextAppList...)
	}

	g.Resources = g.createResources(allApplications)
	return nil
}
