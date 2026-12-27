// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chenrui333/terraformer/providers/kubernetes/cluster"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/zclconf/go-cty/cty"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	_ "k8s.io/client-go/plugin/pkg/client/auth/gcp" // GKE support
	"k8s.io/client-go/tools/clientcmd"
)

type KubernetesProvider struct { //nolint
	terraformutils.Provider
	verbose   string
	catalogMu sync.Mutex
	catalog   *serviceCatalog
	session   *cluster.Session
	replay    bool
	// Objects that the last post-processing found in another service.
	duplicates map[string][]importreport.Skip
}

type schemaWrapper interface {
	GetSchema() *providerproto.GetProviderSchemaResponse
	Kill()
}

type serviceCatalog struct {
	once        sync.Once
	openWrapper func(bool) (schemaWrapper, error)
	loadClients func() (*clusterClients, error)
	clients     *clusterClients
	services    serviceFactories
	unread      int // API groups whose services are missing
	err         error
}

// Only constructors and cluster clients are shared. Each selection starts
// with its own empty filters, arguments and resource slice.
type serviceFactories map[string]func(KubernetesService) terraformutils.ServiceGenerator

func (p *KubernetesProvider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{}
}

func (p *KubernetesProvider) GetProviderData(_ ...string) map[string]interface{} {
	return map[string]interface{}{}
}

func (p *KubernetesProvider) Init(args []string) error {
	p.Service = nil
	p.catalog = nil
	p.session = nil
	p.replay = false
	p.verbose = ""
	if len(args) > 0 {
		p.verbose = args[0]
	}
	return nil
}

func (p *KubernetesProvider) PrepareImport(ctx context.Context, _ []string) error {
	p.session = nil
	clients, err := p.sessionCatalog().loadClients()
	if err != nil {
		return err
	}
	if err := clients.session.Verify(ctx, clients.core, p.GetName(), "api"); err != nil {
		return err
	}
	p.session = clients.session
	return nil
}

func (p *KubernetesProvider) ImportEnvironment() []string {
	return p.session.Env
}

func (p *KubernetesProvider) VerifiedImportScope(ctx context.Context) (string, error) {
	return p.session.Recheck(ctx, p.GetName(), "api")
}

func (p *KubernetesProvider) InitPlan(args []string) error {
	if err := p.Init(args); err != nil {
		return err
	}
	p.replay = true
	return nil
}

func (p *KubernetesProvider) GetName() string {
	return "kubernetes"
}

func (p *KubernetesProvider) sessionCatalog() *serviceCatalog {
	p.catalogMu.Lock()
	defer p.catalogMu.Unlock()
	if p.catalog == nil {
		load := sync.OnceValues(newClusterClients)
		p.catalog = &serviceCatalog{loadClients: load, openWrapper: func(verbose bool) (schemaWrapper, error) {
			clients, err := load()
			if err != nil {
				return nil, err
			}
			return providerwrapper.NewProviderWrapperWithEnv("kubernetes", cty.Value{}, verbose, clients.session.Env)
		}}
	}
	return p.catalog
}

func (p *KubernetesProvider) loadCatalog() (*serviceCatalog, error) {
	catalog := p.sessionCatalog()
	catalog.once.Do(func() {
		catalog.err = catalog.discover(p.verbose == "true")
	})
	return catalog, catalog.err
}

func (p *KubernetesProvider) InitService(serviceName string, verbose bool) error {
	p.Service = nil
	if p.replay {
		// Dynamic selectors belong to the saved cluster. Validate their shape
		// without opening today's kubeconfig, plugin or discovery endpoints.
		parts := strings.Split(serviceName, "/")
		if len(parts) > 3 || slices.ContainsFunc(parts, func(part string) bool {
			return len(validation.IsDNS1123Subdomain(part)) != 0
		}) {
			return fmt.Errorf("invalid Kubernetes plan service %q", serviceName)
		}
		return nil
	}
	catalog, err := p.loadCatalog()
	if err != nil {
		return err
	}
	create, ok := catalog.services[serviceName]
	if !ok {
		return fmt.Errorf("kubernetes: %s not supported resource", serviceName)
	}
	p.Service = create(KubernetesService{clients: catalog.clients})
	terraformutils.ConfigureService(p.Service, serviceName, verbose, p.GetName())
	return nil
}

