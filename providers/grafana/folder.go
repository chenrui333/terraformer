// SPDX-License-Identifier: Apache-2.0

package grafana

import "github.com/chenrui333/terraformer/terraformutils"

type FolderGenerator struct {
	GrafanaService
}

func (g *FolderGenerator) InitResources() error {
	return g.search("dash-folder", "grafana_folder")
}


func (g *FolderGenerator) PostConvertHook() error {
	terraformutils.EscapeResourceLiterals(g.Resources)
	return nil
}
