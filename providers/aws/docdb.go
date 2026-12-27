// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const docDBEngine = "docdb"

var docDBAllowEmptyValues = []string{"tags."}

type DocDBGenerator struct {
	AWSService
}

type docDBOptionalResourceLoader struct {
	name  string
	load  func() error
	types []string
}

func (g *DocDBGenerator) loadOptionalResources(loaders []docDBOptionalResourceLoader) error {
	for _, loader := range loaders {
		if err := g.loadOptional("DocDB "+loader.name, loader.load, loader.types...); err != nil {
			return err
		}
	}
	return nil
}

func (g *DocDBGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*rdsSDKReader)(rds.NewFromConfig(config))

	clusters, err := engineClusters(svc, docDBEngine)
	if err != nil {
		return err
	}
	g.addClusters(clusters)
	owner := newEngineOwner(clusters...)

	if err := g.getSubnetGroups(svc, owner.subnets); err != nil {
		return err
	}

	if err := g.getParameterGroups(svc); err != nil {
		return err
	}

	if err := g.loadOptionalResources([]docDBOptionalResourceLoader{
		{name: "event subscriptions", types: []string{"aws_docdb_event_subscription"}, load: func() error { return g.getEventSubscriptions(svc, owner) }},
	}); err != nil {
		return err
	}

	return nil
}

func (g *DocDBGenerator) addClusters(clusters []rdstypes.DBCluster) {
	for _, cluster := range clusters {
		resourceName := StringValue(cluster.DBClusterIdentifier)

		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
			resourceName,
			resourceName,
			"aws_docdb_cluster",
			"aws",
			docDBAllowEmptyValues))

		for _, member := range cluster.DBClusterMembers {
			instanceName := StringValue(member.DBInstanceIdentifier)
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				instanceName,
				instanceName,
				"aws_docdb_cluster_instance",
				"aws",
				docDBAllowEmptyValues))
		}
	}
}

func (g *DocDBGenerator) getSubnetGroups(svc *rdsSDKReader, used map[string]bool) error {
	subnetGroupPaginator := rds.NewDescribeDBSubnetGroupsPaginator(svc, &rds.DescribeDBSubnetGroupsInput{})

	for subnetGroupPaginator.HasMorePages() {
		page, err := subnetGroupPaginator.NextPage(context.TODO())
		if err != nil {
			return err
		}

		for _, subnetGroup := range page.DBSubnetGroups {
			resourceName := StringValue(subnetGroup.DBSubnetGroupName)
			if !used[resourceName] {
				g.CountSkipped(importreport.ReasonOwnership, "aws_docdb_subnet_group", resourceName)
				continue
			}

			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				resourceName,
				resourceName,
				"aws_docdb_subnet_group",
				"aws",
				docDBAllowEmptyValues))
		}
	}

	return nil
}

func (g *DocDBGenerator) getParameterGroups(svc *rdsSDKReader) error {
	parameterGroupPaginator := rds.NewDescribeDBClusterParameterGroupsPaginator(svc, &rds.DescribeDBClusterParameterGroupsInput{})

	for parameterGroupPaginator.HasMorePages() {
		page, err := parameterGroupPaginator.NextPage(context.TODO())
		if err != nil {
			return err
		}

		for _, parameterGroup := range page.DBClusterParameterGroups {
			resourceName := StringValue(parameterGroup.DBClusterParameterGroupName)
			if !strings.HasPrefix(StringValue(parameterGroup.DBParameterGroupFamily), docDBEngine) {
				continue
			}

			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				resourceName,
				resourceName,
				"aws_docdb_cluster_parameter_group",
				"aws",
				docDBAllowEmptyValues))
		}
	}

	return nil
}

func (g *DocDBGenerator) getEventSubscriptions(svc rds.DescribeEventSubscriptionsAPIClient, owner *engineOwner) error {
	p := rds.NewDescribeEventSubscriptionsPaginator(svc, &rds.DescribeEventSubscriptionsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, subscription := range page.EventSubscriptionsList {
			if !owner.ownsSubscription(subscription) {
				g.CountSkipped(importreport.ReasonOwnership, "aws_docdb_event_subscription", StringValue(subscription.CustSubscriptionId))
				continue
			}
			g.countUnready(docDBEventSubscriptionStatusImportable(StringValue(subscription.Status)), "aws_docdb_event_subscription", StringValue(subscription.CustSubscriptionId), awsStateReason(StringValue(subscription.Status)))
			if resource, ok := newDocDBEventSubscriptionResource(subscription); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func newDocDBEventSubscriptionResource(subscription rdstypes.EventSubscription) (terraformutils.Resource, bool) {
	name := StringValue(subscription.CustSubscriptionId)
	if name == "" || !docDBEventSubscriptionStatusImportable(StringValue(subscription.Status)) {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewSimpleResource(
		name,
		docDBResourceName("event_subscription", name),
		"aws_docdb_event_subscription",
		"aws",
		docDBAllowEmptyValues,
	)
	resource.IgnoreKeys = append(resource.IgnoreKeys, "^name_prefix$")
	return resource, true
}

func docDBEventSubscriptionStatusImportable(status string) bool {
	return strings.EqualFold(status, "active")
}

func docDBResourceName(parts ...string) string {
	var cleanParts []string
	for _, part := range parts {
		if part != "" {
			cleanParts = append(cleanParts, part)
		}
	}
	if len(cleanParts) == 0 {
		return "docdb_resource"
	}
	return strings.Join(cleanParts, "_")
}

// PostConvertHook for add policy json as heredoc
func (g *DocDBGenerator) PostConvertHook() error {
	return nil
}
