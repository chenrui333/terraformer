// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

var ecsAllowEmptyValues = []string{"tags."}

type EcsGenerator struct {
	AWSService
}

type ecsClusterReference struct {
	arn  string
	name string
}

type ecsServiceReference struct {
	name        string
	arn         string
	clusterARN  string
	clusterName string
}

func ecsCapacityProviderImportable(provider ecstypes.CapacityProvider) bool {
	if provider.Status != ecstypes.CapacityProviderStatusActive {
		return false
	}
	switch provider.UpdateStatus {
	case "", ecstypes.CapacityProviderUpdateStatusCreateComplete, ecstypes.CapacityProviderUpdateStatusUpdateComplete:
		return provider.AutoScalingGroupProvider != nil || provider.ManagedInstancesProvider != nil
	}
	return false
}

func (g *EcsGenerator) InitResources() error {
	// A failed child read must not expose a partial replacement inventory.
	discovery := &EcsGenerator{AWSService: g.AWSService}
	discovery.Resources = nil
	if err := discovery.loadECS(); err != nil {
		return err
	}
	g.Resources = discovery.Resources
	return nil
}

func (g *EcsGenerator) loadECS() error {
	config, err := g.generateConfig()
	if err != nil {
		return err
	}
	svc := (*ecsSDKReader)(ecs.NewFromConfig(config))

	// Every service receives the full filter list. Only ECS selectors can
	// narrow the set of ECS resource types discovered in a multi-service run.
	typedECS := slices.ContainsFunc(g.Filter, func(filter terraformutils.ResourceFilter) bool {
		return strings.HasPrefix(normalizeAWSFilterServiceName(filter.ServiceName), "ecs_")
	})
	load := func(types ...string) bool {
		return !typedECS || shouldLoadAWSResourceForTypedFilters(g.Filter, types...)
	}
	daemonIDs := awsTypedIDFilterValues(g.Filter, "ecs_daemon")
	if len(daemonIDs) == 0 {
		daemonIDs = awsTypedFilterValues(g.Filter, "ecs_daemon", "arn")
	}
	daemonNames := awsTypedFilterValues(g.Filter, "ecs_daemon", "name")
	daemonClusters := awsTypedFilterValues(g.Filter, "ecs_daemon", "cluster_arn")
	var clusters []ecsClusterReference
	if load("ecs_cluster", "ecs_cluster_capacity_providers", "ecs_capacity_provider", "ecs_service", "ecs_task_set") ||
		(load("ecs_daemon") && len(daemonIDs) == 0) {
		clusters, err = g.listECSClusters(svc, load("ecs_cluster"))
		if err != nil {
			return err
		}
	}
	if load("ecs_service", "ecs_task_set") {
		if err := g.addECSServices(svc, clusters, load("ecs_service"), load("ecs_task_set")); err != nil {
			return err
		}
	}
	if load("ecs_capacity_provider") {
		if err := g.addCapacityProviders(svc, clusters); err != nil {
			return fmt.Errorf("describe ECS capacity providers: %w", err)
		}
	}
	if load("ecs_cluster_capacity_providers") {
		if err := g.addClusterCapacityProviders(svc, clusters); err != nil {
			return fmt.Errorf("describe ECS cluster capacity providers: %w", err)
		}
	}
	if len(daemonIDs) > 0 {
		account, err := g.getAccountNumber(config)
		if err != nil {
			return err
		}
		for id := range daemonIDs {
			if !awsIDFilterAllows(daemonNames, arnLastSegment(id, "/")) {
				continue
			}
			if err := g.addECSFilteredDaemon(svc, id, config.Region, StringValue(account), daemonClusters); err != nil {
				return err
			}
		}
	} else if load("ecs_daemon") {
		for _, cluster := range clusters {
			if !awsIDFilterAllows(daemonClusters, cluster.arn) {
				continue
			}
			if err := g.addECSDaemons(svc, cluster, daemonNames); err != nil {
				return fmt.Errorf("discover ECS daemons for cluster %s: %w", cluster.name, err)
			}
		}
	}
	if load("ecs_task_definition") {
		return g.addECSTaskDefinitions(svc)
	}
	return nil
}

