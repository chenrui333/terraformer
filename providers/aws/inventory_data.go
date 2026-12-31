// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	dms "github.com/aws/aws-sdk-go-v2/service/databasemigrationservice"
	dmsschemas "github.com/aws/aws-sdk-go-v2/service/databasemigrationservice/schemas"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	dynamodbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	"github.com/aws/aws-sdk-go-v2/service/opensearch"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_db_subnet_group", "rds:DescribeDBSubnetGroups", inventoryDataRDS)
	registerInventory("aws_db_parameter_group", "rds:DescribeDBParameterGroups", inventoryDataRDS)
	registerInventory("aws_rds_cluster_parameter_group", "rds:DescribeDBClusterParameterGroups", inventoryDataRDS)
	registerInventory("aws_rds_cluster_instance", "rds:DescribeDBInstances", inventoryDataRDS)
	registerInventory("aws_db_proxy", "rds:DescribeDBProxies", inventoryDataRDS)
	registerInventory("aws_db_proxy_target", "rds:DescribeDBProxies", inventoryDataRDS)
	registerInventory("aws_elasticache_replication_group", "elasticache:DescribeReplicationGroups", inventoryCacheGroups)
	registerInventory("aws_opensearch_domain", "es:ListDomainNames", inventorySearchDomains)
	registerInventory("aws_dynamodb_table", "dynamodb:ListTables", inventoryTables)
	registerInventory("aws_s3_bucket", "s3:ListAllMyBuckets", inventoryDataBuckets)
	registerInventory("aws_s3_bucket_server_side_encryption_configuration", "s3:ListAllMyBuckets", inventoryDataBuckets)
	registerInventory("aws_s3_bucket_replication_configuration", "s3:ListAllMyBuckets", inventoryDataBuckets)
	registerInventory("aws_dms_replication_subnet_group", "dms:DescribeReplicationSubnetGroups", inventoryDataDMS)
	registerInventory("aws_dms_replication_instance", "dms:DescribeReplicationInstances", inventoryDataDMS)
	registerInventory("aws_dms_replication_config", "dms:DescribeReplications", inventoryDataDMS)
}

var errDataShape = errors.New("incomplete inventory metadata")

// A missing ARN leaves the observation visible, but cannot establish ownership.
// Resource prefixes ending in ':' are opaque service IDs, not display names.
type dataScope struct {
	c               *inventory.Collection
	region, account string
}

func (s dataScope) observe(name string, raw *string, service, resource string, ready bool, fields map[string]string) *inventory.Resource {
	id := name
	if s.c.Type == "aws_opensearch_domain" || s.c.Type == "aws_dms_replication_config" {
		id = aws.ToString(raw)
	}
	r := inventory.Resource{ID: id, Name: name, Ownership: "unknown", Config: fields}
	a, err := arn.Parse(aws.ToString(raw))
	matches := a.Resource == resource
	if strings.HasSuffix(resource, ":") {
		matches = strings.HasPrefix(a.Resource, resource) && len(a.Resource) > len(resource)
	}
	valid := err == nil && a.Service == service && a.Region == s.region && a.Partition == inventory.AWSPartition(s.region) && validDataAccount(a.AccountID) && matches
	switch {
	case name == "" || id == "" || aws.ToString(raw) != "" && !valid:
		s.c.Status = inventory.Incomplete
		return &r
	case !valid:
		r.Evidence = []string{inventory.OwnerUnverified}
	case a.AccountID != s.account:
		r.Ownership = "external"
		r.OwnerAccount = a.AccountID
		r.Evidence = []string{"foreign-account"}
	case ready:
		r.Ownership = "account"
		r.Evidence = []string{"caller-account"}
	}
	s.c.Resources = append(s.c.Resources, r)
	return &s.c.Resources[len(s.c.Resources)-1]
}

func dataNetwork(r *inventory.Resource, vpc *string, subnets, groups []string) {
	dataLink(r, "vpc", "aws_vpc", aws.ToString(vpc))
	for _, id := range subnets {
		dataLink(r, "subnet", "aws_subnet", id)
	}
	for _, id := range groups {
		dataLink(r, "security-group", "aws_security_group", id)
	}
}