// UnreadCatalog counts the API groups whose services SupportedServiceNames
// could not list.
func (p *KubernetesProvider) UnreadCatalog() int {
	//listcheck:allow error the import fails with this error
	catalog, err := p.loadCatalog()
	if err != nil {
		return 0 // the import fails with this error
	}
	return catalog.unread
}

// SupportedServiceNames lets list and wildcard imports propagate discovery
// errors without constructing a generator for every advertised API.
func (p *KubernetesProvider) SupportedServiceNames() ([]string, error) {
	catalog, err := p.loadCatalog()
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(catalog.services))
	for name := range catalog.services {
		names = append(names, name)
	}
	return names, nil
}

func (p *KubernetesProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	//listcheck:allow error InitService returns the same error before any import
	catalog, err := p.loadCatalog()
	if err != nil {
		log.Printf("kubernetes: %v", err)
		return map[string]terraformutils.ServiceGenerator{}
	}
	services := make(map[string]terraformutils.ServiceGenerator, len(catalog.services))
	for name, create := range catalog.services {
		services[name] = create(KubernetesService{clients: catalog.clients})
	}
	return services
}

func (c *serviceCatalog) discover(verbose bool) error {
	clients, err := c.loadClients()
	if err != nil {
		return fmt.Errorf("kubernetes client setup: %w", err)
	}
	apis, err := clients.preferred()
	if err != nil {
		return fmt.Errorf("kubernetes API discovery: %w", err)
	}
	c.unread = len(apis.unread)
	provider, err := c.openWrapper(verbose)
	// NewProviderWrapper can return a partially initialized plugin on error.
	if provider != nil {
		defer provider.Kill()
	}
	if err != nil {
		return fmt.Errorf("kubernetes provider startup: %w", err)
	}
	resp := provider.GetSchema()
	if err := resp.Diagnostics.Err(); err != nil {
		return fmt.Errorf("kubernetes provider schema: %w", err)
	}
	hasResourceType := func(name string) bool {
		_, exists := resp.ResourceTypes[name]
		return exists
	}
	resources := serviceFactories{}
	listableResources := map[kubernetesResourceID]struct{}{}
	envResources := map[kubernetesResourceID]struct{}{}
	for _, list := range apis.lists {
		if len(list.APIResources) == 0 {
			continue
		}

		gv, err := schema.ParseGroupVersion(list.GroupVersion)
		if err != nil {
			return fmt.Errorf("kubernetes API discovery: %w", err)
		}

		for _, resource := range list.APIResources {
			if !slices.Contains(resource.Verbs, "list") {
				continue
			}
			listableResources[kubernetesResourceID{group: gv.Group, version: gv.Version, kind: resource.Kind}] = struct{}{}
			if envSupportsResource(resource) {
				envResources[kubernetesResourceID{group: gv.Group, version: gv.Version, kind: resource.Kind}] = struct{}{}
			}

			terraformResourceName, useDynamicClient, ok := selectImportResourceName(gv.Group, gv.Version, resource, hasResourceType)
			if !ok {
				if verbose {
					if reason := importSkipPolicyReason(gv.Group, gv.Version, resource, hasResourceType); reason != "" {
						log.Printf("kubernetes: skipping %s (%s): %s", kubernetesResourceLogName(gv.Group, gv.Version, resource.Name), resource.Kind, reason)
					}
				}
				continue
			}

			addKubernetesResourceService(resources, gv.Group, gv.Version, resource, terraformResourceName, useDynamicClient)
		}
	}
	addDefaultServiceAccountService(resources, listableResources, hasResourceType)
	addNodeTaintService(resources, listableResources, hasResourceType)
	addConfigMapDataService(resources, listableResources, hasResourceType)
	addSecretDataService(resources, listableResources, hasResourceType)
	addEnvService(resources, envResources, hasResourceType)
	addMetadataPatchServices(resources, hasResourceType)
	c.clients, c.services = clients, resources
	return nil
}

