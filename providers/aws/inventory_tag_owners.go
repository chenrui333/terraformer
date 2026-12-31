// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"errors"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	dms "github.com/aws/aws-sdk-go-v2/service/databasemigrationservice"
	dmstypes "github.com/aws/aws-sdk-go-v2/service/databasemigrationservice/types"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/aws/aws-sdk-go-v2/service/route53resolver"
	resolvertypes "github.com/aws/aws-sdk-go-v2/service/route53resolver/types"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"
)

// tagReadProvesOwner lists the types whose list names no owner. Their tag read
// succeeds only for an ARN of this account and region.
var tagReadProvesOwner = map[string]bool{
	"aws_eks_addon": true, "aws_eks_identity_provider_config": true, "aws_dms_replication_subnet_group": true,
}

// tagPages joins the pages of a tag list. A page without its list proves nothing.
func tagPages(read func(token *string) (page map[string]string, next *string, err error)) (map[string]string, error) {
	tags, seen := map[string]string{}, map[string]bool{}
	var token *string
	for {
		page, next, err := read(token)
		if err != nil {
			return nil, err
		}
		if page == nil {
			return nil, errMissingTags
		}
		for key, value := range page {
			addTag(tags, key, value)
		}
		if aws.ToString(next) == "" {
			return tags, nil
		}
		if seen[*next] || strings.TrimSpace(*next) == "" {
			return nil, errors.New("repeated tag page token")
		}
		seen[*next], token = true, next
	}
}

// eksChildTags reads a child of a cluster. Its ARN ends with a generated ID.
func eksChildTags(cfg aws.Config, account, raw, prefix string, active bool, tags map[string]string) (map[string]string, error) {
	generated, ok := strings.CutPrefix(computeARN(raw, "eks", cfg.Region, account), prefix)
	if !ok || generated == "" || strings.Contains(generated, "/") {
		return nil, errComputeMetadata
	}
	if !active {
		return nil, errNotActive
	}
	return tags, nil
}

// addonTags never copies the configuration values that the response also has.
func addonTags(ctx context.Context, cfg aws.Config, account, id string) (map[string]string, error) {
	cluster, name, _ := strings.Cut(id, ":")
	out, err := (*eksSDKReader)(eks.NewFromConfig(cfg)).DescribeAddon(ctx, &eks.DescribeAddonInput{ClusterName: &cluster, AddonName: &name})
	if err != nil {
		return nil, err
	}
	if out.Addon == nil {
		return nil, errComputeMetadata
	}
	return eksChildTags(cfg, account, aws.ToString(out.Addon.AddonArn), "addon/"+cluster+"/"+name+"/", out.Addon.Status == ekstypes.AddonStatusActive, out.Addon.Tags)
}

func identityProviderTags(ctx context.Context, cfg aws.Config, account, id string) (map[string]string, error) {
	cluster, name, _ := strings.Cut(id, ":")
	out, err := (*eksSDKReader)(eks.NewFromConfig(cfg)).DescribeIdentityProviderConfig(ctx, &eks.DescribeIdentityProviderConfigInput{
		ClusterName: &cluster, IdentityProviderConfig: &ekstypes.IdentityProviderConfig{Name: &name, Type: aws.String("oidc")}})
	if err != nil {
		return nil, err
	}
	if out.IdentityProviderConfig == nil || out.IdentityProviderConfig.Oidc == nil {
		return nil, errComputeMetadata
	}
	oidc := out.IdentityProviderConfig.Oidc
	return eksChildTags(cfg, account, aws.ToString(oidc.IdentityProviderConfigArn), "identityproviderconfig/"+cluster+"/oidc/"+name+"/", oidc.Status == ekstypes.ConfigStatusActive, oidc.Tags)
}

func eventSourceTags(ctx context.Context, cfg aws.Config, account, id string) (map[string]string, error) {
	out, err := (*lambdaSDKReader)(lambda.NewFromConfig(cfg)).ListTags(ctx, &lambda.ListTagsInput{Resource: inventoryARN(cfg, "lambda", account, "event-source-mapping:"+id)})
	if err != nil {
		return nil, err
	}
	return out.Tags, nil
}

func resolverTags(prefix string) inventoryTagRead {
	return func(ctx context.Context, cfg aws.Config, account, id string) (map[string]string, error) {
		client := route53resolver.NewFromConfig(cfg)
		return tagPages(func(token *string) (map[string]string, *string, error) {
			out, err := client.ListTagsForResource(ctx, &route53resolver.ListTagsForResourceInput{ResourceArn: inventoryARN(cfg, "route53resolver", account, prefix+id), NextToken: token})
			if err != nil {
				return nil, nil, err
			}
			return tagMap(out.Tags, func(t *resolvertypes.Tag) (*string, *string) { return t.Key, t.Value }), out.NextToken, nil
		})
	}
}

