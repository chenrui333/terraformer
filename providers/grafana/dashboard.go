// SPDX-License-Identifier: Apache-2.0

package grafana

import (
	"encoding/json"
	"fmt"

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
			return fmt.Errorf("incomplete Grafana dashboard %s after refresh", r.InstanceInfo.Id)
		}
	}
	terraformutils.EscapeResourceLiterals(g.Resources)
	return nil
}