func addKubernetesResourceService(
	resources serviceFactories,
	group string,
	version string,
	resource metav1.APIResource,
	terraformResourceName string,
	useDynamicClient bool,
) {
	key := kubernetesResourceServiceKey(group, version, resource.Name, terraformResourceName)
	resources[key] = func(service KubernetesService) terraformutils.ServiceGenerator {
		return &Kind{
			KubernetesService: service,
			Group:             group,
			Version:           version,
			Name:              resource.Kind,
			ResourceName:      resource.Name,
			Namespaced:        resource.Namespaced,
			TerraformType:     terraformResourceName,
			UseDynamicClient:  useDynamicClient,
		}
	}
}

func kubernetesResourceServiceKey(group, version, resourceName, terraformResourceName string) string {
	if terraformResourceName != manifestTerraformResourceName {
		return resourceName
	}
	if group == "" {
		return version + "/" + resourceName
	}
	return group + "/" + version + "/" + resourceName
}

func addDefaultServiceAccountService(
	resources serviceFactories,
	listableResources map[kubernetesResourceID]struct{},
	hasResourceType func(string) bool,
) {
	if _, ok := listableResources[kubernetesResourceID{version: "v1", kind: "ServiceAccount"}]; !ok {
		return
	}
	if !supportsTypedClientResource("", "v1", "ServiceAccount") {
		return
	}

	terraformResourceName, ok := selectTerraformResourceName("", "v1", defaultServiceAccountKind, hasResourceType)
	if !ok {
		return
	}

	resources[defaultServiceAccountServiceName] = func(service KubernetesService) terraformutils.ServiceGenerator {
		return &DefaultServiceAccount{KubernetesService: service, TerraformType: terraformResourceName}
	}
}

func addNodeTaintService(
	resources serviceFactories,
	listableResources map[kubernetesResourceID]struct{},
	hasResourceType func(string) bool,
) {
	if _, ok := listableResources[kubernetesResourceID{version: "v1", kind: "Node"}]; !ok {
		return
	}
	if !supportsTypedClientResource("", "v1", "Node") {
		return
	}
	if !hasResourceType(nodeTaintTerraformType) {
		return
	}

	resources[nodeTaintServiceName] = func(service KubernetesService) terraformutils.ServiceGenerator {
		return &NodeTaint{KubernetesService: service, TerraformType: nodeTaintTerraformType}
	}
}

func addConfigMapDataService(
	resources serviceFactories,
	listableResources map[kubernetesResourceID]struct{},
	hasResourceType func(string) bool,
) {
	if _, ok := listableResources[kubernetesResourceID{version: "v1", kind: "ConfigMap"}]; !ok {
		return
	}
	if !supportsTypedClientResource("", "v1", "ConfigMap") {
		return
	}
	if !hasResourceType(configMapDataTerraformType) {
		return
	}

	resources[configMapDataServiceName] = func(service KubernetesService) terraformutils.ServiceGenerator {
		return &ConfigMapData{KubernetesService: service, TerraformType: configMapDataTerraformType}
	}
}

func addSecretDataService(
	resources serviceFactories,
	listableResources map[kubernetesResourceID]struct{},
	hasResourceType func(string) bool,
) {
	if _, ok := listableResources[kubernetesResourceID{version: "v1", kind: "Secret"}]; !ok {
		return
	}
	if !supportsTypedClientResource("", "v1", "Secret") {
		return
	}
	if !hasResourceType(secretDataTerraformType) {
		return
	}

	resources[secretDataServiceName] = func(service KubernetesService) terraformutils.ServiceGenerator {
		return &SecretData{KubernetesService: service, TerraformType: secretDataTerraformType}
	}
}

