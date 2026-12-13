// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"slices"
	"strings"
)

// ConnectServices replaces references in resource items using the original flat
// state as the target inventory, including when a service refers to itself.
func ConnectServices(importResources map[string][]Resource, isServicePath bool, resourceConnections map[string]map[string][]string) map[string][]Resource {
	type target struct{ service, key string }
	indexes := make(map[target]map[string]string)
	for source, connections := range resourceConnections {
		rows := importResources[source]
		if len(rows) == 0 {
			continue
		}
		// Services can compete for the same source field. Give them a stable
		// order, but preserve provider-declared pair and target slice order.
		services := make([]string, 0, len(connections))
		for service, pairs := range connections {
			if len(pairs)%2 == 0 && len(importResources[service]) > 0 {
				services = append(services, service)
			}
		}
		slices.Sort(services)
		for _, service := range services {
			pairs := connections[service]
			state := service
			if !isServicePath {
				state = "local"
			}
			for i := 0; i < len(pairs); i += 2 {
				key := pairs[i+1]
				if key == "self_link" {
					key = "id" // Both aliases resolve per parent via GetIDKey.
				}
				t := target{service, key}
				links, ok := indexes[t]
				if !ok {
					links = connectionLinks(importResources[service], state, key)
					indexes[t] = links
				}
				if len(links) == 0 {
					continue
				}
				path := strings.Split(pairs[i], ".")
				for j := range rows {
					walkAndOverride(path, links, rows[j].Item)
				}
			}
		}
	}
	return importResources
}

func connectionLinks(parents []Resource, state, key string) map[string]string {
	var links map[string]string
	// Compose replacements backwards: the earliest duplicate wins, and if
	// its output is itself a later target, that replacement still applies.
	for i := len(parents) - 1; i >= 0; i-- {
		parent := &parents[i]
		if parent.InstanceState == nil || parent.InstanceInfo == nil {
			continue
		}
		attr := key
		if attr == "id" {
			attr = parent.GetIDKey()
		}
		// Attributes is a flat string map; dots are literal parts of its keys.
		value, ok := parent.InstanceState.Attributes[attr]
		if !ok {
			continue
		}
		link := "${data.terraform_remote_state." + state + ".outputs." + parent.InstanceInfo.Type + "_" + parent.ResourceName + "_" + attr + "}"
		if links == nil {
			links = make(map[string]string, len(parents))
		}
		if next, ok := links[link]; ok {
			link = next
		}
		links[value] = link
	}
	return links
}
