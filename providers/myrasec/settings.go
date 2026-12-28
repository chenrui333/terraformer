//nolint:revive // lint triage: legacy provider/API/security baseline is tracked in #175.
package myrasec

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	mgo "github.com/Myra-Security-GmbH/myrasec-go/v2"
	"github.com/chenrui333/terraformer/terraformutils"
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
// provider reads it as false, zero or empty, and lists only the stored ones in
// available_attributes. Any other setting in the configuration would override
// what the level inherits.
func (g *SettingsGenerator) PostConvertHook() error {
	for i := range g.Resources {
		r := &g.Resources[i]
		state := r.InstanceState.Attributes
		if _, ok := state["available_attributes.#"]; !ok {
			continue
		}
		stored := make(map[string]bool)
		for key, name := range state {
			if strings.HasPrefix(key, "available_attributes.") && !strings.HasSuffix(key, "#") {
				stored[name] = true
			}
		}
		for name := range r.Item {
			if name != "subdomain_name" && !stored[name] {
				delete(r.Item, name)
			}
		}
		// A stored empty set overrides the set of the parent level.
		for name := range stored {
			if r.Item[name] == nil && state[name+".#"] == "0" {
				r.Item[name] = []any{}
			}
		}
	}
	return nil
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
