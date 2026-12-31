// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/retired"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/zclconf/go-cty/cty"
	"google.golang.org/api/compute/v1"
)

type GCPProvider struct { //nolint
	// Regions holds every region of a command that imports one at a time. A pass
	// then knows what the others cover. Empty means that this is the only pass.
	Regions []string
	// Retries is the budget of a command that imports several scopes. Without
	// it, each scope has its own.
	Retries *RetryBudget
	terraformutils.Provider
	projectName  string
	region       compute.Region
	providerType string
	ctx          context.Context
}

// UseContext ends the region lookup with the command.
func (p *GCPProvider) UseContext(ctx context.Context) { p.ctx = ctx }

func (p *GCPProvider) context() context.Context {
	return withRetryBudget(cmp.Or(p.ctx, context.Background()), p.Retries)
}

var newComputeService = func(ctx context.Context) (*compute.Service, error) {
	options, err := restRetries(ctx, computeAPI)
	if err != nil {
		return nil, err
	}
	return compute.NewService(ctx, options...)
}

// getRegion verifies the region and reads the zones that zonal services scan.
// Without them those services would import nothing and still succeed.
func getRegion(ctx context.Context, project, regionName string) (*compute.Region, error) {
	if regionName == "global" {
		return &compute.Region{}, nil
	}
	target := fmt.Sprintf("region %q of project %q", regionName, project)
	failed := func(err error) error {
		return importreport.ProviderFailure("region lookup", fmt.Errorf("%w: %w", importreport.Guidance(
			"cannot read "+target+"; check both names and the compute.regions.get permission, or use --regions=global for global resources"), err))
	}
	computeService, err := newComputeService(ctx)
	if err != nil {
		return nil, failed(err)
	}
	region, err := computeService.Regions.Get(project, regionName).Fields("name", "zones").Context(ctx).Do()
	if err != nil {
		if throttled(err) || unavailable(err) {
			return nil, importreport.ProviderFailure("region lookup", explainOutage(err))
		}
		return nil, failed(err)
	}
	if region.Name != regionName {
		return nil, importreport.Guidance("the Compute API returned another region for " + target)
	}
	if len(region.Zones) == 0 || slices.ContainsFunc(region.Zones, func(link string) bool {
		return !strings.HasPrefix(link[strings.LastIndexByte(link, '/')+1:], regionName+"-")
	}) {
		return nil, importreport.Guidance("the Compute API returned no usable zone list for " + target + "; retry the import")
	}
	return region, nil
}

func (p *GCPProvider) DiscoveryArgs() []string {
	return []string{cmp.Or(p.region.Name, "global"), p.projectName, p.providerType}
}

func (p *GCPProvider) VerifiedImportScope(ctx context.Context) (string, error) {
	return terraformutils.ImportScopeDigest(ctx, p.GetName(), p.projectName, cmp.Or(p.region.Name, "global"))
}

func (p *GCPProvider) Init(args []string) error {
	return p.initTarget(args, false)
}

// InitPlan needs the saved project and provider variant, not Compute's zone
// catalog. Never select a project from the environment during replay.
func (p *GCPProvider) InitPlan(args []string) error {
	return p.initTarget(args, true)
}

func (p *GCPProvider) initTarget(args []string, replay bool) error {
	*p = GCPProvider{Regions: p.Regions, Retries: cmp.Or(p.Retries, new(RetryBudget)), ctx: p.ctx}

	if len(args) == 0 || args[0] == "" {
		return errors.New("gcp region must be provided")
	}
	if len(args) > 3 {
		return errors.New("gcp: expected at most region, project and provider type")
	}
	var variant string
	if len(args) > 2 {
		variant = args[2]
		if variant != "" && variant != "beta" {
			return errors.New("unsupported Google provider type: omit --provider-type or specify beta")
		}
	}

	var projectName string
	if len(args) > 1 {
		projectName = args[1]
	} else if !replay {
		projectName = os.Getenv("GOOGLE_CLOUD_PROJECT")
	}
	if projectName == "" {
		return errors.New("google cloud project name must be set")
	}
	if !replay {
		region, err := getRegion(p.context(), projectName, args[0])
		if err != nil {
			return err
		}
		p.region = *region
	} else if args[0] != "global" {
		p.region.Name = args[0]
	}
	p.projectName = projectName
	p.Config = cty.ObjectVal(map[string]cty.Value{"project": cty.StringVal(projectName)})
	p.providerType = variant
	return nil
}

