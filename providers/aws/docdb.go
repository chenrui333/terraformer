// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/docdb"
	docdbtypes "github.com/aws/aws-sdk-go-v2/service/docdb/types"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/terraformutils"
)

var docDBAllowEmptyValues = []string{"tags."}

var errDocDBOptionalResourceUnavailable = errors.New("docdb optional resource unavailable")

type DocDBGenerator struct {
	AWSService
}

type docDBOptionalResourceLoader struct {
	name string
	load func() error
}

func (g *DocDBGenerator) loadOptionalResources(loaders []docDBOptionalResourceLoader) error {
	for _, loader := range loaders {
		if err := loader.load(); err != nil {
			if docDBOptionalResourceUnavailable(err) {
				log.Printf("Skipping DocDB %s: %v", loader.name, err)
				continue
			}
			return fmt.Errorf("load docdb %s: %w", loader.name, err)
		}
	}
	return nil
}

func docDBOptionalResourceUnavailable(err error) bool {
	if errors.Is(err, errDocDBOptionalResourceUnavailable) {
		return true
	}
	var subscriptionNotFound *docdbtypes.SubscriptionNotFoundFault
	if errors.As(err, &subscriptionNotFound) {
		return true
	}
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	switch strings.ToLower(apiErr.ErrorCode()) {
	case "accessdenied", "accessdeniedexception",
		"authorizationerror", "authorizationerrorexception",
		"invalidaction",
		"subscriptionnotfound",
		"unauthorizedoperation", "unauthorizedexception",
		"unknownoperationexception",
		"unsupportedoperation", "unsupportedoperationexception":
		return true
	}
	return false
}

func (g *DocDBGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*docdbSDKReader)(docdb.NewFromConfig(config))

	if err := g.getClusters(svc); err != nil {
		return err
	}

	if err := g.getSubnetGroups(svc); err != nil {
		return err
	}

	if err := g.getParameterGroups(svc); err != nil {
		return err
	}

	if err := g.loadOptionalResources([]docDBOptionalResourceLoader{
		{name: "event subscriptions", load: func() error { return g.getEventSubscriptions(svc) }},
	}); err != nil {
		return err
	}

	return nil
}

func (g *DocDBGenerator) getClusters(svc *docdbSDKReader) error {
	clusterPaginator := docdb.NewDescribeDBClustersPaginator(svc, &docdb.DescribeDBClustersInput{})
	for clusterPaginator.HasMorePages() {
		page, err := clusterPaginator.NextPage(context.TODO())
		if err != nil {
			return err
		}

		for _, cluster := range page.DBClusters {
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

	return nil
}

func (g *DocDBGenerator) getSubnetGroups(svc *docdbSDKReader) error {
	subnetGroupPaginator := docdb.NewDescribeDBSubnetGroupsPaginator(svc, &docdb.DescribeDBSubnetGroupsInput{})

	for subnetGroupPaginator.HasMorePages() {
		page, err := subnetGroupPaginator.NextPage(context.TODO())
		if err != nil {
			return err
		}

		for _, subnetGroup := range page.DBSubnetGroups {
			resourceName := StringValue(subnetGroup.DBSubnetGroupName)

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

func (g *DocDBGenerator) getParameterGroups(svc *docdbSDKReader) error {
	parameterGroupPaginator := docdb.NewDescribeDBClusterParameterGroupsPaginator(svc, &docdb.DescribeDBClusterParameterGroupsInput{})

	for parameterGroupPaginator.HasMorePages() {
		page, err := parameterGroupPaginator.NextPage(context.TODO())
		if err != nil {
			return err
		}

		for _, parameterGroup := range page.DBClusterParameterGroups {
			resourceName := StringValue(parameterGroup.DBClusterParameterGroupName)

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

func (g *DocDBGenerator) getEventSubscriptions(svc docdb.DescribeEventSubscriptionsAPIClient) error {
	p := docdb.NewDescribeEventSubscriptionsPaginator(svc, &docdb.DescribeEventSubscriptionsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, subscription := range page.EventSubscriptionsList {
			if resource, ok := newDocDBEventSubscriptionResource(subscription); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func newDocDBEventSubscriptionResource(subscription docdbtypes.EventSubscription) (terraformutils.Resource, bool) {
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