func (g *EcsGenerator) listECSClusters(svc *ecsSDKReader, emit bool) ([]ecsClusterReference, error) {
	var clusters []ecsClusterReference
	seen := awsPageTokens{}
	p := ecs.NewListClustersPaginator(svc, &ecs.ListClustersInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return nil, fmt.Errorf("list ECS clusters: %w", err)
		}
		if err := seen.check("ListClusters", page.NextToken, false); err != nil {
			return nil, err
		}
		for _, id := range page.ClusterArns {
			name := arnLastSegment(id, "/")
			clusters = append(clusters, ecsClusterReference{arn: id, name: name})
			if emit {
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource(id, name, "aws_ecs_cluster", "aws", ecsAllowEmptyValues))
			}
		}
	}
	return clusters, nil
}

func ecsServiceIDClusters(ids map[string]bool) map[string]bool {
	clusters := make(map[string]bool, len(ids))
	for id := range ids {
		_, path, _ := strings.Cut(id, ":service/")
		cluster, _, ok := strings.Cut(path, "/")
		if !ok {
			// Short-format service ARNs don't identify a cluster.
			return nil
		}
		clusters[cluster] = true
	}
	return clusters
}

func (g *EcsGenerator) addECSServices(svc *ecsSDKReader, clusters []ecsClusterReference, emit, taskSets bool) error {
	ids := awsTypedIDFilterValues(g.Filter, "ecs_service")
	idClusters := ecsServiceIDClusters(ids)
	serviceClusters := awsTypedFilterValues(g.Filter, "ecs_service", "cluster")
	serviceNames := awsTypedFilterValues(g.Filter, "ecs_service", "name")
	taskClusters := awsTypedFilterValues(g.Filter, "ecs_task_set", "cluster")
	taskServices := awsTypedFilterValues(g.Filter, "ecs_task_set", "service")
	// Keep each task set's service and cluster paired across multi-ID filters.
	taskParents := map[string]map[string]bool{}
	for id := range awsTypedIDFilterValues(g.Filter, "ecs_task_set") {
		_, parent, _ := strings.Cut(id, ",")
		service, cluster, _ := strings.Cut(parent, ",")
		if taskParents[cluster] == nil {
			taskParents[cluster] = map[string]bool{}
		}
		taskParents[cluster][service] = true
	}
	var services []ecsServiceReference
	for _, cluster := range clusters {
		listServices := emit && awsIDFilterAllows(serviceClusters, cluster.name) && awsIDFilterAllows(idClusters, cluster.name)
		listTasks := taskSets && awsIDFilterAllows(taskClusters, cluster.name) && (len(taskParents) == 0 || taskParents[cluster.name] != nil)
		if !listServices && !listTasks {
			continue
		}
		seen := awsPageTokens{}
		p := ecs.NewListServicesPaginator(svc, &ecs.ListServicesInput{Cluster: &cluster.arn})
		for p.HasMorePages() {
			page, err := p.NextPage(context.TODO())
			if ecsClusterNotFound(err) {
				break
			}
			if err != nil {
				return fmt.Errorf("list ECS services for cluster %s: %w", cluster.name, err)
			}
			if err := seen.check("ListServices", page.NextToken, false); err != nil {
				return err
			}
			for _, id := range page.ServiceArns {
				name := arnLastSegment(id, "/")
				selected := listServices && awsIDFilterAllows(ids, id) && awsIDFilterAllows(serviceNames, name)
				loadTasks := listTasks && awsIDFilterAllows(taskServices, name) && awsIDFilterAllows(taskParents[cluster.name], name)
				if !selected && !loadTasks {
					continue
				}
				output, err := svc.DescribeServices(context.TODO(), &ecs.DescribeServicesInput{
					Cluster: &cluster.arn, Services: []string{name},
				})
				var details ecstypes.Service
				if err == nil {
					details, err = ecsServiceDetails(output, name)
				}
				if err != nil {
					if ecsTaskSetScopeNotFound(err) {
						continue
					}
					return fmt.Errorf("describe ECS service %s/%s: %w", cluster.name, name, err)
				}
				if (details.ClusterArn != nil && *details.ClusterArn != cluster.arn) ||
					(details.ServiceArn != nil && *details.ServiceArn != id) ||
					(details.ServiceName != nil && *details.ServiceName != name) {
					return fmt.Errorf("ECS described a different service for %s/%s", cluster.name, name)
				}
				g.countUnready(!selected || StringValue(details.Status) == "ACTIVE", "aws_ecs_service", id, awsStateReason(StringValue(details.Status)))
				if StringValue(details.Status) != "ACTIVE" {
					continue
				}
				// ECS and CodeDeploy own the task sets of their deployments.
				if loadTasks && details.DeploymentController != nil && details.DeploymentController.Type == ecstypes.DeploymentControllerTypeExternal {
					services = append(services, ecsServiceReference{name: name, arn: id, clusterARN: cluster.arn, clusterName: cluster.name})
				}
				if selected {
					g.Resources = append(g.Resources, terraformutils.NewResource(
						id, ecsResourceName(cluster.name, name), "aws_ecs_service", "aws",
						map[string]string{
							"wait_for_steady_state": "false",
							"task_definition":       StringValue(details.TaskDefinition),
							"cluster":               cluster.name,
							"name":                  name,
							"id":                    id,
						}, ecsAllowEmptyValues, nil))
				}
			}
		}
	}
	return g.addTaskSets(svc, services)
}

