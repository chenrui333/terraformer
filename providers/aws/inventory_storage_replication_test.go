// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

func TestStorageReplicaConsumers(t *testing.T) {
	const source = "arn:aws:rds:us-west-2:123456789012:db:primary"
	r := inventory.Resource{ID: "db-ABCDEFGHIJKLMNOPQRSTUVWXYZ", Name: "copy", Ownership: "account", Config: map[string]string{
		"engine": "mysql", "engine_version": "8", "instance_class": "db.m6g.large", "encrypted": "true",
		"multi_az": "true", "storage_type": "gp3", "parameter_group": "app", "option_group": "app",
		"backup_retention_period": "7", "deletion_protection": "true", "publicly_accessible": "false",
		"auto_minor_version_upgrade": "true", "iam_database_authentication_enabled": "false",
		"allocated_storage": "100", "max_allocated_storage": "(not set)", "iops": "3000",
		"network_type": "IPV4", "enabled_log_exports": "error",
	}}
	dataInstanceLinks(&r, &rdstypes.DBInstance{
		DBInstanceArn:                         aws.String("arn:aws:rds:us-east-1:123456789012:db:copy"),
		ReadReplicaSourceDBInstanceIdentifier: aws.String(source),
		ReadReplicaDBInstanceIdentifiers:      []string{"zulu", "orders"},
	})
	s := inventory.Snapshot{Version: 1, Provider: "aws", Region: "us-east-1", Account: "123456789012", Collections: []inventory.Collection{
		{Type: "aws_db_instance", Status: inventory.Complete, Resources: []inventory.Resource{r}},
		{Type: "aws_rds_cluster", Status: inventory.Complete, Resources: []inventory.Resource{{ID: "orders", Ownership: "account"}}},
	}}
	if err := s.Normalize(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "empty.json")
	if err := os.WriteFile(path, []byte(`{"version":4,"resources":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	a, err := adoption.CompareSnapshot(s, []string{path}, []string{"1:aws:123456789012:us-east-1"}, nil, "")
	if err != nil || len(a.Findings) != 2 || a.Findings[0].Type != "aws_db_instance" || a.Findings[0].Status != "unmanaged" {
		t.Errorf("standalone replica classified as an Aurora member: %+v, %v", a, err)
	}
	g, err := relationships.Build([]inventory.Snapshot{s}, nil, "", false)
	if err != nil || g.Edges.Len() != 0 {
		t.Errorf("unexpected graph edge to an unrelated cluster: %+v, %v", g, err)
	}
	if r.Config["replica_source"] != source || r.Config["read_replicas"] != "orders,zulu" {
		t.Error("lost replica metadata")
	}
	checkParity := func(left, right inventory.Snapshot) {
		t.Helper()
		c, err := comparison.CompareSnapshots(left, right, nil)
		if err != nil || len(c.Findings) != 0 || len(c.Migration) != 2 || c.Migration[0].Configuration.Unobserved != 0 {
			t.Errorf("standalone replica comparison: %+v, %v", c, err)
		}
	}
	checkParity(s, s)
	// A v1 scan before replica metadata (or a DB without replicas) must
	// still have complete configuration parity.
	prior := s
	prior.Collections = slices.Clone(s.Collections)
	prior.Collections[0].Resources = slices.Clone(s.Collections[0].Resources)
	fields := maps.Clone(r.Config)
	delete(fields, "replica_source")
	delete(fields, "read_replicas")
	prior.Collections[0].Resources[0].Config = fields
	checkParity(prior, s)
	checkParity(prior, prior)
}

func TestStorageAutomatedCopySource(t *testing.T) {
	for _, id := range []string{"snapshot:rds:orders-2026-01-02-03-04", "cluster-snapshot:awsbackup:job-1"} {
		raw := "arn:aws:rds:us-west-2:123456789012:" + id
		r := inventory.Resource{}
		if !storageRDSReference(&r, "aws", "copy-source", raw, false) || !slices.Equal(r.Dependencies, []string{raw}) || len(r.Links) != 0 {
			t.Errorf("copy provenance lost or matched to a manual snapshot: %+v", r)
		}
	}
}