func replicationSubnetTags(ctx context.Context, cfg aws.Config, account, id string) (map[string]string, error) {
	out, err := (*databasemigrationserviceSDKReader)(dms.NewFromConfig(cfg)).ListTagsForResource(ctx, &dms.ListTagsForResourceInput{ResourceArn: inventoryARN(cfg, "dms", account, "subgrp:"+id)})
	if err != nil {
		return nil, err
	}
	return tagMap(out.TagList, func(t *dmstypes.Tag) (*string, *string) { return t.Key, t.Value }), nil
}

func stateMachineTags(ctx context.Context, cfg aws.Config, _, id string) (map[string]string, error) {
	client := (*sfnSDKReader)(sfn.NewFromConfig(cfg))
	// The list has no status. This read leaves out the definition.
	machine, err := client.DescribeStateMachine(ctx, &sfn.DescribeStateMachineInput{StateMachineArn: &id, IncludedData: sfntypes.IncludedDataMetadataOnly})
	if err != nil {
		return nil, err
	}
	if aws.ToString(machine.StateMachineArn) != id {
		return nil, errDataShape
	}
	if machine.Status != sfntypes.StateMachineStatusActive {
		return nil, errNotActive
	}
	out, err := client.ListTagsForResource(ctx, &sfn.ListTagsForResourceInput{ResourceArn: &id})
	if err != nil {
		return nil, err
	}
	return tagMap(out.Tags, func(t *sfntypes.Tag) (*string, *string) { return t.Key, t.Value }), nil
}

// A proxy and its endpoints have generated ARNs, which their keys do not show.
func proxyTags(ctx context.Context, cfg aws.Config, account, id string) (map[string]string, error) {
	db := (*rdsSDKReader)(rds.NewFromConfig(cfg))
	out, err := db.DescribeDBProxies(ctx, &rds.DescribeDBProxiesInput{DBProxyName: &id})
	if err != nil {
		return nil, err
	}
	if aws.ToString(out.Marker) != "" || len(out.DBProxies) != 1 || aws.ToString(out.DBProxies[0].DBProxyName) != id {
		return nil, errDataShape
	}
	return proxyARNTags(ctx, db, cfg, account, out.DBProxies[0].DBProxyArn, "db-proxy:", out.DBProxies[0].Status == rdstypes.DBProxyStatusAvailable)
}

func proxyEndpointTags(ctx context.Context, cfg aws.Config, account, id string) (map[string]string, error) {
	db := (*rdsSDKReader)(rds.NewFromConfig(cfg))
	proxy, name, _ := strings.Cut(id, "/")
	out, err := db.DescribeDBProxyEndpoints(ctx, &rds.DescribeDBProxyEndpointsInput{DBProxyName: &proxy, DBProxyEndpointName: &name})
	if err != nil {
		return nil, err
	}
	if aws.ToString(out.Marker) != "" || len(out.DBProxyEndpoints) != 1 || rdsDBProxyEndpointImportID(aws.ToString(out.DBProxyEndpoints[0].DBProxyName), aws.ToString(out.DBProxyEndpoints[0].DBProxyEndpointName)) != id {
		return nil, errDataShape
	}
	// The list can leave the flag out. The proxy itself manages its default endpoint.
	if v := out.DBProxyEndpoints[0].IsDefault; v == nil || *v {
		return nil, errDataShape
	}
	return proxyARNTags(ctx, db, cfg, account, out.DBProxyEndpoints[0].DBProxyEndpointArn, "db-proxy-endpoint:", out.DBProxyEndpoints[0].Status == rdstypes.DBProxyEndpointStatusAvailable)
}

func proxyARNTags(ctx context.Context, db *rdsSDKReader, cfg aws.Config, account string, arn *string, prefix string, active bool) (map[string]string, error) {
	if generated, ok := strings.CutPrefix(computeARN(aws.ToString(arn), "rds", cfg.Region, account), prefix); !ok || generated == "" {
		return nil, errDataShape
	}
	if !active {
		return nil, errNotActive
	}
	out, err := db.ListTagsForResource(ctx, &rds.ListTagsForResourceInput{ResourceName: arn})
	if err != nil {
		return nil, err
	}
	return rdsTagMap(out.TagList), nil
}
