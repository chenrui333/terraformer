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
	cachetypes "github.com/aws/aws-sdk-go-v2/service/elasticache/types"
	searchtypes "github.com/aws/aws-sdk-go-v2/service/opensearch/types"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/internal/inventory"
)

// RDS currently supports only the default target group. Query that group
// directly: DescribeDBProxyTargetGroups can also return connection init SQL.
func (s dataScope) proxyTargets(ctx context.Context, db *rdsSDKReader, proxy *rdstypes.DBProxy) error {
	name := aws.ToString(proxy.DBProxyName)
	prefix := "arn:" + inventory.AWSPartition(s.region) + ":rds:" + s.region + ":" + s.account + ":"
	proxyID, ok := strings.CutPrefix(aws.ToString(proxy.DBProxyArn), prefix+"db-proxy:")
	if !ok || proxyID == "" || !identityID("aws_db_proxy", name) {
		return errDataShape
	}
	return inventoryPages(ctx, s.c, func(marker *string) (*string, error) {
		page, err := db.DescribeDBProxyTargets(ctx, &rds.DescribeDBProxyTargetsInput{DBProxyName: proxy.DBProxyName, TargetGroupName: aws.String("default"), Marker: marker})
		if err != nil {
			return nil, err
		}
		if page.Targets == nil {
			return nil, errDataShape
		}
		for _, target := range page.Targets {
			if target.Type == rdstypes.TargetTypeRdsInstance && aws.ToString(target.TrackedClusterId) != "" {
				continue // Member of a registered cluster, not a separate registration.
			}
			id := aws.ToString(target.RdsResourceId)
			key := name + "/default/" + string(target.Type) + "/" + id
			resource := "cluster:" + id
			if target.Type == rdstypes.TargetTypeRdsInstance {
				resource = "db:" + id
			}
			if !identityID(s.c.Type, key) || target.TargetArn != nil && *target.TargetArn != prefix+resource {
				s.c.Status = inventory.Incomplete
				continue
			}
			r := inventory.Resource{ID: key, Name: id, Ownership: "unknown", Config: map[string]string{"target_type": string(target.Type)}}
			dataLink(&r, "proxy", "aws_db_proxy", name)
			if target.Type == rdstypes.TargetTypeRdsInstance {
				// RdsResourceId is a DB name, not the DBI resource ID in state.
				ref := id
				if target.TargetArn != nil {
					ref = *target.TargetArn
				}
				r.Dependencies = []string{ref}
			} else {
				dataLink(&r, "target", "aws_rds_cluster", id)
			}
			s.c.Resources = append(s.c.Resources, r)
		}
		return page.Marker, nil
	})
}

func dataCacheTopology(r *inventory.Resource, g *cachetypes.ReplicationGroup) {
	fields := r.Config
	dataBool(fields, "cluster_enabled", g.ClusterEnabled)
	if g.ClusterMode != "" {
		fields["cluster_mode"] = string(g.ClusterMode)
	}
	if g.AutomaticFailover != "" {
		fields["automatic_failover"] = string(g.AutomaticFailover)
	}
	if g.CacheNodeType != nil {
		fields["node_type"] = *g.CacheNodeType
	}
	if g.NodeGroups != nil {
		fields["shard_count"] = strconv.Itoa(len(g.NodeGroups))
	}
	if g.MemberClusters != nil {
		fields["member_count"] = strconv.Itoa(len(g.MemberClusters))
		for _, id := range g.MemberClusters {
			dataLink(r, "member", "aws_elasticache_cluster", id)
		}
	}
	if info := g.GlobalReplicationGroupInfo; info == nil {
		fields["global_role"] = inventory.NotSet
	} else if info.GlobalReplicationGroupMemberRole != nil {
		fields["global_role"] = *info.GlobalReplicationGroupMemberRole
	}
}

