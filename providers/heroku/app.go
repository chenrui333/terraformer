// SPDX-License-Identifier: Apache-2.0

//nolint:staticcheck // lint triage: legacy provider/API/security baseline is tracked in #175.
package heroku

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	heroku "github.com/heroku/heroku-go/v6"
)

type AppGenerator struct {
	HerokuService
}

// The IDs of features and drains start with the ID of the app.
var appKinds = terraformutils.Kind{Name: "app", Below: []terraformutils.Kind{
	{Name: "app_feature", Under: terraformutils.IDsStartWithParent(":")},
	{Name: "addon", Below: []terraformutils.Kind{{Name: "addon_attachment"}}},
	{Name: "app_webhook"},
	{Name: "ssl"},
	{Name: "domain"},
	{Name: "drain", Under: terraformutils.IDsStartWithParent(":")},
	{Name: "formation"},
}}

// The config vars of an app often hold secrets, and Heroku does not tell which.
// They are optional and computed, so leaving them out plans no change, even if
// earlier state has them. docs/heroku.md explains how to manage them.
func (g *AppGenerator) InitResources() error {
	svc := g.generateService()
	ctx := context.Background()
	team := g.GetArgs()["team"].(string)

	var apps []heroku.App
	add := func(app heroku.App) {
		if !slices.ContainsFunc(apps, func(known heroku.App) bool { return known.ID == app.ID }) {
			apps = append(apps, app)
		}
	}
	if team != "" {
		// Only this list says which apps the team has.
		teamApps, err := svc.TeamAppListByTeam(ctx, team, &heroku.ListRange{Field: "id", Max: 1000})
		if err != nil {
			return fmt.Errorf("Error querying apps by team '%s': %w", team, err)
		}
		ids := map[string]string{}
		for _, app := range teamApps {
			ids[app.Name] = app.ID
			add(heroku.App{ID: app.ID, Name: app.Name})
		}
		for _, filter := range g.Filter {
			if filter.FieldPath != "id" || filter.ServiceName != "app" {
				continue
			}
			for i, name := range filter.AcceptableValues {
				if id := ids[name]; id != "" {
					filter.AcceptableValues[i] = id
				}
			}
		}
	} else {
		scoped := false
		for _, filter := range g.Filter {
			if filter.FieldPath != "id" || !filter.IsApplicable("app") {
				continue
			}
			scoped = true
			for i, appID := range filter.AcceptableValues {
				app, err := svc.AppInfo(ctx, appID)
				if err != nil {
					return fmt.Errorf("Error filtering apps by app '%s': %w", appID, err)
				}
				filter.AcceptableValues[i] = app.ID // It can be a name.
				add(*app)
			}
		}
		if !scoped {
			return fmt.Errorf("Heroku Apps must be scoped by team or filtered by app: --team=<name> or --filter=app=<ID>")
		}
	}

	selection := g.Selection(appKinds)
	for _, app := range apps {
		if !selection.Emits(app.ID) && !selection.Visits(app.ID) {
			continue
		}
		if team != "" {
			// The list does not say whether Heroku manages the certificate.
			info, err := svc.AppInfo(ctx, app.ID)
			if err != nil {
				return fmt.Errorf("Error reading app '%s' of team '%s': %w", app.ID, team, err)
			}
			app = *info
		}
		g.Emit(selection, terraformutils.NewSimpleResource(app.ID, app.Name, "heroku_app", "heroku", []string{}))
		for _, below := range []struct {
			kind string
			load func(context.Context, *heroku.Service, terraformutils.Selection, heroku.App) error
		}{
			{"app_feature", g.loadAppFeatures},
			{"addon", g.loadAddons},
			{"app_webhook", g.loadAppWebhooks},
			{"ssl", g.loadSsl},
			{"domain", g.loadDomains},
			{"drain", g.loadDrains},
			{"formation", g.loadFormations},
		} {
			if from := selection.Below(below.kind, app.ID); from.Reads() {
				if err := below.load(ctx, svc, from, app); err != nil {
					return err
				}
			}
		}
	}

	return nil
}

func (g *AppGenerator) loadAppFeatures(ctx context.Context, svc *heroku.Service, from terraformutils.Selection, app heroku.App) error {
	appFeatures, err := svc.AppFeatureList(ctx, app.ID, &heroku.ListRange{Field: "id", Max: 1000})
	if err != nil {
		return fmt.Errorf("Error listing for features for app '%s': %w", app.ID, err)
	}
	for _, appFeature := range appFeatures {
		if !appFeature.Enabled {
			continue
		}
		g.Emit(from, terraformutils.NewResource(
			fmt.Sprintf("%s:%s", app.ID, appFeature.Name),
			fmt.Sprintf("%s-%s", app.Name, appFeature.Name),
			"heroku_app_feature",
			"heroku",
			map[string]string{"app_id": app.ID},
			[]string{},
			map[string]interface{}{
				"app_id": fmt.Sprintf("${heroku_app.tfer--%s.id}", app.Name),
			}))
	}
	return nil
}

