// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_rds_global_cluster", "rds:DescribeGlobalClusters", inventoryStorageRDS)
	registerInventory("aws_db_snapshot", "rds:DescribeDBSnapshots", inventoryStorageRDS)
	registerInventory("aws_db_cluster_snapshot", "rds:DescribeDBClusterSnapshots", inventoryStorageRDS)
}

// Global group ARNs omit the region. Validate against the signing partition
// without assigning the endpoint region to the group or any of its members.
func (s dataScope) storageGlobal(id string, raw *string, service, prefix string, fields map[string]string) *inventory.Resource {
	r := inventory.Resource{ID: id, Name: id, Config: fields, Ownership: "unknown"}
	a, err := arn.Parse(aws.ToString(raw))
	if id == "" || err != nil || a.Partition != inventory.AWSPartition(s.region) || a.Region != "" || a.Service != service || a.Resource != prefix+id || !validDataAccount(a.AccountID) {
		s.c.Status = inventory.Incomplete
		return nil
	}
	if a.AccountID != s.account {
		r.Ownership, r.OwnerAccount = "external", a.AccountID
		r.Evidence = []string{"foreign-account"}
	}
	s.c.Resources = append(s.c.Resources, r)
	return &s.c.Resources[len(s.c.Resources)-1]
}

func inventoryStorageRDS(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	s := dataScope{c, cfg.Region, account}
	db := (*rdsSDKReader)(rds.NewFromConfig(cfg))
	partition := inventory.AWSPartition(cfg.Region)
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		switch c.Type {
		case "aws_rds_global_cluster":
			p, err := db.DescribeGlobalClusters(ctx, &rds.DescribeGlobalClustersInput{Marker: token})
			if err != nil {
				return nil, err
			}
			if p.GlobalClusters == nil {
				return nil, errDataShape
			}
			for _, g := range p.GlobalClusters {
				if rdsForeignEngine(g.Engine) {
					continue
				}
				fields := storageEngine(g.Engine, g.EngineVersion, g.Status)
				dataBool(fields, "encrypted", g.StorageEncrypted)
				dataBool(fields, "deletion_protection", g.DeletionProtection)
				r := s.storageGlobal(aws.ToString(g.GlobalClusterIdentifier), g.GlobalClusterArn, "rds", "global-cluster:", fields)
				if r == nil {
					continue
				}
				for _, m := range g.GlobalClusterMembers {
					relation := "member"
					if aws.ToBool(m.IsWriter) {
						relation = "writer"
					} else if m.IsWriter != nil {
						relation = "reader"
					}
					raw := aws.ToString(m.DBClusterArn)
					if !strings.HasPrefix(raw, "arn:") || !strings.Contains(raw, ":cluster:") || !storageRDSReference(r, partition, relation, raw, false) {
						c.Status = inventory.Incomplete
					}
				}
			}
			return p.Marker, nil
		case "aws_db_snapshot":
			p, err := db.DescribeDBSnapshots(ctx, &rds.DescribeDBSnapshotsInput{Marker: token, SnapshotType: aws.String("manual")})
			if err != nil {
				return nil, err
			}
			if p.DBSnapshots == nil {
				return nil, errDataShape
			}
			for _, v := range p.DBSnapshots {
				r := s.storageSnapshot(v.DBSnapshotIdentifier, v.DBSnapshotArn, "snapshot:", v.SnapshotType, v.Engine, v.EngineVersion, v.Status, v.Encrypted, v.KmsKeyId, v.SourceDBSnapshotIdentifier)
				if r != nil && identityID("aws_db_instance", aws.ToString(v.DbiResourceId)) {
					dataLink(r, "snapshot-of", "aws_db_instance", *v.DbiResourceId)
				}
			}
			return p.Marker, nil
		case "aws_db_cluster_snapshot":
			p, err := db.DescribeDBClusterSnapshots(ctx, &rds.DescribeDBClusterSnapshotsInput{Marker: token, SnapshotType: aws.String("manual")})
			if err != nil {
				return nil, err
			}
			if p.DBClusterSnapshots == nil {
				return nil, errDataShape
			}
			for _, v := range p.DBClusterSnapshots {
				r := s.storageSnapshot(v.DBClusterSnapshotIdentifier, v.DBClusterSnapshotArn, "cluster-snapshot:", v.SnapshotType, v.Engine, v.EngineVersion, v.Status, v.StorageEncrypted, v.KmsKeyId, v.SourceDBClusterSnapshotArn)
				if r != nil && identityID("aws_rds_cluster", aws.ToString(v.DBClusterIdentifier)) {
					// Snapshot source names can outlive the cluster and be reused.
					r.Links = append(r.Links, inventory.Link{Type: "aws_rds_cluster", Relation: "snapshot-of", ID: *v.DBClusterIdentifier, Inferred: true})
				}
			}
			return p.Marker, nil
		}
		return nil, errDataShape
	})
}

func storageEngine(engine, version, status *string) map[string]string {
	return map[string]string{"engine": aws.ToString(engine), "engine_version": aws.ToString(version), "status": aws.ToString(status)}
}

// Only original, locally scoped snapshots can identify local database sources.
func (s dataScope) storageSnapshot(name, raw *string, prefix string, kind, engine, version, status *string, encrypted *bool, key, source *string) *inventory.Resource {
	id := aws.ToString(name)
	if id == "" || aws.ToString(kind) == "" {
		s.c.Status = inventory.Incomplete
		return nil
	}
	if *kind != "manual" || !rdsSnapshotUserOwned(id, kind) || rdsForeignEngine(engine) {
		return nil
	}
	fields := storageEngine(engine, version, status)
	dataBool(fields, "encrypted", encrypted)
	r := s.observe(id, raw, "rds", prefix+id, false, fields)
	dataKey(r, "encryption-key", key)
	if aws.ToString(source) != "" {
		if !storageRDSReference(r, inventory.AWSPartition(s.region), "copy-source", *source, false) {
			s.c.Status = inventory.Incomplete
		}
		return nil
	}
	if r.Ownership == "external" || aws.ToString(raw) == "" {
		return nil
	}
	return r
}
