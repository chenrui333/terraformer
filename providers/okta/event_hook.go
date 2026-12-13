// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"errors"
	"net/url"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/okta/okta-sdk-golang/v9/okta"
)

type EventHookGenerator struct {
	OktaService
}

func safeEventHookURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

func (g EventHookGenerator) createResources(eventHookList []okta.EventHook) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, eventHook := range eventHookList {
		// The provider relies on prior state for auth.value and does not
		// represent event subscription filters. Headers may carry secrets.
		channel := eventHook.Channel
		if eventHook.GetId() == "" || channel.Type != "HTTP" || channel.Config.AuthScheme != nil ||
			len(channel.Config.Headers) != 0 || !safeEventHookURL(channel.Config.Uri) || eventHook.Events.Filter.Get() != nil {
			continue
		}
		resources = append(resources, terraformutils.NewSimpleResource(
			eventHook.GetId(),
			"event_hook_"+eventHook.GetName(),
			"okta_event_hook",
			"okta",
			[]string{}))
	}
	return resources
}

// Recheck the refreshed endpoint in case credentials were added after discovery.
func (g *EventHookGenerator) PostConvertHook() error {
	for _, resource := range g.Resources {
		attrs := resource.InstanceState.Attributes
		if !safeEventHookURL(attrs["channel.uri"]) {
			return errors.New("okta: cannot safely export refreshed event hook URL")
		}
		for key, value := range attrs {
			if (key == "auth.%" || key == "headers.#") && value == "0" {
				continue
			}
			if strings.HasPrefix(key, "auth.") || strings.HasPrefix(key, "headers.") {
				return errors.New("okta: cannot export event hook authentication or headers after refresh")
			}
		}
	}
	return nil
}

func (g *EventHookGenerator) InitResources() error {
	ctx, client, e := g.Client()
	if e != nil {
		return e
	}

	output, resp, err := client.EventHookAPI.ListEventHooks(ctx).Execute()
	if err != nil {
		return err
	}

	for resp.HasNextPage() {
		var nextEventHookSet []okta.EventHook
		resp, err = resp.Next(&nextEventHookSet)
		if err != nil {
			return err
		}
		output = append(output, nextEventHookSet...)
	}

	g.Resources = g.createResources(output)
	return nil
}
