// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const (
	neptuneClusterResourceType               = "aws_neptune_cluster"
	neptuneClusterEndpointResourceType       = "aws_neptune_cluster_endpoint"
	neptuneClusterInstanceResourceType       = "aws_neptune_cluster_instance"
	neptuneClusterParameterGroupResourceType = "aws_neptune_cluster_parameter_group"
	neptuneEventSubscriptionResourceType     = "aws_neptune_event_subscription"
	neptuneParameterGroupResourceType        = "aws_neptune_parameter_group"
	neptuneSubnetGroupResourceType           = "aws_neptune_subnet_group"
	neptuneClusterEndpointIDSeparator        = ":"
	neptuneEngine                            = "neptune"
)

var neptuneAllowEmptyValues = []string{"tags."}

type NeptuneGenerator struct {
	AWSService
}

type neptuneResourceLoader struct {
	serviceName string
	load        func() error
}

func (g *NeptuneGenerator) InitResources() error {
	config, err := g.generateConfig()
	if err != nil {
		return err
	}
	svc := (*rdsSDKReader)(rds.NewFromConfig(config))

	// Endpoints, subnet groups and event subscriptions do not say which engine they belong to.
	clusters := sync.OnceValues(func() ([]rdstypes.DBCluster, error) { return engineClusters(svc, neptuneEngine) })
	withClusters := func(load func([]rdstypes.DBCluster) error) func() error {
		return func() error {
			owned, err := clusters()
			if err != nil {
				return err
			}
			return load(owned)
		}
	}

	loaders := []neptuneResourceLoader{
		{serviceName: "neptune_cluster", load: withClusters(func(owned []rdstypes.DBCluster) error {
			g.addClusters(owned)
			return nil
		})},
		{serviceName: "neptune_cluster_instance", load: func() error { return g.loadClusterInstances(svc) }},
		{serviceName: "neptune_cluster_endpoint", load: withClusters(func(owned []rdstypes.DBCluster) error { return g.loadClusterEndpoints(svc, owned) })},
		{serviceName: "neptune_cluster_parameter_group", load: func() error { return g.loadClusterParameterGroups(svc) }},
		{serviceName: "neptune_parameter_group", load: func() error { return g.loadParameterGroups(svc) }},
		{serviceName: "neptune_subnet_group", load: withClusters(func(owned []rdstypes.DBCluster) error {
			return g.loadSubnetGroups(svc, newEngineOwner(owned...))
		})},
		{serviceName: "neptune_event_subscription", load: withClusters(func(owned []rdstypes.DBCluster) error {
			return g.loadEventSubscriptions(svc, newEngineOwner(owned...))
		})},
	}
	for _, loader := range loaders {
		if !g.shouldLoadNeptuneResource(loader.serviceName) {
			continue
		}
		if err := loader.load(); err != nil {
			return err
		}
	}
	return nil
}

func (g *NeptuneGenerator) addClusters(clusters []rdstypes.DBCluster) {
	for _, cluster := range clusters {
		g.countUnready(neptuneRuntimeStatusImportable(StringValue(cluster.Status)), neptuneClusterResourceType, StringValue(cluster.DBClusterIdentifier), awsStateReason(StringValue(cluster.Status)))
		if resource, ok := newNeptuneClusterResource(cluster); ok {
			g.Resources = append(g.Resources, resource)
		}
	}
}