func addEnvService(
	resources serviceFactories,
	envResources map[kubernetesResourceID]struct{},
	hasResourceType func(string) bool,
) {
	if !hasResourceType(envTerraformType) {
		return
	}
	for resourceID := range envResources {
		if envSupportsKind(resourceID.kind) {
			resources[envServiceName] = func(service KubernetesService) terraformutils.ServiceGenerator {
				return &Env{KubernetesService: service, TerraformType: envTerraformType}
			}
			return
		}
	}
}

func addMetadataPatchServices(
	resources serviceFactories,
	hasResourceType func(string) bool,
) {
	if hasResourceType(labelsTerraformType) {
		resources[labelsServiceName] = func(service KubernetesService) terraformutils.ServiceGenerator {
			return &MetadataPatch{
				KubernetesService: service,
				TerraformType:     labelsTerraformType,
				AttributeName:     "labels",
				AllowEmptyPattern: labelsAllowEmptyPattern,
			}
		}
	}
	if hasResourceType(annotationsTerraformType) {
		resources[annotationsServiceName] = func(service KubernetesService) terraformutils.ServiceGenerator {
			return &MetadataPatch{
				KubernetesService: service,
				TerraformType:     annotationsTerraformType,
				AttributeName:     "annotations",
				AllowEmptyPattern: annotationsAllowEmptyPattern,
			}
		}
	}
}

func (p *KubernetesProvider) PostProcessImportResources(resourcesByService map[string][]terraformutils.Resource) map[string][]terraformutils.Resource {
	before := make(map[string]map[string]int, len(resourcesByService))
	for service, resources := range resourcesByService {
		before[service] = countTypes(resources)
	}
	resourcesByService = removeDefaultServiceAccountDuplicates(resourcesByService)
	resourcesByService = removeConfigMapDataDuplicates(resourcesByService)
	resourcesByService = removeSecretDataDuplicates(resourcesByService)
	resourcesByService = removeEnvDuplicates(resourcesByService)
	resourcesByService = removeMetadataPatchDuplicates(resourcesByService)
	p.duplicates = make(map[string][]importreport.Skip)
	for service, types := range before {
		after := countTypes(resourcesByService[service])
		for typ, n := range types {
			if n > after[typ] {
				p.duplicates[service] = append(p.duplicates[service], importreport.Skip{Reason: importreport.ReasonDuplicate, Type: typ, Objects: n - after[typ]})
			}
		}
	}
	return resourcesByService
}

// DroppedDuplicates returns what PostProcessImportResources removed from each
// service because another service already has it.
func (p *KubernetesProvider) DroppedDuplicates() map[string][]importreport.Skip { return p.duplicates }

func countTypes(resources []terraformutils.Resource) map[string]int {
	types := make(map[string]int)
	for i := range resources {
		types[resources[i].InstanceInfo.Type]++
	}
	return types
}

func removeDefaultServiceAccountDuplicates(resourcesByService map[string][]terraformutils.Resource) map[string][]terraformutils.Resource {
	defaultServiceAccountIDs := map[string]struct{}{}
	for _, resource := range resourcesByService[defaultServiceAccountServiceName] {
		if resource.InstanceState == nil {
			continue
		}
		defaultServiceAccountIDs[resource.InstanceState.ID] = struct{}{}
	}
	if len(defaultServiceAccountIDs) == 0 {
		return resourcesByService
	}

	serviceAccounts, ok := resourcesByService["serviceaccounts"]
	if !ok {
		return resourcesByService
	}
	filtered := serviceAccounts[:0]
	for _, resource := range serviceAccounts {
		if isDefaultServiceAccountDuplicate(resource, defaultServiceAccountIDs) {
			continue
		}
		filtered = append(filtered, resource)
	}
	resourcesByService["serviceaccounts"] = filtered
	return resourcesByService
}