func dataRole(r *inventory.Resource, raw *string) {
	a, err := arn.Parse(aws.ToString(raw))
	if err == nil && a.Service == "iam" && validDataAccount(a.AccountID) && strings.HasPrefix(a.Resource, "role/") && !strings.HasSuffix(a.Resource, "/") {
		r.Links = append(r.Links, inventory.Link{Type: "aws_iam_role", Relation: "role", ID: a.Resource[strings.LastIndexByte(a.Resource, '/')+1:], Account: a.AccountID, Region: "global"})
	}
}

func inventoryDataRDS(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	db := (*rdsSDKReader)(rds.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	parameterGroup := func(prefix string, name, family, raw *string) {
		n, f := aws.ToString(name), aws.ToString(family)
		isDefault := strings.HasPrefix(n, "default.")
		ready := f != "" && !isDefault && !rdsForeignEngine(family)
		s.observe(n, raw, "rds", prefix+n, ready, map[string]string{"family": f, "default_group": strconv.FormatBool(isDefault)})
	}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		switch c.Type {
		case "aws_db_parameter_group":
			p, err := db.DescribeDBParameterGroups(ctx, &rds.DescribeDBParameterGroupsInput{Marker: token})
			if err != nil {
				return nil, err
			}
			if p.DBParameterGroups == nil {
				return nil, errDataShape
			}
			for _, g := range p.DBParameterGroups {
				parameterGroup("pg:", g.DBParameterGroupName, g.DBParameterGroupFamily, g.DBParameterGroupArn)
			}
			return p.Marker, nil
		case "aws_rds_cluster_parameter_group":
			p, err := db.DescribeDBClusterParameterGroups(ctx, &rds.DescribeDBClusterParameterGroupsInput{Marker: token})
			if err != nil {
				return nil, err
			}
			if p.DBClusterParameterGroups == nil {
				return nil, errDataShape
			}
			for _, g := range p.DBClusterParameterGroups {
				parameterGroup("cluster-pg:", g.DBClusterParameterGroupName, g.DBParameterGroupFamily, g.DBClusterParameterGroupArn)
			}
			return p.Marker, nil
		case "aws_db_subnet_group":
			p, err := db.DescribeDBSubnetGroups(ctx, &rds.DescribeDBSubnetGroupsInput{Marker: token})
			if err != nil {
				return nil, err
			}
			if p.DBSubnetGroups == nil {
				return nil, errDataShape
			}
			for _, g := range p.DBSubnetGroups {
				n := aws.ToString(g.DBSubnetGroupName)
				fields := map[string]string{}
				inventory.SetOptional(fields, "supported_network_types", dataSet(g.SupportedNetworkTypes), false)
				r := s.observe(n, g.DBSubnetGroupArn, "rds", "subgrp:"+n, aws.ToString(g.SubnetGroupStatus) == "Complete" && !strings.HasPrefix(n, "default"), fields)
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
		case "aws_rds_cluster_instance":
			// RDS can reject the entire filter if it contains the retired "aurora" name.
			p, err := db.DescribeDBInstances(ctx, &rds.DescribeDBInstancesInput{Marker: token, Filters: []rdstypes.Filter{{Name: aws.String("engine"), Values: []string{"aurora-mysql", "aurora-postgresql"}}}})
			if err != nil {
				return nil, err
			}
			if p.DBInstances == nil {
				return nil, errDataShape
			}
			for _, v := range p.DBInstances {
				engine := aws.ToString(v.Engine)
				if engine == "" {
					c.Status = inventory.Incomplete
					continue
				}
				if engine != "aurora" && engine != "aurora-mysql" && engine != "aurora-postgresql" {
					continue
				}
				n, cluster := aws.ToString(v.DBInstanceIdentifier), aws.ToString(v.DBClusterIdentifier)
				if cluster == "" {
					c.Status = inventory.Incomplete
					continue
				}
				fields := map[string]string{"engine": engine, "cluster_identifier": cluster, "instance_class": aws.ToString(v.DBInstanceClass), "engine_version": aws.ToString(v.EngineVersion)}
				dataBool(fields, "publicly_accessible", v.PubliclyAccessible)
				dataInt(fields, "promotion_tier", v.PromotionTier, false)
				r := s.observe(n, v.DBInstanceArn, "rds", "db:"+n, aws.ToString(v.DBInstanceStatus) == "available", fields)
				if r.Ownership == "account" && strings.HasPrefix(n, "application-autoscaling-") {
					// Aurora Auto Scaling adds and deletes these readers.
					r.Ownership, r.Evidence = "external", []string{"autoscaling-reader"}
				}
				r.VetControllers(rdsTagMap(v.TagList))
				dataLink(r, "cluster", "aws_rds_cluster", cluster)
				dataInstanceLinks(r, &v)
			}
			return p.Marker, nil
		case "aws_db_proxy", "aws_db_proxy_target":
			p, err := db.DescribeDBProxies(ctx, &rds.DescribeDBProxiesInput{Marker: token})
			if err != nil {
				return nil, err
			}
			if p.DBProxies == nil {
				return nil, errDataShape
			}
			for _, v := range p.DBProxies {
				if c.Type == "aws_db_proxy_target" {
					if err := s.proxyTargets(ctx, db, &v); err != nil {
						c.Status = inventory.Incomplete
						if ctx.Err() != nil || awsCredentialRefreshFailed(err) {
							return nil, err
						}
					}
					continue
				}
				fields := map[string]string{"engine_family": aws.ToString(v.EngineFamily)}
				dataBool(fields, "require_tls", v.RequireTLS)
				dataInt(fields, "idle_client_timeout", v.IdleClientTimeout, false)
				r := s.observe(aws.ToString(v.DBProxyName), v.DBProxyArn, "rds", "db-proxy:", v.Status == "available", fields)
				dataNetwork(r, v.VpcId, v.VpcSubnetIds, v.VpcSecurityGroupIds)
				dataRole(r, v.RoleArn)
			}
			return p.Marker, nil
		}
		return nil, errDataShape
	})
}