func (p *GCPProvider) GetName() string {
	if p.providerType != "" {
		return "google-" + p.providerType
	}
	return "google"
}

func (p *GCPProvider) InitService(serviceName string, verbose bool) error {
	create, ok := serviceFactories[serviceName]
	if !ok {
		p.Service = nil
		if err := retired.Google(serviceName); err != nil {
			return err
		}
		return errors.New("gcp: " + serviceName + " not supported service")
	}
	facade := &GCPFacade{service: create(), retries: p.Retries}
	facade.UseContext(cmp.Or(p.ctx, context.Background()))
	p.Service = facade
	terraformutils.ConfigureService(p.Service, serviceName, verbose, p.GetName())
	p.Service.SetArgs(map[string]interface{}{
		"region":  p.region,
		"regions": p.Regions,
		"project": p.projectName,
	})
	return nil
}

// ValidateFilters checks the effective selection before region or provider lookup.
func (GCPProvider) ValidateFilters(raw, services []string) error {
	for _, service := range services {
		if err := retired.Google(service); err != nil {
			return err
		}
	}
	filters, err := terraformutils.ParseFilters(raw)
	if err != nil {
		return err
	}
	for _, filter := range filters {
		if err := retired.Google(filter.ServiceName); err != nil {
			return err
		}
	}
	if slices.Contains(services, "gcs") {
		_, err = gcsSelection(filters)
	}
	return err
}

// Share constructors only. Generators retain per-import args, filters and inventory.
var serviceFactories = func() map[string]func() terraformutils.ServiceGenerator {
	services := computeServiceFactories()
	services["artifactRegistry"] = func() terraformutils.ServiceGenerator { return &ArtifactRegistryGenerator{} }
	services["bigQuery"] = func() terraformutils.ServiceGenerator { return &BigQueryGenerator{} }
	services["cloudFunctions"] = func() terraformutils.ServiceGenerator { return &CloudFunctionsGenerator{} }
	services["cloudRun"] = func() terraformutils.ServiceGenerator { return &CloudRunGenerator{} }
	services["cloudsql"] = func() terraformutils.ServiceGenerator { return &CloudSQLGenerator{} }
	services["cloudtasks"] = func() terraformutils.ServiceGenerator { return &CloudTaskGenerator{} }
	services["dataProc"] = func() terraformutils.ServiceGenerator { return &DataprocGenerator{} }
	services["dns"] = func() terraformutils.ServiceGenerator { return &CloudDNSGenerator{} }
	services["gcs"] = func() terraformutils.ServiceGenerator { return &GcsGenerator{} }
	services["gke"] = func() terraformutils.ServiceGenerator { return &GkeGenerator{} }
	services["iam"] = func() terraformutils.ServiceGenerator { return &IamGenerator{} }
	services["kms"] = func() terraformutils.ServiceGenerator { return &KmsGenerator{} }
	services["logging"] = func() terraformutils.ServiceGenerator { return &LoggingGenerator{} }
	services["memoryStore"] = func() terraformutils.ServiceGenerator { return &MemoryStoreGenerator{} }
	services["monitoring"] = func() terraformutils.ServiceGenerator { return &MonitoringGenerator{} }
	services["project"] = func() terraformutils.ServiceGenerator { return &ProjectGenerator{} }
	services["instances"] = func() terraformutils.ServiceGenerator { return &InstancesGenerator{} }
	services["pubsub"] = func() terraformutils.ServiceGenerator { return &PubsubGenerator{} }
	services["regionSslCertificates"] = func() terraformutils.ServiceGenerator { return &RegionSslCertificatesGenerator{} }
	services["schedulerJobs"] = func() terraformutils.ServiceGenerator { return &SchedulerJobsGenerator{} }
	services["cloudbuild"] = func() terraformutils.ServiceGenerator { return &CloudBuildGenerator{} }
	services["routers"] = func() terraformutils.ServiceGenerator { return &RoutersGenerator{} }
	services["routes"] = func() terraformutils.ServiceGenerator { return &RoutesGenerator{} }
	services["secretManager"] = func() terraformutils.ServiceGenerator { return &SecretManagerGenerator{} }
	services["sslCertificates"] = func() terraformutils.ServiceGenerator { return &SslCertificatesGenerator{} }
	return services
}()