func (g *EcsGenerator) addECSTaskDefinitions(svc *ecsSDKReader) error {
	type definition struct {
		arn      string
		revision int
	}
	latest := map[string]definition{}
	seen := awsPageTokens{}
	p := ecs.NewListTaskDefinitionsPaginator(svc, &ecs.ListTaskDefinitionsInput{Status: ecstypes.TaskDefinitionStatusActive})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return fmt.Errorf("list ECS task definitions: %w", err)
		}
		if err := seen.check("ListTaskDefinitions", page.NextToken, false); err != nil {
			return err
		}
		for _, id := range page.TaskDefinitionArns {
			key, revision, err := ecsTaskDefinitionRevision(id)
			if err != nil {
				return err
			}
			if revision > latest[key].revision {
				latest[key] = definition{id, revision}
			}
		}
	}
	for key, def := range latest {
		// The provider reads by ARN and sets the state ID to the family.
		g.Resources = append(g.Resources, terraformutils.NewResource(
			def.arn, key, "aws_ecs_task_definition", "aws",
			map[string]string{"arn": def.arn, "family": arnLastSegment(key, "/")}, nil, nil))
	}
	return nil
}

func ecsTaskDefinitionRevision(taskDefinitionArn string) (string, int, error) {
	arnParts := strings.Split(taskDefinitionArn, ":")
	if len(arnParts) < 2 {
		return "", 0, fmt.Errorf("parse ecs task definition %q: missing revision", taskDefinitionArn)
	}
	definitionWithFamily := arnParts[len(arnParts)-2]
	revisionValue := arnParts[len(arnParts)-1]
	if definitionWithFamily == "" || revisionValue == "" {
		return "", 0, fmt.Errorf("parse ecs task definition %q: missing family or revision", taskDefinitionArn)
	}
	if arnLastSegment(definitionWithFamily, "/") == "" {
		return "", 0, fmt.Errorf("parse ecs task definition %q: missing family", taskDefinitionArn)
	}
	revision, err := strconv.Atoi(revisionValue)
	if err != nil {
		return "", 0, fmt.Errorf("parse ecs task definition revision for %q: %w", taskDefinitionArn, err)
	}
	if revision <= 0 {
		return "", 0, fmt.Errorf("parse ecs task definition %q: revision must be positive", taskDefinitionArn)
	}
	return definitionWithFamily, revision, nil
}