func (g *AppGenerator) loadAddons(ctx context.Context, svc *heroku.Service, from terraformutils.Selection, app heroku.App) error {
	addons, err := svc.AddOnListByApp(ctx, app.ID, &heroku.ListRange{Field: "id", Max: 1000})
	if err != nil {
		return fmt.Errorf("Error listing addons by app '%s': %w", app.ID, err)
	}
	for _, addon := range addons {
		g.Emit(from, terraformutils.NewResource(
			addon.ID,
			addon.Name,
			"heroku_addon",
			"heroku",
			map[string]string{"app_id": app.ID},
			[]string{},
			map[string]interface{}{
				"app_id": fmt.Sprintf("${heroku_app.tfer--%s.id}", app.Name),
			}))
		if !from.Visits(addon.ID) {
			continue
		}
		attachments, err := svc.AddOnAttachmentListByAddOn(ctx, addon.ID, &heroku.ListRange{Field: "id", Max: 1000})
		if err != nil {
			return fmt.Errorf("Error listing addon attachments by addon '%s': %w", addon.Name, err)
		}
		for _, attachment := range attachments {
			g.Emit(from.Below("addon_attachment", addon.ID), terraformutils.NewResource(
				attachment.ID,
				fmt.Sprintf("%s-%s", attachment.App.Name, attachment.Name),
				"heroku_addon_attachment",
				"heroku",
				map[string]string{
					"app_id":   attachment.App.ID,
					"addon_id": attachment.Addon.ID,
				},
				[]string{},
				map[string]interface{}{
					"app_id":   fmt.Sprintf("${heroku_app.tfer--%s.id}", attachment.App.Name),
					"addon_id": fmt.Sprintf("${heroku_addon.tfer--%s.id}", attachment.Addon.Name),
				}))
		}
	}
	return nil
}

func (g *AppGenerator) loadAppWebhooks(ctx context.Context, svc *heroku.Service, from terraformutils.Selection, app heroku.App) error {
	appWebhooks, err := svc.AppWebhookList(ctx, app.ID, &heroku.ListRange{Field: "id", Max: 1000})
	if err != nil {
		return fmt.Errorf("Error listing webhooks for app '%s': %w", app.ID, err)
	}
	for _, appWebhook := range appWebhooks {
		g.Emit(from, terraformutils.NewResource(
			appWebhook.ID,
			appWebhook.ID,
			"heroku_app_webhook",
			"heroku",
			map[string]string{"app_id": app.ID},
			[]string{},
			map[string]interface{}{
				"app_id": fmt.Sprintf("${heroku_app.tfer--%s.id}", app.Name),
			}))
	}
	return nil
}

func (g *AppGenerator) loadSsl(ctx context.Context, svc *heroku.Service, from terraformutils.Selection, app heroku.App) error {
	// When app is using automated certificate management, do not import this resource.
	if app.Acm {
		return nil
	}
	sniEnpoints, err := svc.SniEndpointList(ctx, app.ID, &heroku.ListRange{Field: "id", Max: 1000})
	if err != nil {
		return fmt.Errorf("Error listing SNI endpoints (SSL) for app '%s': %w", app.ID, err)
	}
	for _, sniEndpoint := range sniEnpoints {
		// Empty domains indicates inactive endpoint, such as expired/past ACM cert
		if len(sniEndpoint.Domains) < 1 {
			continue
		}
		g.Emit(from, terraformutils.NewResource(
			sniEndpoint.ID,
			sniEndpoint.Name,
			"heroku_ssl",
			"heroku",
			map[string]string{"app_id": app.ID},
			[]string{},
			map[string]interface{}{
				"app_id": fmt.Sprintf("${heroku_app.tfer--%s.id}", app.Name),
			}))
	}
	return nil
}

func (g *AppGenerator) loadDomains(ctx context.Context, svc *heroku.Service, from terraformutils.Selection, app heroku.App) error {
	domains, err := svc.DomainList(ctx, app.ID, &heroku.ListRange{Field: "id", Max: 1000})
	if err != nil {
		return fmt.Errorf("Error listing domains for app '%s': %w", app.ID, err)
	}
	for _, domain := range domains {
		if strings.HasSuffix(domain.Hostname, "herokuapp.com") {
			continue
		}
		g.Emit(from, terraformutils.NewResource(
			domain.ID,
			strings.ReplaceAll(domain.Hostname, ".", "-"),
			"heroku_domain",
			"heroku",
			map[string]string{"app_id": app.ID},
			[]string{},
			map[string]interface{}{
				"app_id": fmt.Sprintf("${heroku_app.tfer--%s.id}", app.Name),
			}))
	}
	return nil
}

func (g *AppGenerator) loadDrains(ctx context.Context, svc *heroku.Service, from terraformutils.Selection, app heroku.App) error {
	drains, err := svc.LogDrainList(ctx, app.ID, &heroku.ListRange{Field: "id", Max: 1000})
	if err != nil {
		return fmt.Errorf("Error listing log drains by app '%s': %w", app.ID, err)
	}
	for _, drain := range drains {
		g.Emit(from, terraformutils.NewResource(
			fmt.Sprintf("%s:%s", app.ID, drain.ID),
			fmt.Sprintf("%s-%s", app.Name, drain.ID),
			"heroku_drain",
			"heroku",
			map[string]string{"app_id": app.ID},
			[]string{},
			map[string]interface{}{
				"app_id": fmt.Sprintf("${heroku_app.tfer--%s.id}", app.Name),
			}))
	}
	return nil
}

func (g *AppGenerator) loadFormations(ctx context.Context, svc *heroku.Service, from terraformutils.Selection, app heroku.App) error {
	formations, err := svc.FormationList(ctx, app.ID, &heroku.ListRange{Field: "id", Max: 1000})
	if err != nil {
		return fmt.Errorf("Error listing formations for app '%s': %w", app.ID, err)
	}
	for _, formation := range formations {
		g.Emit(from, terraformutils.NewResource(
			formation.ID,
			fmt.Sprintf("%s-%s", app.Name, formation.Type),
			"heroku_formation",
			"heroku",
			map[string]string{"app_id": app.ID},
			[]string{},
			map[string]interface{}{
				"app_id": fmt.Sprintf("${heroku_app.tfer--%s.id}", app.Name),
			}))
	}
	return nil
}
