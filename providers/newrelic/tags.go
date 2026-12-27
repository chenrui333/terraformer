// SPDX-License-Identifier: Apache-2.0

package newrelic

import (
	"encoding/base64"
	"fmt"
	"slices"
	"strconv"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/newrelic/newrelic-client-go/v2/pkg/common"
	"github.com/newrelic/newrelic-client-go/v2/pkg/entities"
)

type TagsGenerator struct {
	NewRelicService
}

// Tags that New Relic sets itself. The provider leaves them out on read, and
// rejects a resource without any other tag.
var defaultTags = []string{"account", "accountId", "language", "trustedAccountId", "guid"}

// addTags imports the tags of one entity. NerdGraph and the provider address it
// by a GUID, which the older list APIs do not return.
func (g *TagsGenerator) addTags(client *apiClient, kind, id, name string) error {
	guid := base64.RawStdEncoding.EncodeToString(fmt.Appendf(nil, "%d|%s|%s", g.Args["accountID"], kind, id))
	tags, err := client.Entities.GetTagsForEntityMutable(common.EntityGUID(guid))
	if err != nil {
		return fmt.Errorf("list tags of %s %s: %w", kind, id, err)
	}
	if slices.ContainsFunc(tags, func(tag *entities.EntityTag) bool { return !slices.Contains(defaultTags, tag.Key) }) {
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
			guid,
			fmt.Sprintf("%s-%s", normalizeResourceName(name), id),
			"newrelic_entity_tags",
			g.ProviderName,
			[]string{}))
	}
	return nil
}

func (g *TagsGenerator) createSyntheticsMonitorTagResources(client *apiClient) error {
	allMonitors, err := client.Synthetics.ListMonitors()
	if err != nil {
		return err
	}
	for _, monitor := range allMonitors {
		if err := g.addTags(client, "SYNTH|MONITOR", monitor.ID, monitor.Name); err != nil {
			return err
		}
	}
	return nil
}

func (g *TagsGenerator) createAlertConditionTagResources(client *apiClient) error {
	alertPolicies, err := client.Alerts.ListPolicies(nil)
	if err != nil {
		return err
	}
	for _, alertPolicy := range alertPolicies {
		alertConditions, err := client.Alerts.ListConditions(alertPolicy.ID)
		if err != nil {
			return err
		}
		for _, condition := range alertConditions {
			if err := g.addTags(client, "AIOPS|CONDITION", strconv.Itoa(condition.ID), condition.Name); err != nil {
				return err
			}
		}
		nrqlConditions, err := client.Alerts.ListNrqlConditions(alertPolicy.ID)
		if err != nil {
			return err
		}
		for _, condition := range nrqlConditions {
			if err := g.addTags(client, "AIOPS|CONDITION", strconv.Itoa(condition.ID), condition.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *TagsGenerator) InitResources() error {
	client, err := g.newClient()
	if err != nil {
		return err
	}

	funcs := []func(*apiClient) error{
		g.createSyntheticsMonitorTagResources,
		g.createAlertConditionTagResources,
	}

	for _, f := range funcs {
		err := f(client)
		if err != nil {
			return err
		}
	}

	return nil
}
