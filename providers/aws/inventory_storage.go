// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	dms "github.com/aws/aws-sdk-go-v2/service/databasemigrationservice"
	dmsschemas "github.com/aws/aws-sdk-go-v2/service/databasemigrationservice/schemas"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	dbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	"github.com/aws/aws-sdk-go-v2/service/opensearch"
	searchtypes "github.com/aws/aws-sdk-go-v2/service/opensearch/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_dynamodb_global_table", "dynamodb:ListGlobalTables", inventoryStorageTables)
	registerInventory("aws_elasticache_cluster", "elasticache:DescribeCacheClusters", inventoryStorageCache)
	registerInventory("aws_elasticache_global_replication_group", "elasticache:DescribeGlobalReplicationGroups", inventoryStorageCache)
	registerInventory("aws_opensearch_outbound_connection", "es:DescribeOutboundConnections", inventoryStorageSearch)
	registerInventory("aws_dms_event_subscription", "dms:DescribeEventSubscriptions", inventoryStorageEvents)
}

// ListGlobalTables is the legacy API. Current replicas come from the
// regional DescribeTable response, not a second scan of all table names.
func inventoryStorageTables(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	db := (*dynamodbSDKReader)(dynamodb.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := db.ListGlobalTables(ctx, &dynamodb.ListGlobalTablesInput{RegionName: &cfg.Region, ExclusiveStartGlobalTableName: token})
		if err != nil {
			return nil, err
		}
		if p.GlobalTables == nil {
			return nil, errDataShape
		}
		for _, v := range p.GlobalTables {
			id := aws.ToString(v.GlobalTableName)
			if !identityID(c.Type, id) {
				c.Status = inventory.Incomplete
				continue
			}
			r := inventory.Resource{ID: id, Name: id, Ownership: "unknown", Config: map[string]string{"replica_count": strconv.Itoa(len(v.ReplicationGroup))}}
			local := false
			for _, replica := range v.ReplicationGroup {
				region := aws.ToString(replica.RegionName)
				if inventory.AWSPartition(region) != inventory.AWSPartition(cfg.Region) {
					c.Status = inventory.Incomplete
					continue
				}
				local = local || region == cfg.Region
				r.Links = append(r.Links, inventory.Link{Type: "aws_dynamodb_table", Relation: "replica", ID: id, Account: account, Region: region})
			}
			if !local {
				c.Status = inventory.Incomplete
				continue
			}
			c.Resources = append(c.Resources, r)
		}
		return p.LastEvaluatedGlobalTableName, nil
	})
}

func (s dataScope) storageReplicas(r *inventory.Resource, table *dbtypes.TableDescription) {
	if r.Ownership == "external" || table.TableArn == nil {
		return
	}
	partition := inventory.AWSPartition(s.region)
	for _, replica := range table.Replicas {
		region, owner := aws.ToString(replica.RegionName), s.account
		if inventory.AWSPartition(region) != partition {
			s.c.Status = inventory.Incomplete
			continue
		}
		if replica.ReplicaArn != nil {
			a, err := arn.Parse(*replica.ReplicaArn)
			if err != nil || a.Service != "dynamodb" || a.Partition != partition || a.Region != region || !validDataAccount(a.AccountID) || a.Resource != "table/"+r.ID {
				s.c.Status = inventory.Incomplete
				continue
			}
			owner = a.AccountID
		}
		if region != s.region || owner != s.account {
			r.Links = append(r.Links, inventory.Link{Type: "aws_dynamodb_table", Relation: "replica", ID: r.ID, Account: owner, Region: region, Inferred: replica.ReplicaArn == nil})
		}
	}
}

func inventoryStorageCache(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	s := dataScope{c, cfg.Region, account}
	db := (*elasticacheSDKReader)(elasticache.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		if c.Type == "aws_elasticache_cluster" {
			p, err := db.DescribeCacheClusters(ctx, &elasticache.DescribeCacheClustersInput{Marker: token})
			if err != nil {
				return nil, err
			}
			if p.CacheClusters == nil {
				return nil, errDataShape
			}
			for _, v := range p.CacheClusters {
				id := aws.ToString(v.CacheClusterId)
				fields := storageEngine(v.Engine, v.EngineVersion, v.CacheClusterStatus)
				fields["node_type"] = aws.ToString(v.CacheNodeType)
				dataBool(fields, "transit_encryption_enabled", v.TransitEncryptionEnabled)
				dataBool(fields, "at_rest_encryption_enabled", v.AtRestEncryptionEnabled)
				dataInt(fields, "num_cache_nodes", v.NumCacheNodes, false)
				// Memcached has no snapshots.
				dataInt(fields, "snapshot_retention_limit", v.SnapshotRetentionLimit, aws.ToString(v.Engine) == "memcached")
				r := s.observe(id, v.ARN, "elasticache", "cluster:"+id, false, fields)
				dataLink(r, "replication-group", "aws_elasticache_replication_group", aws.ToString(v.ReplicationGroupId))
				dataLink(r, "subnet-group", "aws_elasticache_subnet_group", aws.ToString(v.CacheSubnetGroupName))
				for _, g := range v.SecurityGroups {
					dataLink(r, "security-group", "aws_security_group", aws.ToString(g.SecurityGroupId))
				}
			}
			return p.Marker, nil
		}
		p, err := db.DescribeGlobalReplicationGroups(ctx, &elasticache.DescribeGlobalReplicationGroupsInput{Marker: token, ShowMemberInfo: aws.Bool(true)})
		if err != nil {
			return nil, err
		}
		if p.GlobalReplicationGroups == nil {
			return nil, errDataShape
		}
		for _, g := range p.GlobalReplicationGroups {
			fields := storageEngine(g.Engine, g.EngineVersion, g.Status)
			dataBool(fields, "transit_encryption_enabled", g.TransitEncryptionEnabled)
			r := s.storageGlobal(aws.ToString(g.GlobalReplicationGroupId), g.ARN, "elasticache", "globalreplicationgroup:", fields)
			if r == nil || r.Ownership == "external" {
				continue
			}
			for _, m := range g.Members {
				id, region := aws.ToString(m.ReplicationGroupId), aws.ToString(m.ReplicationGroupRegion)
				if !identityID("aws_elasticache_replication_group", id) || inventory.AWSPartition(region) != inventory.AWSPartition(cfg.Region) {
					c.Status = inventory.Incomplete
					continue
				}
				relation := strings.ToLower(aws.ToString(m.Role))
				if relation != "primary" && relation != "secondary" {
					relation = "member"
				}
				r.Links = append(r.Links, inventory.Link{Type: "aws_elasticache_replication_group", Relation: relation, ID: id, Account: account, Region: region})
			}
		}
		return p.Marker, nil
	})
}

