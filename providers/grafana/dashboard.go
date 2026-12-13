// SPDX-License-Identifier: Apache-2.0

package grafana

import (
	"encoding/json"
	"errors"

	"github.com/chenrui333/terraformer/terraformutils"
)

type DashboardGenerator struct {
	GrafanaService
}

func (g *DashboardGenerator) InitResources() error {
	return g.search("dash-db", "grafana_dashboard")
}

func (g *DashboardGenerator) PostConvertHook() error {
	for i := range g.Resources {
		r := &g.Resources[i]
		config, ok := r.Item["config_json"].(string)
		if !ok || config == "" || config[0] != '{' || !json.Valid([]byte(config)) {
			return errors.New("incomplete Grafana dashboard after refresh")
		}
	}
	terraformutils.EscapeResourceLiterals(g.Resources)
	return nil
}
