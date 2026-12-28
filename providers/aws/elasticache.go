// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	elasticachetypes "github.com/aws/aws-sdk-go-v2/service/elasticache/types"
)

var elastiCacheAllowEmptyValues = []string{"tags."}

type ElastiCacheGenerator struct {
	AWSService
}

func (g *ElastiCacheGenerator) loadCacheClusters(svc *elasticacheSDKReader) error {
	p := elasticache.NewDescribeCacheClustersPaginator(svc, &elasticache.DescribeCacheClustersInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeCacheClusters", page.Marker, false); err != nil {
			return err
		}
		for _, cluster := range page.CacheClusters {
			resourceName := StringValue(cluster.CacheClusterId)
			g.countUnready(StringValue(cluster.ReplicationGroupId) != "" || elastiCacheStatusImportable(StringValue(cluster.CacheClusterStatus)), "aws_elasticache_cluster", resourceName, awsStateReason(StringValue(cluster.CacheClusterStatus)))
			// The replication group creates, counts and configures its members.
			if resourceName == "" || StringValue(cluster.ReplicationGroupId) != "" ||
				!elastiCacheStatusImportable(StringValue(cluster.CacheClusterStatus)) {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				resourceName,
				resourceName,
				"aws_elasticache_cluster",
				"aws",
				elastiCacheAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *ElastiCacheGenerator) loadParameterGroups(svc *elasticacheSDKReader) error {
	p := elasticache.NewDescribeCacheParameterGroupsPaginator(svc, &elasticache.DescribeCacheParameterGroupsInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeCacheParameterGroups", page.Marker, false); err != nil {
			return err
		}
		for _, parameterGroup := range page.CacheParameterGroups {
			resourceName := StringValue(parameterGroup.CacheParameterGroupName)
			if strings.Contains(resourceName, ".") {
				continue // skip default Default ParameterGroups like default.redis5.0
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				resourceName,
				resourceName,
				"aws_elasticache_parameter_group",
				"aws",
				elastiCacheAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *ElastiCacheGenerator) loadSubnetGroups(svc *elasticacheSDKReader) error {
	p := elasticache.NewDescribeCacheSubnetGroupsPaginator(svc, &elasticache.DescribeCacheSubnetGroupsInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeCacheSubnetGroups", page.Marker, false); err != nil {
			return err
		}
		for _, subnet := range page.CacheSubnetGroups {
			resourceName := StringValue(subnet.CacheSubnetGroupName)
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				resourceName,
				resourceName,
				"aws_elasticache_subnet_group",
				"aws",
				elastiCacheAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *ElastiCacheGenerator) loadReplicationGroups(svc *elasticacheSDKReader) error {
	p := elasticache.NewDescribeReplicationGroupsPaginator(svc, &elasticache.DescribeReplicationGroupsInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeReplicationGroups", page.Marker, false); err != nil {
			return err
		}
		for _, replicationGroup := range page.ReplicationGroups {
			g.countUnready(elastiCacheStatusImportable(StringValue(replicationGroup.Status)), "aws_elasticache_replication_group", StringValue(replicationGroup.ReplicationGroupId), awsStateReason(StringValue(replicationGroup.Status)))
			if StringValue(replicationGroup.ReplicationGroupId) == "" || !elastiCacheStatusImportable(StringValue(replicationGroup.Status)) {
				continue
			}
			g.Resources = append(g.Resources, newElastiCacheReplicationGroupResource(replicationGroup))
		}
	}
	return nil
}

// Provider read reports every way to describe the topology, but accepts only one.
func newElastiCacheReplicationGroupResource(group elasticachetypes.ReplicationGroup) terraformutils.Resource {
	name := StringValue(group.ReplicationGroupId)
	r := terraformutils.NewSimpleResource(name, name, "aws_elasticache_replication_group", "aws", elastiCacheAllowEmptyValues)

	uniform := true
	for _, shard := range group.NodeGroups {
		uniform = uniform && len(shard.NodeGroupMembers) == len(group.NodeGroups[0].NodeGroupMembers)
	}
	switch {
	case !uniform:
		// Only per-shard blocks can represent different replica counts.
		r.IgnoreKeys = append(r.IgnoreKeys, "^num_cache_clusters$", "^num_node_groups$", "^replicas_per_node_group$")
	case aws.ToBool(group.ClusterEnabled):
		// Per-shard blocks would replace the group when the counts change.
		r.IgnoreKeys = append(r.IgnoreKeys, "^num_cache_clusters$", "^node_group_configuration$")
	default:
		r.IgnoreKeys = append(r.IgnoreKeys, "^num_node_groups$", "^replicas_per_node_group$", "^node_group_configuration$")
	}

	if info := group.GlobalReplicationGroupInfo; info != nil && StringValue(info.GlobalReplicationGroupId) != "" {
		if strings.EqualFold(StringValue(info.GlobalReplicationGroupMemberRole), "primary") {
			// The global datastore refers to its primary, not the reverse.
			r.IgnoreKeys = append(r.IgnoreKeys, "^global_replication_group_id$")
		} else {
			// Secondaries inherit these from the global datastore.
			r.IgnoreKeys = append(r.IgnoreKeys,
				"^at_rest_encryption_enabled$", "^engine$", "^engine_version$", "^node_type$", "^num_node_groups$",
				"^parameter_group_name$", "^security_group_names$", "^transit_encryption_enabled$", "^transit_encryption_mode$",
			)
		}
	}
	return r
}

// Import the global datastore once, where its primary replication group lives.
func elastiCacheLocalPrimary(group elasticachetypes.GlobalReplicationGroup, region string) string {
	switch StringValue(group.Status) {
	case "available", "primary-only":
	default:
		return ""
	}
	primary := ""
	for _, member := range group.Members {
		if StringValue(member.Role) != "PRIMARY" {
			continue
		}
		if primary != "" || StringValue(member.ReplicationGroupRegion) != region ||
			StringValue(member.Status) != "associated" || StringValue(member.ReplicationGroupId) == "" {
			return ""
		}
		primary = *member.ReplicationGroupId
	}
	return primary
}

func (g *ElastiCacheGenerator) loadGlobalReplicationGroups(svc *elasticacheSDKReader, region string) error {
	p := elasticache.NewDescribeGlobalReplicationGroupsPaginator(svc, &elasticache.DescribeGlobalReplicationGroupsInput{
		ShowMemberInfo: aws.Bool(true),
	})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return g.optionalPageError(err, len(seen) == 0, "aws_elasticache_global_replication_group")
		}
		if err := seen.check("DescribeGlobalReplicationGroups", page.Marker, false); err != nil {
			return err
		}
		for _, globalReplicationGroup := range page.GlobalReplicationGroups {
			resourceName := StringValue(globalReplicationGroup.GlobalReplicationGroupId)
			primary := elastiCacheLocalPrimary(globalReplicationGroup, region)
			if resourceName == "" {
				continue
			}
			if primary == "" {
				reason := awsStateReason(StringValue(globalReplicationGroup.Status))
				// The region that has the primary imports the group.
				if slices.ContainsFunc(globalReplicationGroup.Members, func(member elasticachetypes.GlobalReplicationGroupMember) bool {
					other := StringValue(member.ReplicationGroupRegion)
					return StringValue(member.Role) == "PRIMARY" && other != "" && other != region
				}) {
					reason = importreport.ReasonOwnership
				}
				if err := g.skipResource(reason, "elasticache_global_replication_group", resourceName, "requires a stable primary in "+region); err != nil {
					return err
				}
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				resourceName,
				resourceName,
				"aws_elasticache_global_replication_group",
				"aws",
				map[string]string{
					"global_replication_group_id_suffix": elastiCacheGlobalReplicationGroupIDSuffix(resourceName),
					"primary_replication_group_id":       primary,
				},
				elastiCacheAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func (g *ElastiCacheGenerator) loadServerlessCaches(svc *elasticacheSDKReader) error {
	p := elasticache.NewDescribeServerlessCachesPaginator(svc, &elasticache.DescribeServerlessCachesInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return g.optionalPageError(err, len(seen) == 0, "aws_elasticache_serverless_cache")
		}
		if err := seen.check("DescribeServerlessCaches", page.NextToken, false); err != nil {
			return err
		}
		for _, serverlessCache := range page.ServerlessCaches {
			resourceName := StringValue(serverlessCache.ServerlessCacheName)
			g.countUnready(StringValue(serverlessCache.Status) == "available", "aws_elasticache_serverless_cache", resourceName, awsStateReason(StringValue(serverlessCache.Status)))
			if resourceName == "" || StringValue(serverlessCache.Status) != "available" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				resourceName,
				resourceName,
				"aws_elasticache_serverless_cache",
				"aws",
				elastiCacheAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *ElastiCacheGenerator) loadUsers(svc *elasticacheSDKReader) error {
	p := elasticache.NewDescribeUsersPaginator(svc, &elasticache.DescribeUsersInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return g.optionalPageError(err, len(seen) == 0, "aws_elasticache_user")
		}
		if err := seen.check("DescribeUsers", page.Marker, false); err != nil {
			return err
		}
		for _, user := range page.Users {
			g.countUnready(StringValue(user.UserId) == "default" || elastiCacheStatusImportable(StringValue(user.Status)), "aws_elasticache_user", StringValue(user.UserId), awsStateReason(StringValue(user.Status)))
			if !elastiCacheUserImportable(user) {
				if id := StringValue(user.UserId); id == "default" {
					g.countKept(importreport.ReasonProviderManaged, "elasticache_user", id) // AWS reserves the ID
				}
				continue
			}
			g.Resources = append(g.Resources, newElastiCacheUserResource(user))
		}
	}
	return nil
}

func (g *ElastiCacheGenerator) loadUserGroups(svc *elasticacheSDKReader) error {
	p := elasticache.NewDescribeUserGroupsPaginator(svc, &elasticache.DescribeUserGroupsInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return g.optionalPageError(err, len(seen) == 0, "aws_elasticache_user_group")
		}
		if err := seen.check("DescribeUserGroups", page.Marker, false); err != nil {
			return err
		}
		for _, userGroup := range page.UserGroups {
			resourceName := StringValue(userGroup.UserGroupId)
			g.countUnready(elastiCacheStatusImportable(StringValue(userGroup.Status)), "aws_elasticache_user_group", resourceName, awsStateReason(StringValue(userGroup.Status)))
			if resourceName == "" || !elastiCacheStatusImportable(StringValue(userGroup.Status)) {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				resourceName,
				resourceName,
				"aws_elasticache_user_group",
				"aws",
				elastiCacheAllowEmptyValues,
			))
		}
	}
	return nil
}

func elastiCacheStatusImportable(status string) bool {
	status = strings.ToLower(status)
	return status != "" && !strings.Contains(status, "delet") && !strings.Contains(status, "fail")
}

func elastiCacheGlobalReplicationGroupIDSuffix(id string) string {
	if len(id) > 6 && id[5] == '-' {
		return id[6:]
	}
	return id
}

// ElastiCache creates a user with the reserved ID "default" in every account.
// It cannot be modified or deleted.
func elastiCacheUserImportable(user elasticachetypes.User) bool {
	id := StringValue(user.UserId)
	return id != "" && id != "default" && elastiCacheStatusImportable(StringValue(user.Status))
}

// Provider read never sets no_password_required. It also copies the API's
// "no-password" type, which the authentication_mode argument rejects.
func newElastiCacheUserResource(user elasticachetypes.User) terraformutils.Resource {
	id := StringValue(user.UserId)
	noPassword := user.Authentication != nil && user.Authentication.Type == elasticachetypes.AuthenticationTypeNoPassword
	r := terraformutils.NewResource(id, id, "aws_elasticache_user", "aws", map[string]string{
		"no_password_required": strconv.FormatBool(noPassword),
	}, elastiCacheAllowEmptyValues, map[string]interface{}{})
	if noPassword {
		r.IgnoreKeys = append(r.IgnoreKeys, "^authentication_mode$")
	}
	return r
}

// Generate TerraformResources from AWS API,
// from each database create 1 TerraformResource.
// Need only database name as ID for terraform resource
// AWS api support paging
func (g *ElastiCacheGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*elasticacheSDKReader)(elasticache.NewFromConfig(config))

	if err := g.loadCacheClusters(svc); err != nil {
		return err
	}
	if err := g.loadParameterGroups(svc); err != nil {
		return err
	}
	if err := g.loadReplicationGroups(svc); err != nil {
		return err
	}
	if err := g.loadSubnetGroups(svc); err != nil {
		return err
	}
	if err := g.loadGlobalReplicationGroups(svc, config.Region); err != nil {
		return fmt.Errorf("describe ElastiCache global replication groups: %w", err)
	}
	if err := g.loadServerlessCaches(svc); err != nil {
		return fmt.Errorf("describe ElastiCache serverless caches: %w", err)
	}
	if err := g.loadUsers(svc); err != nil {
		return fmt.Errorf("describe ElastiCache users: %w", err)
	}
	if err := g.loadUserGroups(svc); err != nil {
		return fmt.Errorf("describe ElastiCache user groups: %w", err)
	}
	return nil
}

func (g *ElastiCacheGenerator) PostConvertHook() error {
	primaryRefs := make(map[string]string)
	for i, r := range g.Resources {
		switch r.InstanceInfo.Type {
		case "aws_elasticache_serverless_cache":
			if err := normalizeAWSResourceTimeouts(&g.Resources[i]); err != nil {
				return fmt.Errorf("normalizing serverless cache %s timeouts: %w", r.InstanceState.ID, err)
			}
			continue
		case "aws_elasticache_replication_group":
			primaryRefs[r.InstanceState.ID] = r.ResourceName
			continue
		case "aws_elasticache_cluster":
		default:
			continue
		}
		// Reported for cross-AZ clusters, but not a zone that can be requested.
		if r.Item["availability_zone"] == "Multiple" {
			delete(r.Item, "availability_zone")
		}
		for _, parameterGroup := range g.Resources {
			if parameterGroup.InstanceInfo.Type != "aws_elasticache_parameter_group" {
				continue
			}
			if parameterGroup.InstanceState.Attributes["name"] == r.InstanceState.Attributes["parameter_group_name"] {
				if strings.HasPrefix(parameterGroup.InstanceState.Attributes["family"], r.InstanceState.Attributes["engine"]) {
					g.Resources[i].Item["parameter_group_name"] = "${aws_elasticache_parameter_group." + parameterGroup.ResourceName + ".name}"
				}
			}
		}

		for _, subnet := range g.Resources {
			if subnet.InstanceInfo.Type != "aws_elasticache_subnet_group" {
				continue
			}
			if subnet.InstanceState.Attributes["name"] == r.Item["subnet_group_name"] {
				g.Resources[i].Item["subnet_group_name"] = "${aws_elasticache_subnet_group." + subnet.ResourceName + ".name}"
			}
		}
	}
	for i, r := range g.Resources {
		switch r.InstanceInfo.Type {
		case "aws_elasticache_global_replication_group":
			// Unsharded datastores report no global node groups. Zero is not
			// a valid shard count in configuration.
			if r.InstanceState.Attributes["num_node_groups"] == "0" {
				delete(r.Item, "num_node_groups")
			}
			if ref := primaryRefs[r.InstanceState.Attributes["primary_replication_group_id"]]; ref != "" {
				r.Item["primary_replication_group_id"] = "${aws_elasticache_replication_group." + ref + ".replication_group_id}"
			}
			continue
		case "aws_elasticache_replication_group":
		default:
			continue
		}
		for _, subnet := range g.Resources {
			if subnet.InstanceInfo.Type != "aws_elasticache_subnet_group" {
				continue
			}
			if subnet.InstanceState.Attributes["name"] == r.InstanceState.Attributes["subnet_group_name"] {
				g.Resources[i].Item["subnet_group_name"] = "${aws_elasticache_subnet_group." + subnet.ResourceName + ".name}"
			}
		}
	}
	return nil
}
