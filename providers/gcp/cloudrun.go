// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"google.golang.org/api/compute/v1"
	"google.golang.org/api/run/v2"
)

const cloudRunService = "cloud_run_v2_service"

type CloudRunGenerator struct {
	GCPService
}

func (g *CloudRunGenerator) InitResources() error {
	region := g.GetArgs()["region"].(compute.Region).Name
	// services.list requires an actual region; '-' is not supported.
	if region == "" {
		regions, _ := g.GetArgs()["regions"].([]string)
		if !slices.ContainsFunc(regions, computeRegion.MatchString) {
			g.CountUnread(importreport.ReasonOperatorInput, "google_"+cloudRunService)
		}
		g.Resources = nil
		return nil
	}
	ctx := context.Background()
	client, err := run.NewService(ctx)
	if err != nil {
		return err
	}
	return g.loadRunServices(ctx, client, g.GetArgs()["project"].(string), region)
}

func (g *CloudRunGenerator) loadRunServices(ctx context.Context, client *run.Service, project, region string) error {
	parent := "projects/" + project + "/locations/" + region
	prefix := parent + "/services/"
	var resources []terraformutils.Resource
	visit := func(service *run.GoogleCloudRunV2Service) error {
		name, ok := strings.CutPrefix(service.Name, prefix)
		if !ok || !resourceSegment(name) {
			return errors.New("cloudRun: unexpected service scope")
		}
		if !g.selected(cloudRunService, service.Name, "name", name) {
			return nil
		}
		if reason, detail := unimportableRunService(service); reason != "" {
			return g.ineligible(reason, cloudRunService, name, detail, g.typed(cloudRunService, "id", "name"))
		}
		// A terminal failure is excluded above. Everything else still changes.
		if service.DeleteTime != "" || service.Reconciling || service.TerminalCondition == nil || service.TerminalCondition.State != "CONDITION_SUCCEEDED" {
			return unsettled(cloudRunService, name)
		}
		resources = append(resources, terraformutils.NewResource(service.Name, region+"/"+name, "google_"+cloudRunService, g.ProviderName,
			seedLabels(map[string]string{"project": project, "location": region, "name": name, "deletion_protection": "true"}, service.Labels), []string{"labels."}, nil))
		return nil
	}
	services := client.Projects.Locations.Services
	if names := g.exactNames(cloudRunService, prefix, "name"); names != nil {
		for _, name := range names {
			service, err := services.Get(prefix + name).Context(ctx).Do()
			if err != nil {
				if g.absent(cloudRunService, prefix, name, err) {
					continue
				}
				return fmt.Errorf("get cloud run service: %w", err)
			}
			if service.Name != prefix+name {
				return errors.New("cloudRun: unexpected service identity")
			}
			if err := visit(service); err != nil {
				return err
			}
		}
	} else if err := services.List(parent).Pages(ctx, func(page *run.GoogleCloudRunV2ListServicesResponse) error {
		if len(page.Unreachable) != 0 {
			return errors.New("cloudRun: incomplete regional inventory")
		}
		for _, service := range page.Services {
			if err := visit(service); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return fmt.Errorf("list cloud run services: %w", err)
	}
	g.Resources = resources
	return nil
}

// Cloud Functions owns its backing services. Never export source builds or
// inline runtime inputs, which can carry credentials even in non-sensitive
// provider fields. Secret Manager references do not disclose the secret.
// The returned reason must not repeat any of those inputs.
func unimportableRunService(service *run.GoogleCloudRunV2Service) (reason importreport.Reason, detail string) {
	template := service.Template
	switch {
	case managedByGoogle(service.Labels):
		return importreport.ReasonProviderManaged, "managed by another Google service"
	case service.BuildConfig != nil:
		return importreport.ReasonUnsupported, "built from source"
	case service.MultiRegionSettings != nil:
		return importreport.ReasonUnsupported, "multi-region service"
	case len(service.Annotations) != 0 || (template != nil && len(template.Annotations) != 0):
		return importreport.ReasonCredential, "annotations may contain credentials"
	case template == nil || len(template.Containers) == 0 || template.Sandboxes != nil:
		return importreport.ReasonUnsupported, "unsupported service template"
	}
	for _, container := range template.Containers {
		if container.Image == "" || container.SourceCode != nil || container.BuildConfig != nil {
			return importreport.ReasonUnsupported, "built from source"
		}
		if len(container.Command) != 0 || len(container.Args) != 0 {
			return importreport.ReasonCredential, "command or arguments may contain credentials"
		}
		for _, env := range container.Env {
			if env.Value != "" || env.ValueSource == nil || env.ValueSource.SecretKeyRef == nil || env.ValueSource.SecretKeyRef.Secret == "" {
				return importreport.ReasonCredential, "inline environment values may contain credentials"
			}
		}
		for _, probe := range []*run.GoogleCloudRunV2Probe{container.StartupProbe, container.LivenessProbe, container.ReadinessProbe} {
			if probe != nil && probe.HttpGet != nil && (len(probe.HttpGet.HttpHeaders) != 0 || strings.Contains(probe.HttpGet.Path, "?")) {
				return importreport.ReasonCredential, "probe headers or query parameters may contain credentials"
			}
		}
	}
	if !service.Reconciling && service.DeleteTime == "" && service.TerminalCondition != nil && service.TerminalCondition.State == "CONDITION_FAILED" {
		return importreport.ReasonNotReady, "its latest deployment failed"
	}
	return "", ""
}

func (g *CloudRunGenerator) PostConvertHook() error {
	// The provider makes a fresh GET after discovery. Refuse publication if
	// the revision acquired literal inputs in the intervening window.
	for _, r := range g.Resources {
		for key, value := range r.InstanceState.Attributes {
			if value == "" || strings.HasSuffix(key, ".#") || strings.HasSuffix(key, ".%") {
				continue
			}
			if strings.HasPrefix(key, "build_config.") || strings.HasPrefix(key, "annotations.") ||
				strings.HasPrefix(key, "template.0.annotations.") || strings.HasPrefix(key, "template.0.sandboxes.") ||
				strings.Contains(key, ".command.") || strings.Contains(key, ".args.") || strings.Contains(key, ".http_headers.") ||
				(strings.Contains(key, ".env.") && strings.HasSuffix(key, ".value")) ||
				(strings.HasSuffix(key, ".http_get.0.path") && strings.Contains(value, "?")) {
				return errors.New("cloudRun: service changed to contain unsafe inline inputs")
			}
		}
	}
	return nil
}
