// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func storageRDSReference(r *inventory.Resource, partition, relation, raw string, localCluster bool) bool {
	if raw == "" {
		return false
	}
	if !strings.HasPrefix(raw, "arn:") {
		if localCluster {
			dataLink(r, relation, "aws_rds_cluster", raw)
		} else {
			r.Dependencies = append(r.Dependencies, raw)
		}
		return true
	}
	a, err := arn.Parse(raw)
	if err != nil || a.Service != "rds" || a.Partition != partition || inventory.AWSPartition(a.Region) != partition || !validDataAccount(a.AccountID) {
		return false
	}
	prefix, id, ok := strings.Cut(a.Resource, ":")
	if !ok || id == "" || localCluster && prefix != "cluster" || relation == "copy-source" && prefix != "snapshot" && prefix != "cluster-snapshot" {
		return false
	}
	var kind string
	switch prefix {
	case "cluster":
		kind = "aws_rds_cluster"
	case "snapshot", "cluster-snapshot":
		// These can be copied but aren't manual snapshots with state IDs.
		if (strings.HasPrefix(id, "rds:") || strings.HasPrefix(id, "awsbackup:")) && !strings.HasSuffix(id, ":") {
			r.Dependencies = append(r.Dependencies, raw)
			return true
		}
		kind = "aws_db_snapshot"
		if prefix == "cluster-snapshot" {
			kind = "aws_db_cluster_snapshot"
		}
	case "db":
		r.Dependencies = append(r.Dependencies, raw)
		return true
	default:
		return false
	}
	spec, _ := inventory.Lookup(kind)
	if !spec.StateID.MatchString(id) {
		return false
	}
	r.Links = append(r.Links, inventory.Link{Type: kind, Relation: relation, ID: id, Region: a.Region, Account: a.AccountID})
	return true
}

func storageInstanceReplication(r *inventory.Resource, v *rdstypes.DBInstance) {
	a, _ := arn.Parse(aws.ToString(v.DBInstanceArn))
	storageRDSReference(r, a.Partition, "replica-source", aws.ToString(v.ReadReplicaSourceDBClusterIdentifier), true)
	for _, id := range v.ReadReplicaDBClusterIdentifiers {
		storageRDSReference(r, a.Partition, "replica", id, true)
	}

	// DB names and ARNs aren't db- resource IDs. Scalar dependencies on
	// aws_db_instance mean cluster membership to all legacy consumers.
	// Keep replica identifiers as optional metadata, not parity fields.
	if source := aws.ToString(v.ReadReplicaSourceDBInstanceIdentifier); storageDBReference(source, a.Partition) {
		r.Config["replica_source"] = source
	}
	replicas := slices.DeleteFunc(v.ReadReplicaDBInstanceIdentifiers, func(id string) bool {
		return !storageDBReference(id, a.Partition)
	})
	if len(replicas) != 0 {
		slices.Sort(replicas)
		r.Config["read_replicas"] = strings.Join(replicas, ",")
	}
}

func storageDBReference(raw, partition string) bool {
	if !strings.Contains(raw, ":") {
		return raw != ""
	}
	a, err := arn.Parse(raw)
	return err == nil && a.Service == "rds" && a.Partition == partition && inventory.AWSPartition(a.Region) == partition &&
		validDataAccount(a.AccountID) && strings.HasPrefix(a.Resource, "db:") && len(a.Resource) > len("db:")
}

func storageClusterReplication(r *inventory.Resource, v *rdstypes.DBCluster) {
	if id := aws.ToString(v.GlobalClusterIdentifier); id != "" {
		r.Links = append(r.Links, inventory.Link{Type: "aws_rds_global_cluster", Relation: "global-cluster", ID: id, Region: "global"})
	}
	a, _ := arn.Parse(aws.ToString(v.DBClusterArn))
	storageRDSReference(r, a.Partition, "replica-source", aws.ToString(v.ReplicationSourceIdentifier), false)
	for _, id := range v.ReadReplicaIdentifiers {
		storageRDSReference(r, a.Partition, "replica", id, false)
	}
}