func ecsServiceDetails(output *ecs.DescribeServicesOutput, serviceName string) (ecstypes.Service, error) {
	if output == nil {
		return ecstypes.Service{}, errors.New("empty describe services response")
	}
	if len(output.Services) > 0 {
		return output.Services[0], nil
	}
	for _, failure := range output.Failures {
		if StringValue(failure.Arn) == serviceName || arnLastSegment(StringValue(failure.Arn), "/") == serviceName {
			if StringValue(failure.Reason) == "MISSING" {
				return ecstypes.Service{}, &ecstypes.ServiceNotFoundException{Message: failure.Reason}
			}
			return ecstypes.Service{}, fmt.Errorf("service %s was not described: %s", serviceName, StringValue(failure.Reason))
		}
	}
	return ecstypes.Service{}, fmt.Errorf("service %s was not described", serviceName)
}

func (g *EcsGenerator) addCapacityProviders(svc *ecsSDKReader, clusters []ecsClusterReference) error {
	seen := map[string]struct{}{}
	if err := g.addCapacityProvidersForCluster(svc, nil, seen); err != nil {
		return err
	}
	for _, cluster := range clusters {
		clusterID := ecsCapacityProviderClusterID(cluster)
		if clusterID == "" {
			continue
		}
		if err := g.addCapacityProvidersForCluster(svc, &clusterID, seen); err != nil {
			if ecsClusterNotFound(err) {
				continue
			}
			return err
		}
	}
	return nil
}

func (g *EcsGenerator) addCapacityProvidersForCluster(svc *ecsSDKReader, cluster *string, seen map[string]struct{}) error {
	tokens := awsPageTokens{}
	var nextToken *string
	for {
		input := &ecs.DescribeCapacityProvidersInput{
			NextToken: nextToken,
		}
		if cluster != nil {
			input.Cluster = cluster
		}
		output, err := svc.DescribeCapacityProviders(context.TODO(), input)
		if err != nil {
			return err
		}
		if err := tokens.check("DescribeCapacityProviders", output.NextToken, false); err != nil {
			return err
		}
		if err := ecsCheckFailures(output.Failures); err != nil {
			return err
		}
		for _, capacityProvider := range output.CapacityProviders {
			// The list of a cluster repeats providers of the account.
			capacityProviderARN := StringValue(capacityProvider.CapacityProviderArn)
			if _, ok := seen[capacityProviderARN]; ok {
				continue
			}
			seen[capacityProviderARN] = struct{}{}
			if capacityProvider.AutoScalingGroupProvider != nil || capacityProvider.ManagedInstancesProvider != nil {
				state := string(capacityProvider.Status)
				if capacityProvider.Status == ecstypes.CapacityProviderStatusActive {
					state = string(capacityProvider.UpdateStatus)
				}
				g.countUnready(ecsCapacityProviderImportable(capacityProvider), "aws_ecs_capacity_provider", capacityProviderARN, awsStateReason(state))
			}
			if !ecsCapacityProviderImportable(capacityProvider) {
				continue
			}
			capacityProviderName := StringValue(capacityProvider.Name)
			if capacityProviderARN == "" || capacityProviderName == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				capacityProviderARN,
				capacityProviderName,
				"aws_ecs_capacity_provider",
				"aws",
				map[string]string{
					"name": capacityProviderName,
				},
				ecsAllowEmptyValues,
				map[string]interface{}{},
			))
		}
		nextToken = output.NextToken
		if !awsHasMorePages(nextToken) {
			break
		}
	}
	return nil
}

func ecsCapacityProviderClusterID(cluster ecsClusterReference) string {
	if cluster.name != "" {
		return cluster.name
	}
	return cluster.arn
}