// Zone names differ between accounts and regions. Only their number is
// comparable, and only when the response names the zone of every subnet.
func dataZoneCount(fields map[string]string, zones []string, subnets int) {
	if set := dataSet(zones); set != "" && len(zones) == subnets {
		fields["availability_zone_count"] = strconv.Itoa(strings.Count(set, ",") + 1)
	}
}

func inventoryCacheGroups(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	cache := (*elasticacheSDKReader)(elasticache.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := cache.DescribeReplicationGroups(ctx, &elasticache.DescribeReplicationGroupsInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.ReplicationGroups == nil {
			return nil, errDataShape
		}
		for _, g := range p.ReplicationGroups {
			n := aws.ToString(g.ReplicationGroupId)
			fields := map[string]string{"engine": aws.ToString(g.Engine), "multi_az": string(g.MultiAZ)}
			dataBool(fields, "at_rest_encryption_enabled", g.AtRestEncryptionEnabled)
			// The legacy flag can be false even when service-side encryption is on.
			if g.StorageEncryptionType != "" {
				fields["storage_encryption_type"] = string(g.StorageEncryptionType)
			}
			dataBool(fields, "transit_encryption_enabled", g.TransitEncryptionEnabled)
			dataBool(fields, "auth_token_enabled", g.AuthTokenEnabled)
			dataInt(fields, "snapshot_retention_limit", g.SnapshotRetentionLimit, false)
			inventory.SetOptional(fields, "network_type", string(g.NetworkType), false)
			r := s.observe(n, g.ARN, "elasticache", "replicationgroup:"+n, aws.ToString(g.Status) == "available" && g.GlobalReplicationGroupInfo == nil, fields)
			dataCacheTopology(r, &g)
			if info := g.GlobalReplicationGroupInfo; info != nil && r.Ownership != "external" && aws.ToString(info.GlobalReplicationGroupId) != "" {
				r.Links = append(r.Links, inventory.Link{Type: "aws_elasticache_global_replication_group", Relation: "global-group", ID: *info.GlobalReplicationGroupId, Region: "global"})
			}
			dataKey(r, "encryption-key", g.KmsKeyId)
		}
		return p.Marker, nil
	})
}