func dataSearchTopology(r *inventory.Resource, domain *searchtypes.DomainStatus, region string) {
	fields := r.Config
	count := func(field string, n *int32) {
		if n != nil {
			fields[field] = strconv.Itoa(int(*n))
		}
	}
	if c := domain.ClusterConfig; c != nil {
		count("instance_count", c.InstanceCount)
		if c.InstanceType != "" {
			fields["instance_type"] = string(c.InstanceType)
		}
		// Counts apply only while the matching feature is turned on.
		disabled := func(enabled *bool) bool { return enabled != nil && !*enabled }
		dataBool(fields, "dedicated_master_enabled", c.DedicatedMasterEnabled)
		inventory.SetOptional(fields, "dedicated_master_count", "", disabled(c.DedicatedMasterEnabled))
		count("dedicated_master_count", c.DedicatedMasterCount)
		dataBool(fields, "zone_awareness_enabled", c.ZoneAwarenessEnabled)
		inventory.SetOptional(fields, "availability_zone_count", "", disabled(c.ZoneAwarenessEnabled))
		if c.ZoneAwarenessConfig != nil {
			count("availability_zone_count", c.ZoneAwarenessConfig.AvailabilityZoneCount)
		}
		dataBool(fields, "multi_az_with_standby_enabled", c.MultiAZWithStandbyEnabled)
	}
	if ebs := domain.EBSOptions; ebs != nil {
		instanceStore := ebs.EBSEnabled != nil && !*ebs.EBSEnabled
		inventory.SetOptional(fields, "ebs_volume_type", string(ebs.VolumeType), instanceStore)
		dataInt(fields, "ebs_volume_size", ebs.VolumeSize, instanceStore)
		// Only gp3 and provisioned volumes have an IOPS setting.
		dataInt(fields, "ebs_iops", ebs.Iops, instanceStore || ebs.VolumeType == searchtypes.VolumeTypeGp2 || ebs.VolumeType == searchtypes.VolumeTypeStandard)
	}
	if security := domain.AdvancedSecurityOptions; security != nil {
		dataBool(fields, "advanced_security_enabled", security.Enabled)
	}
	// Log group ARNs stay out. An omitted or disabled type is not published. A
	// type without a flag could be either, so the whole set stays unknown.
	var logs []string
	known := true
	for kind, option := range domain.LogPublishingOptions {
		known = known && option.Enabled != nil
		if aws.ToBool(option.Enabled) {
			logs = append(logs, kind)
		}
	}
	if known {
		inventory.SetOptional(fields, "enabled_log_types", dataSet(logs), len(logs) == 0)
	}
	if enc := domain.NodeToNodeEncryptionOptions; enc != nil {
		dataBool(fields, "node_to_node_encryption", enc.Enabled)
	}
	if ep := domain.DomainEndpointOptions; ep != nil {
		dataBool(fields, "enforce_https", ep.EnforceHTTPS)
		if ep.TLSSecurityPolicy != "" {
			fields["tls_policy"] = string(ep.TLSSecurityPolicy)
		}
		id := aws.ToString(ep.CustomEndpointCertificateArn)
		if aws.ToBool(ep.CustomEndpointEnabled) && identityID("aws_acm_certificate", id) {
			a, err := arn.Parse(id)
			if err == nil && a.Region == region && a.Partition == inventory.AWSPartition(region) {
				r.Links = append(r.Links, inventory.Link{Type: "aws_acm_certificate", Relation: "certificate", ID: id, Account: a.AccountID, Region: region})
			}
		}
	}
}

func dataBucketEncryption(ctx context.Context, client *s3.Client, c *inventory.Collection, account, name string) error {
	out, err := client.GetBucketEncryption(ctx, &s3.GetBucketEncryptionInput{Bucket: &name, ExpectedBucketOwner: &account})
	if err != nil {
		var api smithy.APIError
		if errors.As(err, &api) && api.ErrorCode() == "ServerSideEncryptionConfigurationNotFoundError" {
			return nil
		}
		return err
	}
	config := out.ServerSideEncryptionConfiguration
	if config == nil || len(config.Rules) != 1 {
		return errDataShape
	}
	rule := config.Rules[0]
	enc := rule.ApplyServerSideEncryptionByDefault
	if enc == nil || enc.SSEAlgorithm == "" {
		return errDataShape
	}
	// Effective SSE-S3 can be an AWS default, not a managed configuration.
	r := inventory.Resource{ID: name, Name: name, Ownership: "unknown", Config: map[string]string{"algorithm": string(enc.SSEAlgorithm)}}
	dataBool(r.Config, "bucket_key_enabled", rule.BucketKeyEnabled)
	dataLink(&r, "bucket", "aws_s3_bucket", name)
	dataKey(&r, "encryption-key", enc.KMSMasterKeyID)
	c.Resources = append(c.Resources, r)
	return nil
}
