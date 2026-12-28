// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	cachetypes "github.com/aws/aws-sdk-go-v2/service/elasticache/types"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_rds_cluster_role_association", "rds:DescribeDBClusters", inventoryDatabaseRoles)
	registerInventory("aws_db_instance_role_association", "rds:DescribeDBInstances", inventoryDatabaseRoles)
	registerInventory("aws_db_proxy_endpoint", "rds:DescribeDBProxyEndpoints", inventoryProxyEndpoints)
	registerInventory("aws_db_event_subscription", "rds:DescribeEventSubscriptions", inventoryDatabaseEvents)
	registerInventory("aws_elasticache_serverless_cache", "elasticache:DescribeServerlessCaches", inventoryServerlessCaches)
	registerInventory("aws_elasticache_user", "elasticache:DescribeUsers", inventoryCacheUsers)
	registerInventory("aws_elasticache_user_group", "elasticache:DescribeUserGroups", inventoryCacheUserGroups)
}

func inventoryDatabaseRoles(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	db := (*rdsSDKReader)(rds.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		if c.Type == "aws_rds_cluster_role_association" {
			p, err := db.DescribeDBClusters(ctx, &rds.DescribeDBClustersInput{Marker: token})
			if err != nil {
				return nil, err
			}
			if p.DBClusters == nil {
				return nil, errDataShape
			}
			for i := range p.DBClusters {
				v := &p.DBClusters[i]
				name := aws.ToString(v.DBClusterIdentifier)
				if computeARN(aws.ToString(v.DBClusterArn), "rds", cfg.Region, account) != "cluster:"+name {
					c.Status = inventory.Incomplete
					continue
				}
				for _, role := range v.AssociatedRoles {
					s.databaseRole(seen, name, v.Engine, rdstypes.DBInstanceRole(role))
				}
			}
			return p.Marker, nil
		}
		p, err := db.DescribeDBInstances(ctx, &rds.DescribeDBInstancesInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.DBInstances == nil {
			return nil, errDataShape
		}
		for i := range p.DBInstances {
			v := &p.DBInstances[i]
			name := aws.ToString(v.DBInstanceIdentifier)
			if computeARN(aws.ToString(v.DBInstanceArn), "rds", cfg.Region, account) != "db:"+name {
				c.Status = inventory.Incomplete
				continue
			}
			for _, role := range v.AssociatedRoles {
				s.databaseRole(seen, name, v.Engine, role)
			}
		}
		return p.Marker, nil
	})
}

// Clusters can also list their roles inline, so an association never has an
// established owner.
func (s dataScope) databaseRole(seen computeSeen, parent string, engine *string, role rdstypes.DBInstanceRole) {
	id := parent + "," + aws.ToString(role.RoleArn)
	link, err := computePrincipal("role", aws.ToString(role.RoleArn), s.region, "")
	if err != nil || !computeID(s.c.Type, id) || !seen.first(id) {
		s.c.Status = inventory.Incomplete
		return
	}
	r := inventory.Resource{ID: id, Ownership: "unknown", Config: map[string]string{}, Links: []inventory.Link{link}}
	// Aurora MySQL associates a role with the cluster, not with a feature.
	inventory.SetOptional(r.Config, "feature_name", aws.ToString(role.FeatureName), true)
	inventory.SetOptional(r.Config, "status", aws.ToString(role.Status), false)
	if s.c.Type == "aws_rds_cluster_role_association" {
		dataLink(&r, "cluster", "aws_rds_cluster", parent)
	} else {
		// State identifies an instance by its resource ID, not by this name.
		r.Dependencies = []string{parent}
	}
	if rdsForeignEngine(engine) {
		dataServiceOwned(&r)
	}
	s.c.Resources = append(s.c.Resources, r)
}

