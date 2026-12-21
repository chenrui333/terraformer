// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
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
		if !importableRunService(service) {
			return nil
		}
		resources = append(resources, terraformutils.NewResource(service.Name, region+"/"+name, "google_"+cloudRunService, g.ProviderName,
			map[string]string{"project": project, "location": region, "name": name, "deletion_protection": "true"}, nil, nil))
		return nil
	}
	services := client.Projects.Locations.Services
	if names := g.exactNames(cloudRunService, prefix, "name"); names != nil {
		for _, name := range names {
			service, err := services.Get(prefix + name).Context(ctx).Do()
			if err != nil {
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
func importableRunService(service *run.GoogleCloudRunV2Service) bool {
	if service.DeleteTime != "" || service.Reconciling || service.TerminalCondition == nil || service.TerminalCondition.State != "CONDITION_SUCCEEDED" ||
		service.BuildConfig != nil || service.MultiRegionSettings != nil || service.Labels["goog-managed-by"] != "" || len(service.Annotations) != 0 {
		return false
	}
	template := service.Template
	if template == nil || len(template.Containers) == 0 || template.Sandboxes != nil || len(template.Annotations) != 0 {
		return false
	}
	for _, container := range template.Containers {
		if container.Image == "" || container.SourceCode != nil || container.BuildConfig != nil || len(container.Command) != 0 || len(container.Args) != 0 {
			return false
		}
		for _, env := range container.Env {
			if env.Value != "" || env.ValueSource == nil || env.ValueSource.SecretKeyRef == nil || env.ValueSource.SecretKeyRef.Secret == "" {
				return false
			}
		}
		for _, probe := range []*run.GoogleCloudRunV2Probe{container.StartupProbe, container.LivenessProbe, container.ReadinessProbe} {
			if probe != nil && probe.HttpGet != nil && (len(probe.HttpGet.HttpHeaders) != 0 || strings.Contains(probe.HttpGet.Path, "?")) {
				return false
			}
		}
	}
	return true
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