func (g *EcsGenerator) addClusterCapacityProviders(svc *ecsSDKReader, clusters []ecsClusterReference) error {
	for _, cluster := range clusters {
		output, err := svc.DescribeClusters(context.TODO(), &ecs.DescribeClustersInput{
			Clusters: []string{cluster.arn},
		})
		if err != nil {
			if ecsClusterNotFound(err) {
				continue
			}
			return err
		}
		if err := ecsCheckFailures(output.Failures); err != nil {
			return err
		}
		for _, describedCluster := range output.Clusters {
			g.countUnready(StringValue(describedCluster.Status) == "ACTIVE", "aws_ecs_cluster_capacity_providers", cluster.name, awsStateReason(StringValue(describedCluster.Status)))
			if StringValue(describedCluster.Status) != "ACTIVE" {
				continue
			}
			clusterName := StringValue(describedCluster.ClusterName)
			if clusterName == "" {
				clusterName = cluster.name
			}
			if clusterName == "" || (len(describedCluster.CapacityProviders) == 0 && len(describedCluster.DefaultCapacityProviderStrategy) == 0) {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				clusterName,
				clusterName,
				"aws_ecs_cluster_capacity_providers",
				"aws",
				map[string]string{
					"cluster_name": clusterName,
				},
				ecsAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func (g *EcsGenerator) addTaskSets(svc *ecsSDKReader, services []ecsServiceReference) error {
	for _, service := range services {
		//listcheck:allow error only services with an external deployment controller have task sets
		output, err := svc.DescribeTaskSets(context.TODO(), &ecs.DescribeTaskSetsInput{
			Cluster: &service.clusterARN,
			Include: []ecstypes.TaskSetField{ecstypes.TaskSetFieldTags},
			Service: &service.name,
		})
		if err != nil {
			if ecsTaskSetDiscoverySkipError(err) {
				continue
			}
			return err
		}
		if err := ecsCheckFailures(output.Failures); err != nil {
			return err
		}
		for _, taskSet := range output.TaskSets {
			if (taskSet.ClusterArn != nil && *taskSet.ClusterArn != service.clusterARN) ||
				(taskSet.ServiceArn != nil && *taskSet.ServiceArn != service.arn) {
				return fmt.Errorf("ECS returned a task set outside %s/%s", service.clusterName, service.name)
			}
			taskSetID := StringValue(taskSet.Id)
			status := StringValue(taskSet.Status)
			g.countUnready(taskSetID == "" || ((status == "PRIMARY" || status == "ACTIVE") && taskSet.StabilityStatus == ecstypes.StabilityStatusSteadyState), "aws_ecs_task_set", ecsTaskSetImportID(taskSetID, service.name, service.clusterName), awsStateReason(status))
			if taskSetID == "" || StringValue(taskSet.TaskDefinition) == "" ||
				(status != "PRIMARY" && status != "ACTIVE") || taskSet.StabilityStatus != ecstypes.StabilityStatusSteadyState {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				ecsTaskSetImportID(taskSetID, service.name, service.clusterName),
				ecsResourceName(service.clusterName, service.name, taskSetID),
				"aws_ecs_task_set",
				"aws",
				map[string]string{
					"cluster":                   service.clusterName,
					"service":                   service.name,
					"task_definition":           *taskSet.TaskDefinition,
					"wait_until_stable_timeout": "10m",
					"wait_until_stable":         "false",
				},
				ecsAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func (g *EcsGenerator) PostConvertHook() error {
	terraformutils.EscapeResourceLiterals(g.Resources)
	// Resolve only retained parents, and only the exact task definition
	// revision. A service may deliberately run an older revision of a family.
	type serviceKey struct{ cluster, name string }
	services := map[serviceKey]string{}
	definitions := map[string]string{}
	for _, r := range g.Resources {
		attrs := r.InstanceState.Attributes
		switch r.InstanceInfo.Type {
		case "aws_ecs_service":
			services[serviceKey{attrs["cluster"], attrs["name"]}] = r.ResourceName
		case "aws_ecs_task_definition":
			if arn := attrs["arn"]; arn != "" {
				definitions[arn] = r.ResourceName
			}
		}
	}
	for i := range g.Resources {
		r := &g.Resources[i]
		delete(r.Item, "tags_all")
		attrs := r.InstanceState.Attributes
		switch r.InstanceInfo.Type {
		case "aws_ecs_task_set":
			if name := services[serviceKey{attrs["cluster"], attrs["service"]}]; name != "" {
				r.Item["service"] = "${aws_ecs_service." + name + ".name}"
			}
			fallthrough
		case "aws_ecs_service":
			if name := definitions[attrs["task_definition"]]; name != "" {
				r.Item["task_definition"] = "${aws_ecs_task_definition." + name + ".arn}"
			}
			if _, ok := r.Item["capacity_provider_strategy"]; ok {
				delete(r.Item, "launch_type")
			}
			if r.InstanceInfo.Type == "aws_ecs_task_set" {
				continue
			}
			if r.InstanceState.Attributes["propagate_tags"] == "NONE" {
				delete(r.Item, "propagate_tags")
			}
			delete(r.Item, "iam_role")
		case "aws_ecs_capacity_provider":
			removeECSUnlimitedRanges(r.Item)
			continue
		case "aws_ecs_daemon":
		default:
			continue
		}
		if err := normalizeAWSResourceTimeouts(r); err != nil {
			return fmt.Errorf("normalize %s timeouts: %w", r.InstanceInfo.Type, err)
		}
	}
	return nil
}

// The provider reads an omitted limit as zero, but these ranges start at one.
// Zero is a real limit for other ranges, such as the number of accelerators.
func removeECSUnlimitedRanges(item map[string]any) {
	for _, path := range []string{"managed_instances_provider", "instance_launch_template", "instance_requirements"} {
		blocks, _ := item[path].([]any)
		if len(blocks) == 0 {
			return
		}
		item, _ = blocks[0].(map[string]any)
	}
	for _, name := range []string{"vcpu_count", "memory_mib", "network_interface_count"} {
		blocks, _ := item[name].([]any)
		for _, block := range blocks {
			limits, _ := block.(map[string]any)
			maps.DeleteFunc(limits, func(_ string, limit any) bool { return limit == "0" })
		}
	}
}

func ecsTaskSetImportID(taskSetID, service, cluster string) string {
	return strings.Join([]string{taskSetID, service, cluster}, ",")
}

func ecsResourceName(parts ...string) string {
	for _, part := range parts {
		if strings.Contains(part, "_") {
			// Keep existing addresses for unambiguous names.
			return "__" + awsResourceNameWithLengths(parts...)
		}
	}
	return strings.Join(parts, "_")
}

func ecsCheckFailures(failures []ecstypes.Failure) error {
	for _, failure := range failures {
		if StringValue(failure.Reason) != "MISSING" {
			return fmt.Errorf("ECS could not describe %s: %s", StringValue(failure.Arn), StringValue(failure.Reason))
		}
	}
	return nil
}

func ecsClusterNotFound(err error) bool {
	var notFound *ecstypes.ClusterNotFoundException
	return errors.As(err, &notFound)
}

func ecsTaskSetScopeNotFound(err error) bool {
	var clusterNotFound *ecstypes.ClusterNotFoundException
	if errors.As(err, &clusterNotFound) {
		return true
	}
	var serviceNotFound *ecstypes.ServiceNotFoundException
	if errors.As(err, &serviceNotFound) {
		return true
	}
	var taskSetNotFound *ecstypes.TaskSetNotFoundException
	return errors.As(err, &taskSetNotFound)
}

func ecsTaskSetUnsupported(err error) bool {
	var unsupportedFeature *ecstypes.UnsupportedFeatureException
	return errors.As(err, &unsupportedFeature)
}

func ecsTaskSetDiscoverySkipError(err error) bool {
	return ecsTaskSetScopeNotFound(err) || ecsTaskSetUnsupported(err)
}