func inventoryProxyEndpoints(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	db := (*rdsSDKReader)(rds.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := db.DescribeDBProxyEndpoints(ctx, &rds.DescribeDBProxyEndpointsInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.DBProxyEndpoints == nil {
			return nil, errDataShape
		}
		for _, v := range p.DBProxyEndpoints {
			if rdsDefaultDBProxyEndpoint(v) {
				continue // Part of the proxy.
			}
			proxy, name := aws.ToString(v.DBProxyName), aws.ToString(v.DBProxyEndpointName)
			id := rdsDBProxyEndpointImportID(proxy, name)
			resource, ok := strings.CutPrefix(computeARN(aws.ToString(v.DBProxyEndpointArn), "rds", cfg.Region, account), "db-proxy-endpoint:")
			if !ok || resource == "" || !computeID(c.Type, id) || !seen.first(id) {
				c.Status = inventory.Incomplete
				continue
			}
			fields := map[string]string{}
			inventory.SetOptional(fields, "target_role", string(v.TargetRole), false)
			inventory.SetOptional(fields, "status", string(v.Status), false)
			inventory.SetOptional(fields, "endpoint_network_type", string(v.EndpointNetworkType), false)
			r := addObservation(c, account, id, name, account, false, fields)
			if v.Status != rdstypes.DBProxyEndpointStatusAvailable {
				r.Ownership, r.Evidence = "unknown", []string{"not-active"}
			}
			dataLink(r, "proxy", "aws_db_proxy", proxy)
			dataNetwork(r, v.VpcId, v.VpcSubnetIds, v.VpcSecurityGroupIds)
		}
		return p.Marker, nil
	})
}

func inventoryDatabaseEvents(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	db := (*rdsSDKReader)(rds.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := db.DescribeEventSubscriptions(ctx, &rds.DescribeEventSubscriptionsInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.EventSubscriptionsList == nil {
			return nil, errDataShape
		}
		for _, v := range p.EventSubscriptionsList {
			name := aws.ToString(v.CustSubscriptionId)
			fields := map[string]string{"source_count": strconv.Itoa(len(v.SourceIdsList))}
			dataBool(fields, "enabled", v.Enabled)
			// Without a source type or categories, all of them apply.
			inventory.SetOptional(fields, "source_type", aws.ToString(v.SourceType), true)
			inventory.SetOptional(fields, "event_categories", dataSet(v.EventCategoriesList), len(v.EventCategoriesList) == 0)
			inventory.SetOptional(fields, "status", aws.ToString(v.Status), false)
			// DocumentDB and Neptune subscriptions share this API and ARN form.
			r := s.observe(name, v.EventSubscriptionArn, "rds", "es:"+name, false, fields)
			if topic := aws.ToString(v.SnsTopicArn); computeID("aws_sns_topic", topic) && r.Ownership != "external" {
				a, _ := lambdaReference(topic, cfg.Region)
				r.Links = append(r.Links, inventory.Link{Relation: "topic", Type: "aws_sns_topic", ID: topic, Account: a.AccountID, Region: a.Region})
			}
			if aws.ToString(v.SourceType) == "db-cluster" {
				for _, id := range v.SourceIdsList {
					dataLink(r, "event-source", "aws_rds_cluster", id)
				}
			}
		}
		return p.Marker, nil
	})
}

func inventoryServerlessCaches(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	cache := (*elasticacheSDKReader)(elasticache.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := cache.DescribeServerlessCaches(ctx, &elasticache.DescribeServerlessCachesInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.ServerlessCaches == nil {
			return nil, errDataShape
		}
		for i := range p.ServerlessCaches {
			v := &p.ServerlessCaches[i]
			name := aws.ToString(v.ServerlessCacheName)
			fields := map[string]string{}
			inventory.SetOptional(fields, "engine", strings.ToLower(aws.ToString(v.Engine)), false)
			inventory.SetOptional(fields, "major_engine_version", aws.ToString(v.MajorEngineVersion), false)
			inventory.SetOptional(fields, "status", aws.ToString(v.Status), false)
			inventory.SetOptional(fields, "network_type", string(v.NetworkType), false)
			dataInt(fields, "snapshot_retention_limit", v.SnapshotRetentionLimit, aws.ToString(v.Engine) == "memcached")
			serverlessLimits(fields, v.CacheUsageLimits)
			r := s.observe(name, v.ARN, "elasticache", "serverlesscache:"+name, aws.ToString(v.Status) == "available", fields)
			dataNetwork(r, nil, v.SubnetIds, v.SecurityGroupIds)
			dataKey(r, "encryption-key", v.KmsKeyId)
			dataLink(r, "user-group", "aws_elasticache_user_group", aws.ToString(v.UserGroupId))
		}
		return p.NextToken, nil
	})
}

