//nolint:revive // lint triage: legacy provider/API/security baseline is tracked in #175.
package myrasec

import (
	"context"
	"fmt"
	"strconv"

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

// PostConvertHook skips settings with a CSP nonce key. Myra returns the key,
// and an update without it would remove it.
func (g *SettingsGenerator) PostConvertHook() error {
	return g.SkipRefreshed(importreport.ReasonCredential, "myrasec_settings", "its CSP nonce key would be written to configuration and state", terraformutils.HoldsAny("csp_nonce_psk"))
}