func inventoryStorageSearch(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	search := (*opensearchSDKReader)(opensearch.NewFromConfig(cfg))
	partition := inventory.AWSPartition(cfg.Region)
	domain := func(info *searchtypes.DomainInformationContainer, relation string) (inventory.Link, bool) {
		if info == nil || info.AWSDomainInformation == nil {
			return inventory.Link{}, false
		}
		v := info.AWSDomainInformation
		region, owner := aws.ToString(v.Region), aws.ToString(v.OwnerId)
		id := "arn:" + partition + ":es:" + region + ":" + owner + ":domain/" + aws.ToString(v.DomainName)
		return inventory.Link{Type: "aws_opensearch_domain", Relation: relation, ID: id, Account: owner, Region: region}, inventory.AWSPartition(region) == partition && identityID("aws_opensearch_domain", id)
	}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := search.DescribeOutboundConnections(ctx, &opensearch.DescribeOutboundConnectionsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.Connections == nil {
			return nil, errDataShape
		}
		for _, v := range p.Connections {
			id := aws.ToString(v.ConnectionId)
			local, ok := domain(v.LocalDomainInfo, "local-domain")
			if !ok || local.Account != account || local.Region != cfg.Region || !identityID(c.Type, id) {
				c.Status = inventory.Incomplete
				continue
			}
			r := inventory.Resource{ID: id, Name: id, Ownership: "unknown", Links: []inventory.Link{local}, Config: map[string]string{"connection_mode": string(v.ConnectionMode)}}
			if v.ConnectionStatus != nil {
				r.Config["status"] = string(v.ConnectionStatus.StatusCode)
			}
			if remote, ok := domain(v.RemoteDomainInfo, "remote-domain"); ok {
				r.Links = append(r.Links, remote)
			} else {
				c.Status = inventory.Incomplete
			}
			c.Resources = append(c.Resources, r)
		}
		return p.NextToken, nil
	})
}

func inventoryStorageEvents(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	var flags sdkFlags
	db := (*databasemigrationserviceSDKReader)(dms.NewFromConfig(cfg, func(o *dms.Options) { o.Protocol = flags.wrap(o.Protocol) }))
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := db.DescribeEventSubscriptions(ctx, &dms.DescribeEventSubscriptionsInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.EventSubscriptionsList == nil {
			return nil, errDataShape
		}
		for _, v := range p.EventSubscriptionsList {
			id, owner := aws.ToString(v.CustSubscriptionId), aws.ToString(v.CustomerAwsId)
			if id == "" || !validDataAccount(owner) {
				c.Status = inventory.Incomplete
				continue
			}
			source := aws.ToString(v.SourceType)
			r := inventory.Resource{ID: id, Name: id, Ownership: "unknown", Config: map[string]string{"source_type": source, "status": aws.ToString(v.Status)}}
			flags.set(r.Config, "enabled", dmsschemas.EventSubscription_Enabled, len(p.EventSubscriptionsList), v.Enabled)
			if owner != account {
				r.Ownership, r.OwnerAccount = "external", owner
				r.Evidence = []string{"foreign-account"}
			}
			if a, err := arn.Parse(aws.ToString(v.SnsTopicArn)); err == nil && a.Service == "sns" && a.Partition == inventory.AWSPartition(cfg.Region) && a.Region == cfg.Region && validDataAccount(a.AccountID) && a.Resource != "" && !strings.Contains(a.Resource, ":") {
				r.Links = append(r.Links, inventory.Link{Type: "aws_sns_topic", ID: *v.SnsTopicArn, Relation: "topic", Region: a.Region, Account: a.AccountID})
			}
			for _, ref := range v.SourceIdsList {
				if source == "replication-instance" && identityID("aws_dms_replication_instance", ref) {
					dataLink(&r, "event-source", "aws_dms_replication_instance", ref)
				} else if source == "replication-task" && ref != "" {
					r.Dependencies = append(r.Dependencies, ref)
				}
			}
			c.Resources = append(c.Resources, r)
		}
		return p.Marker, nil
	})
}