func (g *NeptuneGenerator) loadClusterInstances(svc rds.DescribeDBInstancesAPIClient) error {
	p := rds.NewDescribeDBInstancesPaginator(svc, &rds.DescribeDBInstancesInput{Filters: engineFilter(neptuneEngine)})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, instance := range page.DBInstances {
			if StringValue(instance.Engine) != neptuneEngine {
				continue
			}
			g.countUnready(neptuneRuntimeStatusImportable(StringValue(instance.DBInstanceStatus)), neptuneClusterInstanceResourceType, StringValue(instance.DBInstanceIdentifier), awsStateReason(StringValue(instance.DBInstanceStatus)))
			if resource, ok := newNeptuneClusterInstanceResource(instance); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *NeptuneGenerator) loadClusterEndpoints(svc rds.DescribeDBClusterEndpointsAPIClient, clusters []rdstypes.DBCluster) error {
	owned := make(map[string]bool, len(clusters))
	for _, cluster := range clusters {
		owned[StringValue(cluster.DBClusterIdentifier)] = true
	}
	p := rds.NewDescribeDBClusterEndpointsPaginator(svc, &rds.DescribeDBClusterEndpointsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, endpoint := range page.DBClusterEndpoints {
			if !owned[StringValue(endpoint.DBClusterIdentifier)] {
				continue
			}
			g.countUnready(!neptuneCustomClusterEndpoint(endpoint) || neptuneEndpointStatusImportable(StringValue(endpoint.Status)), neptuneClusterEndpointResourceType, neptuneClusterEndpointImportID(StringValue(endpoint.DBClusterIdentifier), StringValue(endpoint.DBClusterEndpointIdentifier)), awsStateReason(StringValue(endpoint.Status)))
			if resource, ok := newNeptuneClusterEndpointResource(endpoint); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *NeptuneGenerator) loadClusterParameterGroups(svc rds.DescribeDBClusterParameterGroupsAPIClient) error {
	p := rds.NewDescribeDBClusterParameterGroupsPaginator(svc, &rds.DescribeDBClusterParameterGroupsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, parameterGroup := range page.DBClusterParameterGroups {
			if !strings.HasPrefix(StringValue(parameterGroup.DBParameterGroupFamily), neptuneEngine) {
				continue
			}
			if resource, ok := newNeptuneClusterParameterGroupResource(parameterGroup); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *NeptuneGenerator) loadParameterGroups(svc rds.DescribeDBParameterGroupsAPIClient) error {
	p := rds.NewDescribeDBParameterGroupsPaginator(svc, &rds.DescribeDBParameterGroupsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, parameterGroup := range page.DBParameterGroups {
			if !strings.HasPrefix(StringValue(parameterGroup.DBParameterGroupFamily), neptuneEngine) {
				continue
			}
			if resource, ok := newNeptuneParameterGroupResource(parameterGroup); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *NeptuneGenerator) loadSubnetGroups(svc rds.DescribeDBSubnetGroupsAPIClient, owner *engineOwner) error {
	p := rds.NewDescribeDBSubnetGroupsPaginator(svc, &rds.DescribeDBSubnetGroupsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, subnetGroup := range page.DBSubnetGroups {
			if name := StringValue(subnetGroup.DBSubnetGroupName); !owner.subnets[name] {
				g.CountSkipped(importreport.ReasonOwnership, neptuneSubnetGroupResourceType, name)
				continue
			}
			if resource, ok := newNeptuneSubnetGroupResource(subnetGroup); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *NeptuneGenerator) loadEventSubscriptions(svc rds.DescribeEventSubscriptionsAPIClient, owner *engineOwner) error {
	p := rds.NewDescribeEventSubscriptionsPaginator(svc, &rds.DescribeEventSubscriptionsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, subscription := range page.EventSubscriptionsList {
			if !owner.ownsSubscription(subscription) {
				g.CountSkipped(importreport.ReasonOwnership, neptuneEventSubscriptionResourceType, StringValue(subscription.CustSubscriptionId))
				continue
			}
			g.countUnready(neptuneEventSubscriptionStatusImportable(StringValue(subscription.Status)), neptuneEventSubscriptionResourceType, StringValue(subscription.CustSubscriptionId), awsStateReason(StringValue(subscription.Status)))
			if resource, ok := newNeptuneEventSubscriptionResource(subscription); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func newNeptuneClusterResource(cluster rdstypes.DBCluster) (terraformutils.Resource, bool) {
	clusterID := StringValue(cluster.DBClusterIdentifier)
	if clusterID == "" || !neptuneRuntimeStatusImportable(StringValue(cluster.Status)) {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		clusterID,
		neptuneResourceName("cluster", clusterID),
		neptuneClusterResourceType,
		"aws",
		map[string]string{"cluster_identifier": clusterID},
		neptuneAllowEmptyValues,
		map[string]interface{}{},
	)
	resource.IgnoreKeys = append(resource.IgnoreKeys, "^cluster_identifier_prefix$")
	return resource, true
}

func newNeptuneClusterInstanceResource(instance rdstypes.DBInstance) (terraformutils.Resource, bool) {
	instanceID := StringValue(instance.DBInstanceIdentifier)
	clusterID := StringValue(instance.DBClusterIdentifier)
	if instanceID == "" || clusterID == "" || !neptuneRuntimeStatusImportable(StringValue(instance.DBInstanceStatus)) {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		instanceID,
		neptuneResourceName("cluster_instance", clusterID, instanceID),
		neptuneClusterInstanceResourceType,
		"aws",
		map[string]string{
			"cluster_identifier": clusterID,
			"identifier":         instanceID,
		},
		neptuneAllowEmptyValues,
		map[string]interface{}{},
	)
	resource.IgnoreKeys = append(resource.IgnoreKeys, "^identifier_prefix$")
	return resource, true
}

func newNeptuneClusterEndpointResource(endpoint rdstypes.DBClusterEndpoint) (terraformutils.Resource, bool) {
	clusterID := StringValue(endpoint.DBClusterIdentifier)
	endpointID := StringValue(endpoint.DBClusterEndpointIdentifier)
	if clusterID == "" || endpointID == "" || !neptuneCustomClusterEndpoint(endpoint) || !neptuneEndpointStatusImportable(StringValue(endpoint.Status)) {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		neptuneClusterEndpointImportID(clusterID, endpointID),
		neptuneResourceName("cluster_endpoint", clusterID, endpointID),
		neptuneClusterEndpointResourceType,
		"aws",
		map[string]string{
			"cluster_endpoint_identifier": endpointID,
			"cluster_identifier":          clusterID,
		},
		neptuneAllowEmptyValues,
		map[string]interface{}{},
	)
	return resource, true
}

func newNeptuneClusterParameterGroupResource(parameterGroup rdstypes.DBClusterParameterGroup) (terraformutils.Resource, bool) {
	name := StringValue(parameterGroup.DBClusterParameterGroupName)
	family := StringValue(parameterGroup.DBParameterGroupFamily)
	if name == "" || family == "" || neptuneDefaultParameterGroup(name) {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		name,
		neptuneResourceName("cluster_parameter_group", name),
		neptuneClusterParameterGroupResourceType,
		"aws",
		map[string]string{
			"family": family,
			"name":   name,
		},
		neptuneAllowEmptyValues,
		map[string]interface{}{},
	)
	resource.IgnoreKeys = append(resource.IgnoreKeys, "^name_prefix$")
	return resource, true
}

func newNeptuneParameterGroupResource(parameterGroup rdstypes.DBParameterGroup) (terraformutils.Resource, bool) {
	name := StringValue(parameterGroup.DBParameterGroupName)
	family := StringValue(parameterGroup.DBParameterGroupFamily)
	if name == "" || family == "" || neptuneDefaultParameterGroup(name) {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		name,
		neptuneResourceName("parameter_group", name),
		neptuneParameterGroupResourceType,
		"aws",
		map[string]string{
			"family": family,
			"name":   name,
		},
		neptuneAllowEmptyValues,
		map[string]interface{}{},
	)
	resource.IgnoreKeys = append(resource.IgnoreKeys, "^name_prefix$")
	return resource, true
}

func newNeptuneSubnetGroupResource(subnetGroup rdstypes.DBSubnetGroup) (terraformutils.Resource, bool) {
	name := StringValue(subnetGroup.DBSubnetGroupName)
	if name == "" || neptuneDefaultSubnetGroup(name) {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		name,
		neptuneResourceName("subnet_group", name),
		neptuneSubnetGroupResourceType,
		"aws",
		map[string]string{"name": name},
		neptuneAllowEmptyValues,
		map[string]interface{}{},
	)
	resource.IgnoreKeys = append(resource.IgnoreKeys, "^name_prefix$")
	return resource, true
}

func newNeptuneEventSubscriptionResource(subscription rdstypes.EventSubscription) (terraformutils.Resource, bool) {
	name := StringValue(subscription.CustSubscriptionId)
	if name == "" || !neptuneEventSubscriptionStatusImportable(StringValue(subscription.Status)) {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewSimpleResource(
		name,
		neptuneResourceName("event_subscription", name),
		neptuneEventSubscriptionResourceType,
		"aws",
		neptuneAllowEmptyValues,
	)
	resource.IgnoreKeys = append(resource.IgnoreKeys, "^name_prefix$")
	return resource, true
}

func (g *NeptuneGenerator) shouldLoadNeptuneResource(serviceNames ...string) bool {
	return selectsAWSResource(g.Filter, []string{"neptune_"}, serviceNames...)
}

func neptuneClusterEndpointImportID(clusterID, endpointID string) string {
	return strings.Join([]string{clusterID, endpointID}, neptuneClusterEndpointIDSeparator)
}

func neptuneRuntimeStatusImportable(status string) bool {
	return strings.EqualFold(status, "available") || strings.EqualFold(status, "stopped")
}

func neptuneEndpointStatusImportable(status string) bool {
	return strings.EqualFold(status, "available")
}

func neptuneEventSubscriptionStatusImportable(status string) bool {
	return strings.EqualFold(status, "active")
}

func neptuneCustomClusterEndpoint(endpoint rdstypes.DBClusterEndpoint) bool {
	return strings.EqualFold(StringValue(endpoint.EndpointType), "CUSTOM")
}

func neptuneDefaultParameterGroup(name string) bool {
	return strings.HasPrefix(strings.ToLower(name), "default.")
}

func neptuneDefaultSubnetGroup(name string) bool {
	return strings.EqualFold(name, "default")
}

func neptuneResourceName(parts ...string) string {
	var cleanParts []string
	for _, part := range parts {
		if part != "" {
			cleanParts = append(cleanParts, part)
		}
	}
	if len(cleanParts) == 0 {
		return "neptune_resource"
	}
	encoded := make([]string, 0, len(cleanParts))
	for _, part := range cleanParts {
		encoded = append(encoded, fmt.Sprintf("%d_%s", len(part), part))
	}
	return strings.Join(encoded, "__")
}

func (g *NeptuneGenerator) PostConvertHook() error {
	return nil
}