func removeConfigMapDataDuplicates(resourcesByService map[string][]terraformutils.Resource) map[string][]terraformutils.Resource {
	configMaps, ok := resourcesByService["configmaps"]
	if !ok {
		return resourcesByService
	}
	configMapIDs := map[string]struct{}{}
	for _, resource := range configMaps {
		if resource.InstanceState != nil {
			configMapIDs[resource.InstanceState.ID] = struct{}{}
		}
	}
	if len(configMapIDs) == 0 {
		return resourcesByService
	}

	configMapData, ok := resourcesByService[configMapDataServiceName]
	if !ok {
		return resourcesByService
	}
	filtered := configMapData[:0]
	for _, resource := range configMapData {
		if resource.InstanceState == nil {
			filtered = append(filtered, resource)
			continue
		}
		if _, duplicate := configMapIDs[resource.InstanceState.ID]; duplicate {
			continue
		}
		filtered = append(filtered, resource)
	}
	if len(filtered) == 0 {
		delete(resourcesByService, configMapDataServiceName)
		return resourcesByService
	}
	resourcesByService[configMapDataServiceName] = filtered
	return resourcesByService
}

func removeSecretDataDuplicates(resourcesByService map[string][]terraformutils.Resource) map[string][]terraformutils.Resource {
	secrets, ok := resourcesByService["secrets"]
	if !ok {
		return resourcesByService
	}
	secretIDs := map[string]struct{}{}
	for _, resource := range secrets {
		if resource.InstanceState != nil {
			secretIDs[resource.InstanceState.ID] = struct{}{}
		}
	}
	if len(secretIDs) == 0 {
		return resourcesByService
	}

	secretData, ok := resourcesByService[secretDataServiceName]
	if !ok {
		return resourcesByService
	}
	filtered := secretData[:0]
	for _, resource := range secretData {
		if resource.InstanceState == nil {
			filtered = append(filtered, resource)
			continue
		}
		if _, duplicate := secretIDs[resource.InstanceState.ID]; duplicate {
			continue
		}
		filtered = append(filtered, resource)
	}
	if len(filtered) == 0 {
		delete(resourcesByService, secretDataServiceName)
		return resourcesByService
	}
	resourcesByService[secretDataServiceName] = filtered
	return resourcesByService
}

func removeEnvDuplicates(resourcesByService map[string][]terraformutils.Resource) map[string][]terraformutils.Resource {
	env, ok := resourcesByService[envServiceName]
	if !ok {
		return resourcesByService
	}

	targetIDs := map[string]struct{}{}
	for serviceName, resources := range resourcesByService {
		if serviceName == envServiceName {
			continue
		}
		for _, resource := range resources {
			for _, targetID := range envTargetIDs(resource) {
				targetIDs[targetID] = struct{}{}
			}
		}
	}
	if len(targetIDs) == 0 {
		return resourcesByService
	}

	filtered := env[:0]
	for _, resource := range env {
		if resource.InstanceState == nil {
			filtered = append(filtered, resource)
			continue
		}
		if _, duplicate := targetIDs[resource.InstanceState.ID]; duplicate {
			continue
		}
		filtered = append(filtered, resource)
	}
	if len(filtered) == 0 {
		delete(resourcesByService, envServiceName)
		return resourcesByService
	}
	resourcesByService[envServiceName] = filtered
	return resourcesByService
}

func removeMetadataPatchDuplicates(resourcesByService map[string][]terraformutils.Resource) map[string][]terraformutils.Resource {
	targetIDs := map[string]struct{}{}
	targetObjectKeys := map[string]struct{}{}
	for serviceName, resources := range resourcesByService {
		if serviceName == labelsServiceName || serviceName == annotationsServiceName {
			continue
		}
		for _, resource := range resources {
			for _, targetID := range metadataPatchTargetIDs(resource) {
				targetIDs[targetID] = struct{}{}
			}
			for _, targetKey := range metadataPatchFallbackTargetKeys(resource) {
				targetObjectKeys[targetKey] = struct{}{}
			}
		}
	}
	if len(targetIDs) == 0 && len(targetObjectKeys) == 0 {
		return resourcesByService
	}
	ambiguousObjectKeys := metadataPatchAmbiguousObjectKeys(resourcesByService)

	for _, serviceName := range []string{labelsServiceName, annotationsServiceName} {
		resources, ok := resourcesByService[serviceName]
		if !ok {
			continue
		}
		filtered := resources[:0]
		for _, resource := range resources {
			if resource.InstanceState == nil {
				filtered = append(filtered, resource)
				continue
			}
			if _, duplicate := targetIDs[resource.InstanceState.ID]; duplicate {
				continue
			}
			if targetKey, _, ok := metadataPatchObjectKeyAndAPIVersionFromID(resource.InstanceState.ID); ok {
				if _, ambiguous := ambiguousObjectKeys[targetKey]; ambiguous {
					filtered = append(filtered, resource)
					continue
				}
				if _, duplicate := targetObjectKeys[targetKey]; duplicate {
					continue
				}
			}
			filtered = append(filtered, resource)
		}
		if len(filtered) == 0 {
			delete(resourcesByService, serviceName)
			continue
		}
		resourcesByService[serviceName] = filtered
	}
	return resourcesByService
}