// Every limit is optional. A cache without one scales freely.
func serverlessLimits(fields map[string]string, limits *cachetypes.CacheUsageLimits) {
	var storage cachetypes.DataStorage
	var compute cachetypes.ECPUPerSecond
	if limits != nil && limits.DataStorage != nil {
		storage = *limits.DataStorage
	}
	if limits != nil && limits.ECPUPerSecond != nil {
		compute = *limits.ECPUPerSecond
	}
	if storage.Unit == "" || storage.Unit == cachetypes.DataStorageUnitGb {
		dataInt(fields, "data_storage_minimum", storage.Minimum, true)
		dataInt(fields, "data_storage_maximum", storage.Maximum, true)
	}
	dataInt(fields, "ecpu_per_second_minimum", compute.Minimum, true)
	dataInt(fields, "ecpu_per_second_maximum", compute.Maximum, true)
}

func inventoryCacheUsers(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	cache := (*elasticacheSDKReader)(elasticache.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := cache.DescribeUsers(ctx, &elasticache.DescribeUsersInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.Users == nil {
			return nil, errDataShape
		}
		for i := range p.Users {
			v := &p.Users[i]
			id := aws.ToString(v.UserId)
			fields := map[string]string{}
			inventory.SetOptional(fields, "engine", strings.ToLower(aws.ToString(v.Engine)), false)
			inventory.SetOptional(fields, "status", aws.ToString(v.Status), false)
			// The access string and the user name stay out.
			if auth := v.Authentication; auth != nil {
				inventory.SetOptional(fields, "authentication_type", string(auth.Type), false)
				dataInt(fields, "password_count", auth.PasswordCount, auth.Type != "" && auth.Type != cachetypes.AuthenticationTypePassword)
			}
			r := s.observeGroup(id, v.ARN, "elasticache", "user:", id == "default", aws.ToString(v.Status) == "active", fields)
			for _, group := range v.UserGroupIds {
				dataLink(r, "group", "aws_elasticache_user_group", group)
			}
		}
		return p.Marker, nil
	})
}

func inventoryCacheUserGroups(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	cache := (*elasticacheSDKReader)(elasticache.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := cache.DescribeUserGroups(ctx, &elasticache.DescribeUserGroupsInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.UserGroups == nil {
			return nil, errDataShape
		}
		for i := range p.UserGroups {
			v := &p.UserGroups[i]
			id := aws.ToString(v.UserGroupId)
			fields := map[string]string{}
			inventory.SetOptional(fields, "engine", strings.ToLower(aws.ToString(v.Engine)), false)
			inventory.SetOptional(fields, "status", aws.ToString(v.Status), false)
			if v.UserIds != nil {
				fields["user_count"] = strconv.Itoa(len(v.UserIds))
			}
			r := s.observe(id, v.ARN, "elasticache", "usergroup:"+id, aws.ToString(v.Status) == "active", fields)
			for _, user := range v.UserIds {
				dataLink(r, "user", "aws_elasticache_user", user)
			}
			for _, group := range v.ReplicationGroups {
				dataLink(r, "replication-group", "aws_elasticache_replication_group", group)
			}
			for _, name := range v.ServerlessCaches {
				dataLink(r, "serverless-cache", "aws_elasticache_serverless_cache", name)
			}
		}
		return p.Marker, nil
	})
}