func inventorySearchDomains(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	search := (*opensearchSDKReader)(opensearch.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	p, err := search.ListDomainNames(ctx, &opensearch.ListDomainNamesInput{})
	if err != nil {
		return err
	}
	if p.DomainNames == nil {
		return errDataShape
	}
	for _, item := range p.DomainNames {
		name := aws.ToString(item.DomainName)
		if name == "" {
			c.Status = inventory.Incomplete
			continue
		}
		out, err := search.DescribeDomain(ctx, &opensearch.DescribeDomainInput{DomainName: item.DomainName})
		if err != nil {
			if ctx.Err() != nil || awsCredentialRefreshFailed(err) {
				return err
			}
			c.Status = inventory.Incomplete
			continue
		}
		v := out.DomainStatus
		if v == nil || aws.ToString(v.DomainName) != name || aws.ToString(v.EngineVersion) == "" {
			c.Status = inventory.Incomplete
			continue
		}
		version := *v.EngineVersion
		// Legacy domains are also representable as aws_elasticsearch_domain.
		ready := strings.HasPrefix(version, "OpenSearch_") && aws.ToBool(v.Created) && !aws.ToBool(v.Deleted) && !aws.ToBool(v.Processing) && !aws.ToBool(v.UpgradeProcessing)
		r := s.observe(name, v.ARN, "es", "domain/"+name, ready, map[string]string{"engine_version": version})
		dataSearchTopology(r, v, cfg.Region)
		if v.VPCOptions != nil {
			dataNetwork(r, v.VPCOptions.VPCId, v.VPCOptions.SubnetIds, v.VPCOptions.SecurityGroupIds)
		}
		if enc := v.EncryptionAtRestOptions; enc != nil {
			dataBool(r.Config, "encrypted", enc.Enabled)
			dataKey(r, "encryption-key", enc.KmsKeyId)
		}
	}
	return nil
}

func inventoryTables(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	db := (*dynamodbSDKReader)(dynamodb.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := db.ListTables(ctx, &dynamodb.ListTablesInput{ExclusiveStartTableName: token})
		if err != nil {
			return nil, err
		}
		if p.TableNames == nil {
			return nil, errDataShape
		}
		for _, name := range p.TableNames {
			if name == "" {
				c.Status = inventory.Incomplete
				continue
			}
			out, err := db.DescribeTable(ctx, &dynamodb.DescribeTableInput{TableName: &name})
			if err != nil {
				if ctx.Err() != nil || awsCredentialRefreshFailed(err) {
					return nil, err
				}
				c.Status = inventory.Incomplete
				continue
			}
			v := out.Table
			if v == nil || aws.ToString(v.TableName) != name {
				c.Status = inventory.Incomplete
				continue
			}
			fields := map[string]string{}
			if v.BillingModeSummary != nil {
				fields["billing_mode"] = string(v.BillingModeSummary.BillingMode)
			} else if p := v.ProvisionedThroughput; p != nil && aws.ToInt64(p.ReadCapacityUnits) > 0 {
				// The summary is omitted until a table first uses on-demand
				// mode, which always reports zero capacity units.
				fields["billing_mode"] = string(dynamodbtypes.BillingModeProvisioned)
			}
			dataBool(fields, "deletion_protection_enabled", v.DeletionProtectionEnabled)
			dataTableFields(fields, v)
			r := s.observe(name, v.TableArn, "dynamodb", "table/"+name, v.TableStatus == "ACTIVE" && len(v.Replicas) == 0 && aws.ToString(v.GlobalTableVersion) == "", fields)
			s.storageReplicas(r, v)
			if v.SSEDescription != nil {
				dataKey(r, "encryption-key", v.SSEDescription.KMSMasterKeyArn)
			}
		}
		return p.LastEvaluatedTableName, nil
	})
}

// Capacity units are not recorded: Application Auto Scaling changes them.
func dataTableFields(fields map[string]string, v *dynamodbtypes.TableDescription) {
	// DescribeTable omits encryption for a table that uses the AWS owned key.
	var encryption string
	if v.SSEDescription != nil {
		encryption = string(v.SSEDescription.SSEType)
	}
	inventory.SetOptional(fields, "sse_type", encryption, v.SSEDescription == nil)
	stream := v.StreamSpecification
	if stream == nil || stream.StreamEnabled != nil && !*stream.StreamEnabled {
		fields["stream_view_type"] = inventory.NotSet
	} else {
		inventory.SetOptional(fields, "stream_view_type", string(stream.StreamViewType), false)
	}
	// The summary appears only once a table has changed class.
	class := dynamodbtypes.TableClassStandard
	if v.TableClassSummary != nil {
		class = v.TableClassSummary.TableClass
	}
	inventory.SetOptional(fields, "table_class", string(class), false)
	fields["global_secondary_index_count"] = strconv.Itoa(len(v.GlobalSecondaryIndexes))
}

