// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	"github.com/aws/aws-sdk-go-v2/service/rds"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_elasticache_subnet_group", "elasticache:DescribeCacheSubnetGroups", inventoryCacheSubnetGroups)
	registerInventory("aws_elasticache_parameter_group", "elasticache:DescribeCacheParameterGroups", inventoryCacheParameterGroups)
	registerInventory("aws_db_option_group", "rds:DescribeOptionGroups", inventoryOptionGroups)
	registerInventory("aws_rds_cluster_endpoint", "rds:DescribeDBClusterEndpoints", inventoryClusterEndpoints)
}

// observeGroup never gives the account a group that the service creates. Its
// name is reserved, so this holds even if the response has no ARN.
func (s dataScope) observeGroup(name string, raw *string, service, prefix string, standard, ready bool, fields map[string]string) *inventory.Resource {
	r := s.observe(name, raw, service, prefix+name, ready, fields)
	if standard {
		dataServiceOwned(r)
	}
	return r
}

func dataServiceOwned(r *inventory.Resource) {
	if r.Ownership != "external" {
		r.Ownership, r.Evidence = "external", []string{"provider-managed"}
	}
}

func inventoryCacheSubnetGroups(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	cache := (*elasticacheSDKReader)(elasticache.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := cache.DescribeCacheSubnetGroups(ctx, &elasticache.DescribeCacheSubnetGroupsInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.CacheSubnetGroups == nil {
			return nil, errDataShape
		}
		for _, g := range p.CacheSubnetGroups {
			n := aws.ToString(g.CacheSubnetGroupName)
			fields := map[string]string{}
			inventory.SetOptional(fields, "supported_network_types", dataSet(g.SupportedNetworkTypes), false)
			r := s.observeGroup(n, g.ARN, "elasticache", "subnetgroup:", n == "default", true, fields)
			dataNetwork(r, g.VpcId, nil, nil)
			zones := make([]string, 0, len(g.Subnets))
			for _, v := range g.Subnets {
				dataLink(r, "subnet", "aws_subnet", aws.ToString(v.SubnetIdentifier))
				if v.SubnetAvailabilityZone != nil {
					zones = append(zones, aws.ToString(v.SubnetAvailabilityZone.Name))
				}
			}
			dataZoneCount(fields, zones, len(g.Subnets))
		}
		return p.Marker, nil
	})
}

func inventoryCacheParameterGroups(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	cache := (*elasticacheSDKReader)(elasticache.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := cache.DescribeCacheParameterGroups(ctx, &elasticache.DescribeCacheParameterGroupsInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.CacheParameterGroups == nil {
			return nil, errDataShape
		}
		for _, g := range p.CacheParameterGroups {
			n := aws.ToString(g.CacheParameterGroupName)
			fields := map[string]string{}
			inventory.SetOptional(fields, "family", aws.ToString(g.CacheParameterGroupFamily), false)
			dataBool(fields, "is_global", g.IsGlobal)
			// A global datastore shares its group between regions.
			ready := g.IsGlobal != nil && !*g.IsGlobal
			s.observeGroup(n, g.ARN, "elasticache", "parametergroup:", strings.HasPrefix(n, "default."), ready, fields)
		}
		return p.Marker, nil
	})
}

func inventoryOptionGroups(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	db := (*rdsSDKReader)(rds.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := db.DescribeOptionGroups(ctx, &rds.DescribeOptionGroupsInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.OptionGroupsList == nil {
			return nil, errDataShape
		}
		for _, g := range p.OptionGroupsList {
			n := aws.ToString(g.OptionGroupName)
			fields := map[string]string{}
			inventory.SetOptional(fields, "engine", aws.ToString(g.EngineName), false)
			inventory.SetOptional(fields, "major_engine_version", aws.ToString(g.MajorEngineVersion), false)
			r := s.observeGroup(n, g.OptionGroupArn, "rds", "og:", strings.HasPrefix(n, "default:"), g.EngineName != nil && !rdsForeignEngine(g.EngineName), fields)
			dataNetwork(r, g.VpcId, nil, nil)
			// Settings can hold passwords and keys. Copy only the name and
			// the security groups of each option, never its settings.
			names := make([]string, 0, len(g.Options))
			for _, option := range g.Options {
				names = append(names, aws.ToString(option.OptionName))
				for _, group := range option.VpcSecurityGroupMemberships {
					dataLink(r, "security-group", "aws_security_group", aws.ToString(group.VpcSecurityGroupId))
				}
			}
			inventory.SetOptional(fields, "option_names", dataSet(names), g.Options != nil && len(names) == 0)
		}
		return p.Marker, nil
	})
}

func inventoryClusterEndpoints(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	db := (*rdsSDKReader)(rds.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	var engines map[string]string
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := db.DescribeDBClusterEndpoints(ctx, &rds.DescribeDBClusterEndpointsInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.DBClusterEndpoints == nil {
			return nil, errDataShape
		}
		for _, v := range p.DBClusterEndpoints {
			switch aws.ToString(v.EndpointType) {
			case "CUSTOM":
			case "READER", "WRITER":
				continue // Part of the cluster, without an identifier.
			default:
				c.Status = inventory.Incomplete
				continue
			}
			if engines == nil {
				engines = map[string]string{}
				if err := dataClusterEngines(ctx, db, c, engines); err != nil {
					c.Status = inventory.Incomplete
					if ctx.Err() != nil || awsCredentialRefreshFailed(err) {
						return nil, err
					}
				}
			}
			n, cluster := aws.ToString(v.DBClusterEndpointIdentifier), aws.ToString(v.DBClusterIdentifier)
			kind, status := aws.ToString(v.CustomEndpointType), aws.ToString(v.Status)
			fields := map[string]string{}
			inventory.SetOptional(fields, "custom_endpoint_type", kind, false)
			inventory.SetOptional(fields, "status", status, false)
			if v.StaticMembers != nil {
				fields["static_member_count"] = strconv.Itoa(len(v.StaticMembers))
			}
			if v.ExcludedMembers != nil {
				fields["excluded_member_count"] = strconv.Itoa(len(v.ExcludedMembers))
			}
			// Neptune shares this API. Only the cluster names its engine.
			engine := engines[cluster]
			aurora := engine == "aurora" || strings.HasPrefix(engine, "aurora-")
			r := s.observe(n, v.DBClusterEndpointArn, "rds", "cluster-endpoint:"+n, aurora && status == "available" && (kind == "READER" || kind == "ANY"), fields)
			switch {
			case rdsForeignEngine(&engine):
				dataServiceOwned(r)
			case !aurora:
				c.Status = inventory.Incomplete
				r.Evidence = append(r.Evidence, "engine-unverified")
			default:
				for _, id := range v.StaticMembers {
					dataLink(r, "static-member", "aws_rds_cluster_instance", id)
				}
				for _, id := range v.ExcludedMembers {
					dataLink(r, "excluded-member", "aws_rds_cluster_instance", id)
				}
			}
			dataLink(r, "cluster", "aws_rds_cluster", cluster)
		}
		return p.Marker, nil
	})
}

// A failed read keeps the engines of earlier pages.
func dataClusterEngines(ctx context.Context, db *rdsSDKReader, c *inventory.Collection, engines map[string]string) error {
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := db.DescribeDBClusters(ctx, &rds.DescribeDBClustersInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.DBClusters == nil {
			return nil, errDataShape
		}
		for _, v := range p.DBClusters {
			engines[aws.ToString(v.DBClusterIdentifier)] = aws.ToString(v.Engine)
		}
		return p.Marker, nil
	})
}
