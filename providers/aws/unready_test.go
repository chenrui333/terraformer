// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

func skipped(reason importreport.Reason, resourceType string) importreport.Skip {
	return importreport.Skip{Reason: reason, Type: resourceType, Objects: 1}
}

func checkSkips(t *testing.T, skips *importreport.Skips, want ...importreport.Skip) {
	t.Helper()
	if got := skips.All(); !slices.Equal(got, want) {
		t.Errorf("counted %+v, want %+v", got, want)
	}
}

func TestAWSStateReason(t *testing.T) {
	for state, want := range map[string]importreport.Reason{
		"creating": importreport.ReasonNotReady, "UPDATE_IN_PROGRESS": importreport.ReasonNotReady,
		"create-failed": importreport.ReasonNotReady, "DELETE_FAILED": importreport.ReasonNotReady,
		"released": importreport.ReasonDeleted, "released-permanent-failure": importreport.ReasonDeleted,
		"permanent-failure": importreport.ReasonNotReady,
		"ACTIVE":            importreport.ReasonNotReady, "": importreport.ReasonNotReady,
		"deleting": importreport.ReasonDeleted, "PENDING_DELETION": importreport.ReasonDeleted, "delete-complete": importreport.ReasonDeleted, "DELETE_IN_PROGRESS": importreport.ReasonDeleted,
		"INACTIVE": importreport.ReasonDeleted, "DRAINING": importreport.ReasonDeleted,
		"disassociated": importreport.ReasonDeleted, "expired": importreport.ReasonDeleted,
	} {
		if got := awsStateReason(state); got != want {
			t.Errorf("awsStateReason(%q) = %s, want %s", state, got, want)
		}
	}
}

func TestRDSCountsUnreadyObjects(t *testing.T) {
	pages := map[string]string{
		"DescribeDBInstances": `<DBInstances>
			<DBInstance><DBInstanceIdentifier>new</DBInstanceIdentifier><Engine>postgres</Engine><DBInstanceStatus>failed</DBInstanceStatus></DBInstance>
			<DBInstance><DBInstanceIdentifier>old</DBInstanceIdentifier><Engine>postgres</Engine><DBInstanceStatus>deleting</DBInstanceStatus></DBInstance>
			<DBInstance><DBInstanceIdentifier>writer</DBInstanceIdentifier><Engine>aurora-mysql</Engine><DBInstanceStatus>deleting</DBInstanceStatus><DBClusterIdentifier>aurora</DBClusterIdentifier></DBInstance>
			<DBInstance><DBInstanceIdentifier>member</DBInstanceIdentifier><Engine>postgres</Engine><DBInstanceStatus>deleting</DBInstanceStatus><DBClusterIdentifier>multi-az</DBClusterIdentifier></DBInstance>
			<DBInstance><DBInstanceIdentifier>graph</DBInstanceIdentifier><Engine>neptune</Engine><DBInstanceStatus>deleting</DBInstanceStatus></DBInstance>
			<DBInstance><DBInstanceIdentifier>live</DBInstanceIdentifier><Engine>postgres</Engine><DBInstanceStatus>available</DBInstanceStatus>
				<AssociatedRoles><DBInstanceRole><RoleArn>arn:aws:iam::123456789012:role/s3</RoleArn><FeatureName>s3Import</FeatureName><Status>PENDING</Status></DBInstanceRole></AssociatedRoles></DBInstance>
		</DBInstances>`,
		"DescribeDBClusters": `<DBClusters>
			<DBCluster><DBClusterIdentifier>aurora</DBClusterIdentifier><Engine>aurora-mysql</Engine><Status>deleting</Status></DBCluster>
			<DBCluster><DBClusterIdentifier>graphs</DBClusterIdentifier><Engine>neptune</Engine><Status>deleting</Status></DBCluster>
		</DBClusters>`,
	}
	load := func(filters ...string) (*RDSGenerator, *importreport.Skips) {
		g, svc := rdsTestDiscovery(t, pages)
		skips := &importreport.Skips{}
		g.CollectSkips(skips)
		g.SetProviderName("aws")
		if err := g.ParseFilters(filters); err != nil {
			t.Fatal(err)
		}
		if err := g.loadDBInstances(svc); err != nil {
			t.Fatal(err)
		}
		if err := g.loadDBClusters(svc); err != nil {
			t.Fatal(err)
		}
		return g, skips
	}
	g, skips := load()
	if got := rdsTestIdentities(g.Resources); got != "aws_db_instance=live" {
		t.Errorf("resources = %s", got)
	}
	checkSkips(t, skips,
		skipped(importreport.ReasonDeleted, "aws_db_instance"),
		skipped(importreport.ReasonDeleted, "aws_rds_cluster"),
		skipped(importreport.ReasonDeleted, "aws_rds_cluster_instance"),
		skipped(importreport.ReasonNotReady, "aws_db_instance"),
		skipped(importreport.ReasonNotReady, "aws_db_instance_role_association"))

	_, skips = load("db_instance=old", "rds_cluster=other", "rds_cluster_instance=other", "db_instance_role_association=other")
	requested := skipped(importreport.ReasonDeleted, "aws_db_instance")
	requested.Requested = true
	checkSkips(t, skips, requested)
}

