// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

// A DB instance name (even inside an ARN) is not its db- resource ID.
// Preserve such references without resolving them against local state.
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
	if !ok || id == "" {
		return false
	}
	var kind string
	switch prefix {
	case "cluster":
		kind = "aws_rds_cluster"
	case "snapshot":
		kind = "aws_db_snapshot"
	case "cluster-snapshot":
		kind = "aws_db_cluster_snapshot"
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
	storageRDSReference(r, a.Partition, "replica-source", aws.ToString(v.ReadReplicaSourceDBInstanceIdentifier), false)
	for _, id := range v.ReadReplicaDBClusterIdentifiers {
		storageRDSReference(r, a.Partition, "replica", id, true)
	}
	for _, id := range v.ReadReplicaDBInstanceIdentifiers {
		storageRDSReference(r, a.Partition, "replica", id, false)
	}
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