func inventoryDataBuckets(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := s3.NewFromConfig(cfg)
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListBuckets(ctx, &s3.ListBucketsInput{BucketRegion: &cfg.Region, ContinuationToken: token, MaxBuckets: aws.Int32(1000)})
		if err != nil {
			return nil, err
		}
		if p.Buckets == nil {
			return nil, errDataShape
		}
		for _, b := range p.Buckets {
			name := aws.ToString(b.Name)
			if name == "" || aws.ToString(b.BucketRegion) != cfg.Region || b.BucketArn != nil && *b.BucketArn != "arn:"+inventory.AWSPartition(cfg.Region)+":s3:::"+name {
				c.Status = inventory.Incomplete
				continue
			}
			// ListBuckets only returns buckets owned by the authenticated sender.
			if c.Type == "aws_s3_bucket" {
				addObservation(c, account, name, name, account, false, nil)
				continue
			}
			if c.Type != "aws_s3_bucket_replication_configuration" {
				if err := inventoryBucketMetadata(ctx, client, c, cfg.Region, account, name); err != nil {
					c.Status = inventory.Incomplete
					if ctx.Err() != nil || awsCredentialRefreshFailed(err) {
						return nil, err
					}
				}
				continue
			}
			out, err := client.GetBucketReplication(ctx, &s3.GetBucketReplicationInput{Bucket: b.Name, ExpectedBucketOwner: &account})
			if err != nil {
				var api smithy.APIError
				if errors.As(err, &api) && api.ErrorCode() == "ReplicationConfigurationNotFoundError" {
					continue
				}
				if ctx.Err() != nil || awsCredentialRefreshFailed(err) {
					return nil, err
				}
				c.Status = inventory.Incomplete
				continue
			}
			rc := out.ReplicationConfiguration
			if rc == nil || len(rc.Rules) == 0 {
				c.Status = inventory.Incomplete
				continue
			}
			r := addObservation(c, account, name, name, account, false, map[string]string{"rule_count": strconv.Itoa(len(rc.Rules))})
			dataLink(r, "source", "aws_s3_bucket", name)
			dataRole(r, rc.Role)
			enabled, kms := 0, 0
			for _, rule := range rc.Rules {
				if rule.Status == "Enabled" {
					enabled++
					if s := rule.SourceSelectionCriteria; s != nil && s.SseKmsEncryptedObjects != nil && s.SseKmsEncryptedObjects.Status == "Enabled" {
						kms++
					}
				}
				if rule.Destination == nil {
					c.Status = inventory.Incomplete
					continue
				}
				// S3 supplies no destination region. A typed link would wrongly
				// inherit the source region, even with an explicit account.
				dest := aws.ToString(rule.Destination.Bucket)
				target, err := arn.Parse(dest)
				if err != nil || target.Service != "s3" || target.Partition != inventory.AWSPartition(cfg.Region) || target.AccountID != "" || target.Region != "" || target.Resource == "" || strings.ContainsAny(target.Resource, "/,:") {
					c.Status = inventory.Incomplete
					continue
				}
				if owner := aws.ToString(rule.Destination.Account); owner != "" {
					if !validDataAccount(owner) {
						c.Status = inventory.Incomplete
						continue
					}
					dest += "," + owner
				}
				r.Dependencies = append(r.Dependencies, dest)
				if enc := rule.Destination.EncryptionConfiguration; enc != nil {
					dataKey(r, "replica-key", enc.ReplicaKmsKeyID)
				}
			}
			r.Config["enabled_rule_count"] = strconv.Itoa(enabled)
			r.Config["kms_source_rule_count"] = strconv.Itoa(kms)
		}
		return p.ContinuationToken, nil
	})
}

// DMS endpoint ARNs contain opaque suffixes, not
// Terraform state IDs. Keep references without fabricating typed graph edges.
func dataDMSReferences(r *inventory.Resource, refs ...*string) {
	for _, ref := range refs {
		a, err := arn.Parse(aws.ToString(ref))
		if err == nil && a.Service == "dms" && validDataAccount(a.AccountID) && strings.HasPrefix(a.Resource, "endpoint:") {
			r.Dependencies = append(r.Dependencies, *ref)
		}
	}
}

