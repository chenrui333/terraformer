// SPDX-License-Identifier: Apache-2.0

package logzio

import (
	"strconv"

	"github.com/chenrui333/terraformer/terraformutils"

	alerts "github.com/logzio/logzio_terraform_client/alerts_v2"
)

type AlertsGenerator struct {
	LogzioService
}

func (g *AlertsGenerator) InitResources() error {
	// Cleanup matches the unprefixed Terraform type, not the CLI selector.
	// Keep existing --filter=alert=... requests scoped after the v2 cutover.
	for i := range g.Filter {
		switch g.Filter[i].ServiceName {
		case "alert", "alerts", "logzio_alert", "logzio_alert_v2":
			g.Filter[i].ServiceName = "alert_v2"
		}
	}

	client, err := alerts.New(g.Args["api_token"].(string), g.Args["base_url"].(string))
	if err != nil {
		return err
	}

	list, err := client.ListAlerts()
	if err != nil {
		return err
	}
	for i := range list {
		alert := &list[i]
		if alert.AlertId <= 0 {
			continue
		}
		id := strconv.FormatInt(alert.AlertId, 10)
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
			id,
			createSlug(alert.Title+"-"+id),
			"logzio_alert_v2",
			"logzio",
			nil,
		))
	}
	return nil
}

func (g *AlertsGenerator) PostConvertHook() error {
	terraformutils.EscapeResourceLiterals(g.Resources)
	return nil
}
