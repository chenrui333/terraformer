// SPDX-License-Identifier: Apache-2.0

package newrelic

import (
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"
)

type AlertConditionGenerator struct {
	NewRelicService
}

func (g *AlertConditionGenerator) createAlertConditionResources(client *apiClient) error {
	alertPolicies, err := client.Alerts.ListPolicies(nil)
	if err != nil {
		return err
	}

	for _, alertPolicy := range alertPolicies {
		alertConditions, err := client.Alerts.ListConditions(alertPolicy.ID)
		if err != nil {
			return err
		}

		for _, alertCondition := range alertConditions {
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				fmt.Sprintf("%d:%d", alertPolicy.ID, alertCondition.ID),
				fmt.Sprintf("%s-%d", normalizeResourceName(alertCondition.Name), alertCondition.ID),
				"newrelic_alert_condition",
				g.ProviderName,
				[]string{}))
		}
	}
	return nil
}

func (g *AlertConditionGenerator) createAlertNrqlConditionResources(client *apiClient) error {
	alertPolicies, err := client.Alerts.ListPolicies(nil)
	if err != nil {
		return err
	}

	for _, alertPolicy := range alertPolicies {
		nrqlConditions, err := client.Alerts.ListNrqlConditions(alertPolicy.ID)
		if err != nil {
			return err
		}

		for _, nrqlCondition := range nrqlConditions {
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				fmt.Sprintf("%d:%d", alertPolicy.ID, nrqlCondition.ID),
				fmt.Sprintf("%s-%d", normalizeResourceName(nrqlCondition.Name), nrqlCondition.ID),
				"newrelic_nrql_alert_condition",
				g.ProviderName,
				[]string{}))
		}
	}
	return nil
}

func (g *AlertConditionGenerator) InitResources() error {
	client, err := g.newClient()
	if err != nil {
		return err
	}

	funcs := []func(*apiClient) error{
		g.createAlertConditionResources,
		g.createAlertNrqlConditionResources,
	}

	for _, f := range funcs {
		err := f(client)
		if err != nil {
			return err
		}
	}

	return nil
}

// omitUnsetNumbers leaves out numbers that a condition does not have. The
// deprecated duration is unset when a term has a threshold duration.
func (s *NewRelicService) omitUnsetNumbers() {
	s.OmitZero("newrelic_alert_condition", "violation_close_timer")
	s.OmitZero("newrelic_nrql_alert_condition", "critical.duration", "expiration_duration", "term.duration", "warning.duration")
}

func (g *AlertConditionGenerator) PostConvertHook() error {
	g.omitUnsetNumbers()
	return nil
}