func inventoryDataDMS(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	var flags sdkFlags
	db := (*databasemigrationserviceSDKReader)(dms.NewFromConfig(cfg, func(o *dms.Options) { o.Protocol = flags.wrap(o.Protocol) }))
	s := dataScope{c, cfg.Region, account}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		switch c.Type {
		case "aws_dms_replication_subnet_group":
			p, err := db.DescribeReplicationSubnetGroups(ctx, &dms.DescribeReplicationSubnetGroupsInput{Marker: token})
			if err != nil {
				return nil, err
			}
			if p.ReplicationSubnetGroups == nil {
				return nil, errDataShape
			}
			for _, v := range p.ReplicationSubnetGroups {
				n := aws.ToString(v.ReplicationSubnetGroupIdentifier)
				if n == "" {
					c.Status = inventory.Incomplete
					continue
				}
				// The API does not return an owner ARN. Read-only groups may be shared.
				r := inventory.Resource{ID: n, Name: n, Ownership: "unknown", Config: map[string]string{}}
				inventory.SetOptional(r.Config, "supported_network_types", dataSet(v.SupportedNetworkTypes), false)
				if aws.ToBool(v.IsReadOnly) {
					r.Ownership = "external"
					r.Evidence = []string{"read-only"}
				} else if aws.ToString(v.SubnetGroupStatus) != "Complete" {
					r.Evidence = []string{"not-active"}
				}
				dataNetwork(&r, v.VpcId, nil, nil)
				zones := make([]string, 0, len(v.Subnets))
				for _, subnet := range v.Subnets {
					dataLink(&r, "subnet", "aws_subnet", aws.ToString(subnet.SubnetIdentifier))
					if subnet.SubnetAvailabilityZone != nil {
						zones = append(zones, aws.ToString(subnet.SubnetAvailabilityZone.Name))
					}
				}
				dataZoneCount(r.Config, zones, len(v.Subnets))
				c.Resources = append(c.Resources, r)
			}
			return p.Marker, nil
		case "aws_dms_replication_instance":
			p, err := db.DescribeReplicationInstances(ctx, &dms.DescribeReplicationInstancesInput{Marker: token})
			if err != nil {
				return nil, err
			}
			if p.ReplicationInstances == nil {
				return nil, errDataShape
			}
			for _, v := range p.ReplicationInstances {
				fields := map[string]string{"engine_version": aws.ToString(v.EngineVersion), "instance_class": aws.ToString(v.ReplicationInstanceClass)}
				flags.set(fields, "multi_az", dmsschemas.ReplicationInstance_MultiAZ, len(p.ReplicationInstances), v.MultiAZ)
				flags.set(fields, "publicly_accessible", dmsschemas.ReplicationInstance_PubliclyAccessible, len(p.ReplicationInstances), v.PubliclyAccessible)
				if v.AllocatedStorage > 0 {
					fields["allocated_storage"] = strconv.Itoa(int(v.AllocatedStorage))
				}
				r := s.observe(aws.ToString(v.ReplicationInstanceIdentifier), v.ReplicationInstanceArn, "dms", "rep:", aws.ToString(v.ReplicationInstanceStatus) == "available", fields)
				if v.ReplicationSubnetGroup != nil {
					dataLink(r, "subnet-group", "aws_dms_replication_subnet_group", aws.ToString(v.ReplicationSubnetGroup.ReplicationSubnetGroupIdentifier))
				}
				for _, g := range v.VpcSecurityGroups {
					dataLink(r, "security-group", "aws_security_group", aws.ToString(g.VpcSecurityGroupId))
				}
				dataKey(r, "encryption-key", v.KmsKeyId)
			}
			return p.Marker, nil
		case "aws_dms_replication_config":
			// DescribeReplicationConfigs returns table mappings and full settings.
			// DescribeReplications only covers provisioned serverless replications.
			p, err := db.DescribeReplications(ctx, &dms.DescribeReplicationsInput{Marker: token})
			if err != nil {
				return nil, err
			}
			if p.Replications == nil {
				return nil, errDataShape
			}
			c.Status = inventory.Incomplete
			for _, v := range p.Replications {
				r := s.observe(aws.ToString(v.ReplicationConfigIdentifier), v.ReplicationConfigArn, "dms", "replication-config:", false, map[string]string{"replication_type": string(v.ReplicationType)})
				if aws.ToBool(v.IsReadOnly) {
					r.Ownership = "external"
					r.Evidence = []string{"zero-etl-managed"}
				}
				dataDMSReferences(r, v.SourceEndpointArn, v.TargetEndpointArn)
			}
			return p.Marker, nil
		}
		return nil, errDataShape
	})
}
