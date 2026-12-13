// SPDX-License-Identifier: Apache-2.0

package honeycombio

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/zclconf/go-cty/cty"
)

const honeycombDefaultURL = "https://api.honeycomb.io"
const honeycombTerraformerProviderVersion = "0.0.2"

type HoneycombProvider struct {
	terraformutils.Provider
	apiKey   string
	apiURL   string
	datasets []string
}

func (p HoneycombProvider) GetProviderData(_ ...string) map[string]interface{} {
	return map[string]interface{}{
		"provider": map[string]interface{}{
			p.GetName(): map[string]interface{}{
				"api_url": p.apiURL,
			},
		},
	}
}

func (p *HoneycombProvider) GetName() string {
	return "honeycombio"
}

// This mapping will stop working if queries/query annotations are generated as
// sub-resources of boards or triggers
func (p HoneycombProvider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{
		"board": {
			"query":            {"panel.query_panel.query_id", "id"},
			"query_annotation": {"panel.query_panel.query_annotation_id", "id"},
			"slo":              {"panel.slo_panel.slo_id", "id"},
		},
		"column": {
			"dataset": {"dataset", "name"},
		},
		"derived_column": {
			"dataset": {"dataset", "name"},
		},
		"query": {
			"dataset": {"dataset", "name"},
		},
		"query_annotation": {
			"query":   {"query_id", "id"},
			"dataset": {"dataset", "name"},
		},
		"slo": {
			"dataset": {"dataset", "name"},
		},
		"burn_alert": {
			"slo":     {"slo_id", "id"},
			"dataset": {"dataset", "name"},
		},
		"trigger": {
			"query":   {"query_id", "id"},
			"dataset": {"dataset", "name"},
		},
	}
}

// Older flexible-board readers omit preset filters from refreshed state.
func (p *HoneycombProvider) ValidateImport(resources []string) error {
	if !slices.Contains(resources, "board") && !slices.Contains(resources, "*") {
		return nil
	}
	return p.validateBoardVersion()
}

// ValidateImportPlan must check the installed reader again on replay. A
// saved board can also be regrouped under another service in an edited plan.
func (p *HoneycombProvider) ValidateImportPlan(services map[string][]terraformutils.Resource) error {
	if _, ok := services["board"]; ok {
		return p.validateBoardVersion()
	}
	for _, rows := range services {
		for i := range rows {
			if info := rows[i].InstanceInfo; info != nil && info.Type == "honeycombio_flexible_board" {
				return p.validateBoardVersion()
			}
		}
	}
	return nil
}

func (p *HoneycombProvider) validateBoardVersion() error {
	version := strings.TrimPrefix(providerwrapper.GetProviderVersion(p.GetName()), "~> ")
	var minor, patch uint
	if _, err := fmt.Sscanf(version, "0.%d.%d", &minor, &patch); err != nil ||
		version != fmt.Sprintf("0.%d.%d", minor, patch) || minor < 44 {
		return fmt.Errorf("honeycombio: board import requires honeycombio/honeycombio >= 0.44.0, < 1.0.0 (found %q); update required_providers and run terraform init", version)
	}
	return nil
}

func (p *HoneycombProvider) Init(args []string) error {
	p.apiKey = ""
	p.apiURL = ""
	p.datasets = nil

	apiKey := os.Getenv("HONEYCOMB_API_KEY")
	if apiKey == "" {
		return errors.New("the Honeycomb API key must be set via `HONEYCOMB_API_KEY` env var")
	}
	apiURL := os.Getenv("HONEYCOMB_API_URL")
	if apiURL == "" {
		apiURL = honeycombDefaultURL
	}
	p.apiKey = apiKey
	p.apiURL = apiURL
	p.datasets = args

	return nil
}

func (p *HoneycombProvider) GetConfig() cty.Value {
	return cty.ObjectVal(map[string]cty.Value{
		"api_key": cty.StringVal(p.apiKey),
		"api_url": cty.StringVal(p.apiURL),
	})
}

func (p *HoneycombProvider) InitService(serviceName string, verbose bool) error {
	if !terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), serviceName, verbose, p.GetName()) {
		return errors.New("honeycombio: " + serviceName + " is not a supported resource type")
	}
	p.Service.SetArgs(map[string]interface{}{
		"api_key":  p.apiKey,
		"api_url":  p.apiURL,
		"datasets": p.datasets,
	})
	return nil
}

func (p *HoneycombProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	return map[string]terraformutils.ServiceGenerator{
		"board":            &BoardGenerator{},
		"derived_column":   &DerivedColumnGenerator{},
		"trigger":          &TriggerGenerator{},
		"dataset":          &DatasetGenerator{},
		"column":           &ColumnGenerator{},
		"query":            &QueryGenerator{},
		"query_annotation": &QueryAnnotationGenerator{},
		"slo":              &SLOGenerator{},
		"burn_alert":       &BurnAlertGenerator{},
	}
}
