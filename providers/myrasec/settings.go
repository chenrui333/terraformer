//nolint:revive // lint triage: legacy provider/API/security baseline is tracked in #175.
package myrasec

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"

	mgo "github.com/Myra-Security-GmbH/myrasec-go/v2"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// SettingGenerator
type SettingsGenerator struct {
	MyrasecService
}

// createSettingResources
func (g *SettingsGenerator) createSettingResources(ctx context.Context, api *mgo.API, domainId int, vhost mgo.VHost) error {
	params := map[string]string{}

	s, err := api.ListSettingsContext(ctx, domainId, vhost.Label, params)
	if err != nil {
		return err
	}
	onlyHTTPS := false
	if s.OnlyHTTPS != nil {
		onlyHTTPS = *s.OnlyHTTPS
	}

	r := terraformutils.NewResource(
		strconv.Itoa(vhost.ID),
		fmt.Sprintf("%s_%d", vhost.Label, vhost.ID),
		"myrasec_settings",
		"myrasec",
		map[string]string{
			"subdomain_name": vhost.Label,
			"only_https":     strconv.FormatBool(onlyHTTPS),
		},
		[]string{},
		map[string]interface{}{},
	)
	g.appendResource(r)
	return nil
}

// PostConvertHook leaves out each setting that a level does not store. The
// provider reads it as false, zero or empty. In the configuration it would
// override what the level inherits.
func (g *SettingsGenerator) PostConvertHook() error {
	if err := g.SkipRefreshed(importreport.ReasonUnsupported, "myrasec_settings",
		"the provider does not say which settings this level stores", func(r *terraformutils.Resource) bool {
			return storedSettings(r) == nil && overridden(r) != ""
		}); err != nil {
		return err
	}
	for i := range g.Resources {
		r := &g.Resources[i]
		stored := storedSettings(r)
		maps.DeleteFunc(r.Item, func(name string, value any) bool { return overrides(stored, name, value) })
		// This empty set is a value: the CDN keeps no metadata.
		if stored["keep_image_metadata"] && r.Item["keep_image_metadata"] == nil {
			r.Item["keep_image_metadata"] = []any{}
		}
	}
	return nil
}

// ValidateImportPlan refuses what PostConvertHook leaves out. A saved plan can
// come from an earlier build, or can be edited.
func (p *MyrasecProvider) ValidateImportPlan(services map[string][]terraformutils.Resource) error {
	for _, rows := range services {
		for i := range rows {
			r := &rows[i]
			if r.InstanceInfo == nil || r.InstanceState == nil || r.InstanceInfo.Type != "myrasec_settings" {
				continue // The check for all providers reports incomplete rows.
			}
			if name := overridden(r); name != "" {
				return fmt.Errorf("cannot publish myrasec_settings %q: its state does not show that this level stores %s, and the configuration would override an inherited value; regenerate the plan in a new output directory", r.InstanceState.ID, name)
			}
		}
	}
	return nil
}

func overridden(r *terraformutils.Resource) string {
	stored := storedSettings(r)
	for name, value := range r.Item {
		if overrides(stored, name, value) {
			return name
		}
	}
	return ""
}

// overrides reports a setting in the configuration that the level does not
// store. Provider 1.85.0 also lists a certificate pair that is unset, as empty
// sets. Only for keep_image_metadata does the provider keep an empty set.
func overrides(stored map[string]bool, name string, value any) bool {
	set, ok := value.([]any)
	return name != "subdomain_name" && (!stored[name] || ok && len(set) == 0 && name != "keep_image_metadata")
}

// storedSettings reads available_attributes, in which the provider lists the
// settings that the level stores. It is nil if the state does not have the
// list, or if the typed and the flat state have different ones.
func storedSettings(r *terraformutils.Resource) map[string]bool {
	flat := r.InstanceState.Attributes
	size, listed := flat["available_attributes.#"]
	var stored map[string]bool
	if listed {
		stored = make(map[string]bool)
		for key, name := range flat {
			if strings.HasPrefix(key, "available_attributes.") && !strings.HasSuffix(key, "#") {
				stored[name] = true
			}
		}
		if strconv.Itoa(len(stored)) != size {
			return nil
		}
	}
	if len(r.InstanceState.TypedAttributes) == 0 {
		return stored
	}
	var state struct {
		Stored []string `json:"available_attributes"`
	}
	if json.Unmarshal(r.InstanceState.TypedAttributes, &state) != nil || state.Stored == nil {
		return nil
	}
	typed := make(map[string]bool)
	for _, name := range state.Stored {
		typed[name] = true
	}
	if listed && !maps.Equal(typed, stored) {
		return nil
	}
	return typed
}

// InitResources
func (g *SettingsGenerator) InitResources() error {
	return g.InitResourcesContext(context.Background())
}

func (g *SettingsGenerator) InitResourcesContext(ctx context.Context) error {
	api, err := g.initializeAPI()
	if err != nil {
		return err
	}

	return createResourcesPerSubDomain(ctx, api, g.createSettingResources, true)
}