func (p *GCPProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	services := make(map[string]terraformutils.ServiceGenerator, len(serviceFactories))
	for name, create := range serviceFactories {
		services[name] = &GCPFacade{service: create()}
	}
	return services
}

func (GCPProvider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{
		"backendBuckets": {"gcs": []string{"bucket_name", "name"}},
		"firewall":       {"networks": []string{"network", "self_link"}},
		"gke": {
			"networks":    []string{"network", "self_link"},
			"subnetworks": []string{"subnetwork", "self_link"},
		},
		"instanceTemplates": {
			"networks":    []string{"network", "self_link"},
			"subnetworks": []string{"subnetworks", "self_link"},
		},
		"regionInstanceGroupManagers": {"instanceTemplates": []string{"version.instance_template", "self_link"}},
		"instanceGroupManagers":       {"instanceTemplates": []string{"version.instance_template", "self_link"}},
		"routers":                     {"networks": []string{"network", "self_link"}},
		"routes":                      {"networks": []string{"network", "self_link"}},
		"subnetworks":                 {"networks": []string{"network", "self_link"}},
		"forwardingRules": {
			"regionBackendServices": []string{"backend_service", "self_link"},
			"networks":              []string{"network", "self_link"},
		},
		"globalForwardingRules": {
			"targetHttpsProxies": []string{"target", "self_link"},
			"targetHttpProxies":  []string{"target", "self_link"},
			"targetSslProxies":   []string{"target", "self_link"},
		},
		"targetHttpsProxies": {
			"urlMaps": []string{"url_map", "self_link"},
		},
		"targetHttpProxies": {
			"urlMaps": []string{"url_map", "self_link"},
		},
		"targetSslProxies": {
			"backendServices": []string{"backend_service", "self_link"},
		},
		"backendServices": {
			"regionInstanceGroupManagers": []string{"backend.group", "instance_group"},
			"instanceGroupManagers":       []string{"backend.group", "instance_group"},
			"healthChecks":                []string{"health_checks", "self_link"},
		},
		"regionBackendServices": {
			"regionInstanceGroupManagers": []string{"backend.group", "instance_group"},
			"instanceGroupManagers":       []string{"backend.group", "instance_group"},
			"healthChecks":                []string{"health_checks", "self_link"},
		},
		"urlMaps": {
			"backendServices": []string{
				"default_service", "self_link",
				"path_matcher.default_service", "self_link",
				"path_matcher.path_rule.service", "self_link",
			},
			"regionBackendServices": []string{
				"default_service", "self_link",
				"path_matcher.default_service", "self_link",
				"path_matcher.path_rule.service", "self_link",
			},
		},
	}
}
func (p GCPProvider) GetProviderData(_ ...string) map[string]interface{} {
	return map[string]interface{}{
		"provider": map[string]interface{}{
			p.GetName(): map[string]interface{}{
				"project": p.projectName,
			},
		},
	}
}