func metadataPatchAmbiguousObjectKeys(resourcesByService map[string][]terraformutils.Resource) map[string]struct{} {
	apiVersionsByObjectKey := map[string]map[string]struct{}{}
	for _, serviceName := range []string{labelsServiceName, annotationsServiceName} {
		for _, resource := range resourcesByService[serviceName] {
			if resource.InstanceState == nil {
				continue
			}
			objectKey, apiVersion, ok := metadataPatchObjectKeyAndAPIVersionFromID(resource.InstanceState.ID)
			if !ok {
				continue
			}
			if _, ok := apiVersionsByObjectKey[objectKey]; !ok {
				apiVersionsByObjectKey[objectKey] = map[string]struct{}{}
			}
			apiVersionsByObjectKey[objectKey][apiVersion] = struct{}{}
		}
	}

	ambiguousObjectKeys := map[string]struct{}{}
	for objectKey, apiVersions := range apiVersionsByObjectKey {
		if len(apiVersions) > 1 {
			ambiguousObjectKeys[objectKey] = struct{}{}
		}
	}
	return ambiguousObjectKeys
}

func isDefaultServiceAccountDuplicate(resource terraformutils.Resource, defaultServiceAccountIDs map[string]struct{}) bool {
	if resource.InstanceInfo == nil || resource.InstanceState == nil {
		return false
	}
	if resource.InstanceInfo.Type != "kubernetes_service_account" && resource.InstanceInfo.Type != "kubernetes_service_account_v1" {
		return false
	}
	_, ok := defaultServiceAccountIDs[resource.InstanceState.ID]
	return ok
}

func resolveCluster() (*cluster.Session, error) {
	flag := func(name string) string { return os.Getenv("KUBECTL_PLUGINS_GLOBAL_FLAG_" + name) }
	var overrides clientcmd.ConfigOverrides
	overrides.CurrentContext = flag("CONTEXT")
	overrides.Context.Namespace = flag("NAMESPACE")
	overrides.ClusterInfo.Server = flag("SERVER")
	overrides.ClusterInfo.CertificateAuthority = flag("CERTIFICATE_AUTHORITY")
	overrides.AuthInfo.ClientCertificate = flag("CLIENT_CERTIFICATE")
	overrides.AuthInfo.ClientKey = flag("CLIENT_KEY")
	overrides.AuthInfo.Token = flag("TOKEN")
	overrides.AuthInfo.Username = flag("USERNAME")
	overrides.AuthInfo.Password = flag("PASSWORD")
	overrides.AuthInfo.Impersonate = flag("AS")
	if groups := flag("AS_GROUP"); groups != "" {
		if err := json.Unmarshal([]byte(groups), &overrides.AuthInfo.ImpersonateGroups); err != nil {
			return nil, fmt.Errorf("invalid --as-group")
		}
	}
	session, err := cluster.Resolve(cmp.Or(flag("CONFIG"), flag("KUBECONFIG")), overrides)
	if err != nil {
		return nil, err
	}
	if timeout := flag("REQUEST_TIMEOUT"); timeout != "" {
		session.Config.Timeout, err = time.ParseDuration(timeout)
		if err != nil {
			return nil, fmt.Errorf("invalid --request-timeout")
		}
	}
	return session, nil
}