func TestElastiCacheCountsUnreadyObjects(t *testing.T) {
	g, svc := elastiCacheTestDiscovery(t, func(action string) (int, string) {
		if action == "DescribeUsers" {
			return 200, `<Users><member><UserId>default</UserId><Status>modifying-failed</Status></member><member><UserId>app</UserId><Status>deleting</Status></member></Users>`
		}
		return 200, `<CacheClusters>
			<CacheCluster><CacheClusterId>sessions-001</CacheClusterId><CacheClusterStatus>deleting</CacheClusterStatus><ReplicationGroupId>sessions</ReplicationGroupId></CacheCluster>
			<CacheCluster><CacheClusterId>pages</CacheClusterId><CacheClusterStatus>create-failed</CacheClusterStatus></CacheCluster>
			<CacheCluster><CacheClusterId>old</CacheClusterId><CacheClusterStatus>deleting</CacheClusterStatus></CacheCluster>
		</CacheClusters>`
	})
	skips := &importreport.Skips{}
	g.CollectSkips(skips)
	if err := g.loadCacheClusters(svc); err != nil {
		t.Fatal(err)
	}
	if err := g.loadUsers(svc); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 0 {
		t.Errorf("resources = %+v", g.Resources)
	}
	checkSkips(t, skips,
		skipped(importreport.ReasonDeleted, "aws_elasticache_cluster"),
		skipped(importreport.ReasonDeleted, "aws_elasticache_user"),
		skipped(importreport.ReasonNotReady, "aws_elasticache_cluster"),
		skipped(importreport.ReasonProviderManaged, "aws_elasticache_user"))
}

func TestECSCountsUnreadyDaemons(t *testing.T) {
	const cluster = ecsTestARN + "cluster/team"
	const daemon = ecsTestARN + "daemon/team/"
	g := ecsDiscovery(t, func(op string, _ map[string]any) string {
		switch op {
		case "ListClusters":
			return `{"clusterArns":["` + cluster + `"]}`
		case "ListDaemons":
			return `{"daemonSummariesList":[{"daemonArn":"` + daemon + `gone","status":"DELETE_IN_PROGRESS"},{"daemonArn":"` + daemon + `rollout","status":"ACTIVE"}]}`
		case "DescribeDaemon":
			return `{"daemon":{"daemonArn":"` + daemon + `rollout","clusterArn":"` + cluster + `","status":"ACTIVE","currentRevisions":[{"arn":"first"},{"arn":"second"}]}}`
		}
		return ""
	}, "Type=ecs_daemon;Name=tags.team;Value=a")
	skips := &importreport.Skips{}
	g.CollectSkips(skips)
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	checkSkips(t, skips,
		skipped(importreport.ReasonDeleted, "aws_ecs_daemon"),
		skipped(importreport.ReasonNotReady, "aws_ecs_daemon"))
}

func TestECSCountsCapacityProviderOnce(t *testing.T) {
	g := ecsDiscovery(t, func(op string, _ map[string]any) string {
		switch op {
		case "ListClusters":
			return `{"clusterArns":["` + ecsTestARN + `cluster/team"]}`
		case "DescribeCapacityProviders": // with and without the cluster
			return `{"capacityProviders":[{"capacityProviderArn":"` + ecsTestARN + `capacity-provider/workers","name":"workers","status":"ACTIVE","updateStatus":"UPDATE_IN_PROGRESS","autoScalingGroupProvider":{"autoScalingGroupArn":"group"}}]}`
		}
		return ""
	}, "Type=ecs_capacity_provider;Name=tags.team;Value=a")
	skips := &importreport.Skips{}
	g.CollectSkips(skips)
	if err := g.settleSkips(g.InitResources); err != nil {
		t.Fatal(err)
	}
	checkSkips(t, skips, skipped(importreport.ReasonNotReady, "aws_ecs_capacity_provider"))
}

func TestRouteTableCountsUnreadyAssociations(t *testing.T) {
	g, skips := RouteTableGenerator{}, &importreport.Skips{}
	g.CollectSkips(skips)
	association := func(id string, state ec2types.RouteTableAssociationStateCode) ec2types.RouteTableAssociation {
		return ec2types.RouteTableAssociation{
			RouteTableAssociationId: &id, SubnetId: aws.String("subnet-" + id),
			AssociationState: &ec2types.RouteTableAssociationState{State: state},
		}
	}
	resources := g.createResourcesFromTables([]ec2types.RouteTable{{
		RouteTableId: aws.String("rtb-1"), OwnerId: aws.String("123456789012"),
		Associations: []ec2types.RouteTableAssociation{
			association("live", ec2types.RouteTableAssociationStateCodeAssociated),
			association("new", ec2types.RouteTableAssociationStateCodeAssociating),
			association("old", ec2types.RouteTableAssociationStateCodeDisassociated),
		},
	}}, "123456789012")
	if len(resources) != 2 {
		t.Errorf("resources = %+v, want the table and one association", resources)
	}
	checkSkips(t, skips,
		skipped(importreport.ReasonDeleted, "aws_route_table_association"),
		skipped(importreport.ReasonNotReady, "aws_route_table_association"))
}
