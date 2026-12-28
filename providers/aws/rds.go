// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var RDSAllowEmptyValues = []string{"tags."}

type RDSGenerator struct {
	AWSService
	docDB, neptune *engineOwner    // What the docdb and neptune services import.
	subnets        map[string]bool // Used by RDS clusters and instances.
}

// foreign reports what the docdb or the neptune service imports.
func (g *RDSGenerator) foreign(owns func(*engineOwner) bool) bool {
	return g.docDB != nil && owns(g.docDB) || g.neptune != nil && owns(g.neptune)
}

// engineClusters lists the clusters of one database engine.
func engineClusters(svc rds.DescribeDBClustersAPIClient, engine string) ([]rdstypes.DBCluster, error) {
	var clusters []rdstypes.DBCluster
	p := rds.NewDescribeDBClustersPaginator(svc, &rds.DescribeDBClustersInput{Filters: engineFilter(engine)})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return nil, err
		}
		for _, cluster := range page.DBClusters {
			if StringValue(cluster.Engine) == engine {
				clusters = append(clusters, cluster)
			}
		}
	}
	return clusters, nil
}

func engineFilter(engine string) []rdstypes.Filter {
	return []rdstypes.Filter{{Name: aws.String("engine"), Values: []string{engine}}}
}

// An engineOwner knows which objects without an engine belong to the clusters of
// one engine: subnet groups and event subscriptions.
type engineOwner struct {
	clusters, instances, subnets map[string]bool
}

func newEngineOwner(clusters ...rdstypes.DBCluster) *engineOwner {
	owner := &engineOwner{map[string]bool{}, map[string]bool{}, map[string]bool{}}
	for _, cluster := range clusters {
		owner.add(cluster)
	}
	return owner
}

func (o *engineOwner) add(cluster rdstypes.DBCluster) {
	o.clusters[StringValue(cluster.DBClusterIdentifier)] = true
	for _, member := range cluster.DBClusterMembers {
		o.instances[StringValue(member.DBInstanceIdentifier)] = true
	}
	// The neptune service never imports the default group, so rds keeps it.
	if group := StringValue(cluster.DBSubnetGroup); StringValue(cluster.Engine) != neptuneEngine || !neptuneDefaultSubnetGroup(group) {
		o.subnets[group] = true
	}
}

// ownsSubscription reports whether a subscription names only clusters or
// instances of this engine. The rds service has all others.
func (o *engineOwner) ownsSubscription(subscription rdstypes.EventSubscription) bool {
	var owned map[string]bool
	switch StringValue(subscription.SourceType) {
	case "db-cluster":
		owned = o.clusters
	case "db-instance":
		owned = o.instances
	}
	for _, id := range subscription.SourceIdsList {
		if !owned[id] {
			return false
		}
	}
	return owned != nil && len(subscription.SourceIdsList) != 0
}

func rdsStatusImportable(status string) bool {
	switch strings.ToLower(status) {
	case "deleting", "creating", "failed", "migration-failed":
		return false
	}
	return status != ""
}

// The RDS API also lists DocumentDB and Neptune objects. Their engines are
// rejected by the RDS resources, and the docdb and neptune services own them.
// Parameter group families carry the engine name as a prefix.
func rdsForeignEngine(engine *string) bool {
	name := StringValue(engine)
	return strings.HasPrefix(name, "docdb") || strings.HasPrefix(name, "neptune")
}

// RDS and AWS Backup create, retain and delete their own snapshots. Colons are
// reserved for service names such as rds:orders-2024-01-02 and awsbackup:job-1.
func rdsSnapshotUserOwned(id string, snapshotType *string) bool {
	switch StringValue(snapshotType) {
	case "automated", "awsbackup":
		return false
	}
	return id != "" && !strings.Contains(id, ":")
}

func (g *RDSGenerator) loadDBClusters(svc *rdsSDKReader) error {
	g.docDB, g.neptune, g.subnets = newEngineOwner(), newEngineOwner(), map[string]bool{}
	p := rds.NewDescribeDBClustersPaginator(svc, &rds.DescribeDBClustersInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeDBClusters", page.Marker, false); err != nil {
			return err
		}
		for _, cluster := range page.DBClusters {
			switch StringValue(cluster.Engine) {
			case docDBEngine:
				g.docDB.add(cluster)
			case neptuneEngine:
				g.neptune.add(cluster)
			default:
				g.subnets[StringValue(cluster.DBSubnetGroup)] = true
			}
			g.countUnready(rdsForeignEngine(cluster.Engine) || rdsStatusImportable(StringValue(cluster.Status)), "aws_rds_cluster", StringValue(cluster.DBClusterIdentifier), awsStateReason(StringValue(cluster.Status)))
			if StringValue(cluster.DBClusterIdentifier) == "" || rdsForeignEngine(cluster.Engine) ||
				!rdsStatusImportable(StringValue(cluster.Status)) {
				continue
			}
			g.addRDSCluster(cluster)
		}
	}
	return nil
}

func (g *RDSGenerator) loadDBClusterParameterGroups(svc *rdsSDKReader) error {
	p := rds.NewDescribeDBClusterParameterGroupsPaginator(svc, &rds.DescribeDBClusterParameterGroupsInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return g.optionalPageError(err, len(seen) == 0, "aws_rds_cluster_parameter_group")
		}
		if err := seen.check("DescribeDBClusterParameterGroups", page.Marker, false); err != nil {
			return err
		}
		for _, parameterGroup := range page.DBClusterParameterGroups {
			resourceName := StringValue(parameterGroup.DBClusterParameterGroupName)
			if resourceName == "" || strings.Contains(resourceName, ".") || rdsForeignEngine(parameterGroup.DBParameterGroupFamily) {
				continue // skip default parameter groups like default.aurora-mysql8.0
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				resourceName,
				resourceName,
				"aws_rds_cluster_parameter_group",
				"aws",
				map[string]string{
					"name": resourceName,
				},
				RDSAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func (g *RDSGenerator) loadDBClusterEndpoints(svc *rdsSDKReader) error {
	p := rds.NewDescribeDBClusterEndpointsPaginator(svc, &rds.DescribeDBClusterEndpointsInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return g.optionalPageError(err, len(seen) == 0, "aws_rds_cluster_endpoint")
		}
		if err := seen.check("DescribeDBClusterEndpoints", page.Marker, false); err != nil {
			return err
		}
		for _, endpoint := range page.DBClusterEndpoints {
			endpointID := StringValue(endpoint.DBClusterEndpointIdentifier)
			clusterID := StringValue(endpoint.DBClusterIdentifier)
			if g.foreign(func(owner *engineOwner) bool { return owner.clusters[clusterID] }) {
				continue // The neptune service lists it.
			}
			status := StringValue(endpoint.Status)
			g.countUnready(StringValue(endpoint.EndpointType) != "CUSTOM" || status == "available", "aws_rds_cluster_endpoint", endpointID, awsStateReason(status))
			if endpointID == "" || clusterID == "" || !rdsCustomClusterEndpoint(endpoint) {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				endpointID,
				rdsResourceName(clusterID, endpointID),
				"aws_rds_cluster_endpoint",
				"aws",
				map[string]string{
					"cluster_endpoint_identifier": endpointID,
					"cluster_identifier":          clusterID,
				},
				RDSAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func (g *RDSGenerator) loadDBClusterSnapshots(svc *rdsSDKReader) error {
	p := rds.NewDescribeDBClusterSnapshotsPaginator(svc, &rds.DescribeDBClusterSnapshotsInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeDBClusterSnapshots", page.Marker, false); err != nil {
			return err
		}
		for _, snapshot := range page.DBClusterSnapshots {
			resourceName := StringValue(snapshot.DBClusterSnapshotIdentifier)
			if rdsForeignEngine(snapshot.Engine) || !rdsSnapshotUserOwned(resourceName, snapshot.SnapshotType) {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				resourceName,
				resourceName,
				"aws_db_cluster_snapshot",
				"aws",
				RDSAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *RDSGenerator) loadDBProxies(svc *rdsSDKReader) error {
	p := rds.NewDescribeDBProxiesPaginator(svc, &rds.DescribeDBProxiesInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeDBProxies", page.Marker, false); err != nil {
			return err
		}
		for _, db := range page.DBProxies {
			resourceName := StringValue(db.DBProxyName)
			g.countUnready(rdsStatusImportable(string(db.Status)), "aws_db_proxy", resourceName, awsStateReason(string(db.Status)))
			if resourceName == "" || !rdsStatusImportable(string(db.Status)) {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				resourceName,
				resourceName,
				"aws_db_proxy",
				"aws",
				RDSAllowEmptyValues,
			))
			if err := g.loadDBProxyTargetGroups(svc, resourceName); err != nil {
				return fmt.Errorf("describe DB proxy target groups: %w", err)
			}
			if err := g.loadDBProxyEndpoints(svc, resourceName); err != nil {
				return fmt.Errorf("describe DB proxy endpoints: %w", err)
			}
		}
	}
	return nil
}

func (g *RDSGenerator) loadDBProxyTargetGroups(svc *rdsSDKReader, proxyName string) error {
	wantTargets := awsIDFiltersMatch(g.Filter, "db_proxy_target", func(id string) bool {
		return strings.HasPrefix(id, proxyName+"/")
	})
	if !wantTargets && !awsIDFiltersMatch(g.Filter, "db_proxy_default_target_group", func(id string) bool { return id == proxyName }) {
		return nil
	}
	p := rds.NewDescribeDBProxyTargetGroupsPaginator(svc, &rds.DescribeDBProxyTargetGroupsInput{
		DBProxyName: aws.String(proxyName),
	})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return g.optionalPageError(err, len(seen) == 0, "aws_db_proxy_default_target_group")
		}
		if err := seen.check("DescribeDBProxyTargetGroups", page.Marker, false); err != nil {
			return err
		}
		for _, targetGroup := range page.TargetGroups {
			targetGroupName := StringValue(targetGroup.TargetGroupName)
			if targetGroupName == "" {
				continue
			}
			if rdsDefaultDBProxyTargetGroup(targetGroup) {
				g.Resources = append(g.Resources, terraformutils.NewResource(
					proxyName,
					rdsResourceName(proxyName, targetGroupName),
					"aws_db_proxy_default_target_group",
					"aws",
					map[string]string{
						"db_proxy_name": proxyName,
					},
					RDSAllowEmptyValues,
					map[string]interface{}{},
				))
			}
			if !wantTargets {
				continue
			}
			if err := g.loadDBProxyTargets(svc, proxyName, targetGroupName); err != nil {
				return fmt.Errorf("describe DB proxy targets: %w", err)
			}
		}
	}
	return nil
}

func (g *RDSGenerator) loadDBProxyTargets(svc *rdsSDKReader, proxyName, targetGroupName string) error {
	p := rds.NewDescribeDBProxyTargetsPaginator(svc, &rds.DescribeDBProxyTargetsInput{
		DBProxyName:     aws.String(proxyName),
		TargetGroupName: aws.String(targetGroupName),
	})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return g.optionalPageError(err, len(seen) == 0, "aws_db_proxy_target")
		}
		if err := seen.check("DescribeDBProxyTargets", page.Marker, false); err != nil {
			return err
		}
		for _, target := range page.Targets {
			rdsResourceID := StringValue(target.RdsResourceId)
			targetType := string(target.Type)
			if rdsResourceID == "" || targetType == "" {
				continue
			}
			// Registering a cluster makes RDS list its members as instance
			// targets. Only the tracked cluster itself was registered.
			if target.Type == rdstypes.TargetTypeRdsInstance && StringValue(target.TrackedClusterId) != "" {
				continue
			}
			attributes := map[string]string{
				"db_proxy_name":     proxyName,
				"target_group_name": targetGroupName,
			}
			if target.Type == rdstypes.TargetTypeRdsInstance {
				attributes["db_instance_identifier"] = rdsResourceID
			} else {
				attributes["db_cluster_identifier"] = rdsResourceID
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				rdsDBProxyTargetImportID(proxyName, targetGroupName, targetType, rdsResourceID),
				rdsResourceName(proxyName, targetGroupName, targetType, rdsResourceID),
				"aws_db_proxy_target",
				"aws",
				attributes,
				RDSAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func (g *RDSGenerator) loadDBProxyEndpoints(svc *rdsSDKReader, proxyName string) error {
	if !awsIDFiltersMatch(g.Filter, "db_proxy_endpoint", func(id string) bool { return strings.HasPrefix(id, proxyName+"/") }) {
		return nil
	}
	p := rds.NewDescribeDBProxyEndpointsPaginator(svc, &rds.DescribeDBProxyEndpointsInput{
		DBProxyName: aws.String(proxyName),
	})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return g.optionalPageError(err, len(seen) == 0, "aws_db_proxy_endpoint")
		}
		if err := seen.check("DescribeDBProxyEndpoints", page.Marker, false); err != nil {
			return err
		}
		for _, endpoint := range page.DBProxyEndpoints {
			endpointName := StringValue(endpoint.DBProxyEndpointName)
			g.countUnready(StringValue(endpoint.DBProxyName) != proxyName || rdsDefaultDBProxyEndpoint(endpoint) || rdsStatusImportable(string(endpoint.Status)), "aws_db_proxy_endpoint", rdsDBProxyEndpointImportID(proxyName, endpointName), awsStateReason(string(endpoint.Status)))
			if endpointName == "" || StringValue(endpoint.DBProxyName) != proxyName ||
				rdsDefaultDBProxyEndpoint(endpoint) || !rdsStatusImportable(string(endpoint.Status)) {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				rdsDBProxyEndpointImportID(proxyName, endpointName),
				rdsResourceName(proxyName, endpointName),
				"aws_db_proxy_endpoint",
				"aws",
				map[string]string{
					"db_proxy_endpoint_name": endpointName,
					"db_proxy_name":          proxyName,
				},
				RDSAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func (g *RDSGenerator) loadDBInstances(svc *rdsSDKReader) error {
	p := rds.NewDescribeDBInstancesPaginator(svc, &rds.DescribeDBInstancesInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeDBInstances", page.Marker, false); err != nil {
			return err
		}
		for _, db := range page.DBInstances {
			resourceName := StringValue(db.DBInstanceIdentifier)
			if group := db.DBSubnetGroup; group != nil && !rdsForeignEngine(db.Engine) && g.subnets != nil {
				g.subnets[StringValue(group.DBSubnetGroupName)] = true
			}
			if !rdsForeignEngine(db.Engine) && !rdsStatusImportable(StringValue(db.DBInstanceStatus)) {
				// Members of a Multi-AZ DB cluster are never imported.
				if StringValue(db.DBClusterIdentifier) == "" {
					g.countUnready(false, "aws_db_instance", resourceName, awsStateReason(StringValue(db.DBInstanceStatus)))
				} else if strings.HasPrefix(StringValue(db.Engine), "aurora") {
					g.countUnready(false, "aws_rds_cluster_instance", resourceName, awsStateReason(StringValue(db.DBInstanceStatus)))
				}
			}
			if resourceName == "" || rdsForeignEngine(db.Engine) || !rdsStatusImportable(StringValue(db.DBInstanceStatus)) {
				continue
			}
			if clusterID := StringValue(db.DBClusterIdentifier); clusterID != "" {
				// Multi-AZ DB clusters create and replace their own members;
				// only Aurora members are individually managed.
				if strings.HasPrefix(StringValue(db.Engine), "aurora") {
					g.Resources = append(g.Resources, newRDSClusterInstanceResource(resourceName, clusterID))
				}
				continue
			}
			g.Resources = append(g.Resources, newRDSInstanceResource(db))
			g.addDBInstanceRoleAssociations(resourceName, db.AssociatedRoles)
		}
	}
	return nil
}

// Provider read never sets the deletion settings, the RDS-managed password flag
// or a cluster replication source, so discovery records them. Final snapshots
// stay enabled, unlike the provider importer, which turns them off.
func newRDSInstanceResource(db rdstypes.DBInstance) terraformutils.Resource {
	name := StringValue(db.DBInstanceIdentifier)
	attributes := map[string]string{
		"apply_immediately":        "false",
		"delete_automated_backups": "true",
		"skip_final_snapshot":      "false",
	}
	if db.MasterUserSecret != nil {
		attributes["manage_master_user_password"] = "true"
	}
	// A same-region source is reported by name, but a replica with a subnet
	// group must configure the ARN. Provider read retains a seeded ARN.
	if source := StringValue(db.ReadReplicaSourceDBInstanceIdentifier); source != "" {
		if !strings.HasPrefix(source, "arn:") {
			source = strings.TrimSuffix(StringValue(db.DBInstanceArn), name) + source
		}
		attributes["replicate_source_db"] = source
	}
	if source := StringValue(db.ReadReplicaSourceDBClusterIdentifier); source != "" {
		attributes["replicate_source_db_cluster"] = source
	}
	r := terraformutils.NewResource(name, name, "aws_db_instance", "aws", attributes, RDSAllowEmptyValues, map[string]interface{}{})
	// A failover moves a Multi-AZ instance to another zone, and any instance can
	// become Multi-AZ. A configured zone would then replace the database.
	r.IgnoreKeys = append(r.IgnoreKeys, "^identifier_prefix$", "^availability_zone$")
	return r
}

func (g *RDSGenerator) loadDBInstanceSnapshots(svc *rdsSDKReader) error {
	p := rds.NewDescribeDBSnapshotsPaginator(svc, &rds.DescribeDBSnapshotsInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeDBSnapshots", page.Marker, false); err != nil {
			return err
		}
		for _, snapshot := range page.DBSnapshots {
			resourceName := StringValue(snapshot.DBSnapshotIdentifier)
			if !rdsSnapshotUserOwned(resourceName, snapshot.SnapshotType) {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				resourceName,
				resourceName,
				"aws_db_snapshot",
				"aws",
				RDSAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *RDSGenerator) addDBInstanceRoleAssociations(instanceID string, roles []rdstypes.DBInstanceRole) {
	for _, role := range roles {
		roleARN := StringValue(role.RoleArn)
		featureName := StringValue(role.FeatureName)
		g.countUnready(roleARN == "" || featureName == "" || rdsRoleAssociationStatusImportable(StringValue(role.Status)), "aws_db_instance_role_association", rdsRoleAssociationImportID(instanceID, roleARN), awsStateReason(StringValue(role.Status)))
		if roleARN == "" || featureName == "" || !rdsRoleAssociationStatusImportable(StringValue(role.Status)) {
			continue
		}
		g.Resources = append(g.Resources, terraformutils.NewResource(
			rdsRoleAssociationImportID(instanceID, roleARN),
			rdsResourceName(instanceID, rdsIAMRoleResourceName(roleARN)),
			"aws_db_instance_role_association",
			"aws",
			map[string]string{
				"db_instance_identifier": instanceID,
				"feature_name":           featureName,
				"role_arn":               roleARN,
			},
			RDSAllowEmptyValues,
			map[string]interface{}{},
		))
	}
}

func newRDSClusterInstanceResource(instanceID, clusterID string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		instanceID,
		rdsCompositeResourceName(clusterID, instanceID),
		"aws_rds_cluster_instance",
		"aws",
		map[string]string{
			"cluster_identifier": clusterID,
			"identifier":         instanceID,
			"force_destroy":      "false",
		},
		RDSAllowEmptyValues,
		map[string]interface{}{},
	)
	// The cluster owns the engine version and the backup window of its members.
	resource.IgnoreKeys = append(resource.IgnoreKeys, "^identifier_prefix$", "^engine_version$", "^preferred_backup_window$")
	return resource
}

// Like instances, clusters have settings that provider read never reconstructs.
func newRDSClusterResource(cluster rdstypes.DBCluster) terraformutils.Resource {
	clusterID := StringValue(cluster.DBClusterIdentifier)
	localForwarding := false
	switch cluster.LocalWriteForwardingStatus {
	case rdstypes.LocalWriteForwardingStatusEnabled, rdstypes.LocalWriteForwardingStatusEnabling, rdstypes.LocalWriteForwardingStatusRequested:
		localForwarding = true
	}
	attributes := map[string]string{
		"delete_automated_backups":       "true",
		"enable_global_write_forwarding": strconv.FormatBool(aws.ToBool(cluster.GlobalWriteForwardingRequested)),
		"enable_local_write_forwarding":  strconv.FormatBool(localForwarding),
		"skip_final_snapshot":            "false",
	}
	if cluster.MasterUserSecret != nil {
		attributes["manage_master_user_password"] = "true"
	}
	resource := terraformutils.NewResource(clusterID, clusterID, "aws_rds_cluster", "aws", attributes, RDSAllowEmptyValues, map[string]interface{}{})
	// Membership belongs to the instance resources; the provider warns if it is configured.
	resource.IgnoreKeys = append(resource.IgnoreKeys, "^cluster_identifier_prefix$", "^cluster_members$")
	return resource
}

func (g *RDSGenerator) addRDSCluster(cluster rdstypes.DBCluster) {
	clusterID, roles := StringValue(cluster.DBClusterIdentifier), cluster.AssociatedRoles
	clusterResourceIndex := len(g.Resources)
	g.Resources = append(g.Resources, newRDSClusterResource(cluster))
	if rdsClusterRoleAssociationsSplitSafe(roles) && g.addRDSClusterRoleAssociations(clusterID, roles) {
		g.Resources[clusterResourceIndex].IgnoreKeys = append(g.Resources[clusterResourceIndex].IgnoreKeys, "^iam_roles$")
	}
}

func (g *RDSGenerator) addRDSClusterRoleAssociations(clusterID string, roles []rdstypes.DBClusterRole) bool {
	added := false
	for _, role := range roles {
		roleARN := StringValue(role.RoleArn)
		featureName := StringValue(role.FeatureName)
		if clusterID == "" || roleARN == "" || !rdsRoleAssociationStatusImportable(StringValue(role.Status)) || !rdsClusterRoleAssociationImportIDSupported(roleARN) {
			continue
		}
		attributes := map[string]string{
			"db_cluster_identifier": clusterID,
			"role_arn":              roleARN,
		}
		if featureName != "" {
			attributes["feature_name"] = featureName
		}
		g.Resources = append(g.Resources, terraformutils.NewResource(
			rdsRoleAssociationImportID(clusterID, roleARN),
			rdsCompositeResourceName(clusterID, rdsIAMRoleResourceName(roleARN)),
			"aws_rds_cluster_role_association",
			"aws",
			attributes,
			RDSAllowEmptyValues,
			map[string]interface{}{},
		))
		added = true
	}
	return added
}

func (g *RDSGenerator) loadDBParameterGroups(svc *rdsSDKReader) error {
	p := rds.NewDescribeDBParameterGroupsPaginator(svc, &rds.DescribeDBParameterGroupsInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeDBParameterGroups", page.Marker, false); err != nil {
			return err
		}
		for _, parameterGroup := range page.DBParameterGroups {
			resourceName := StringValue(parameterGroup.DBParameterGroupName)
			if strings.Contains(resourceName, ".") || rdsForeignEngine(parameterGroup.DBParameterGroupFamily) {
				continue // skip default Default ParameterGroups like default.mysql5.6
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				resourceName,
				resourceName,
				"aws_db_parameter_group",
				"aws",
				RDSAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *RDSGenerator) loadDBSubnetGroups(svc *rdsSDKReader) error {
	p := rds.NewDescribeDBSubnetGroupsPaginator(svc, &rds.DescribeDBSubnetGroupsInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeDBSubnetGroups", page.Marker, false); err != nil {
			return err
		}
		for _, subnet := range page.DBSubnetGroups {
			resourceName := StringValue(subnet.DBSubnetGroupName)
			if !g.subnets[resourceName] && g.foreign(func(owner *engineOwner) bool { return owner.subnets[resourceName] }) {
				g.CountSkipped(importreport.ReasonOwnership, "aws_db_subnet_group", resourceName)
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				resourceName,
				resourceName,
				"aws_db_subnet_group",
				"aws",
				RDSAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *RDSGenerator) loadOptionGroups(svc *rdsSDKReader) error {
	p := rds.NewDescribeOptionGroupsPaginator(svc, &rds.DescribeOptionGroupsInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeOptionGroups", page.Marker, false); err != nil {
			return err
		}
		for _, optionGroup := range page.OptionGroupsList {
			resourceName := StringValue(optionGroup.OptionGroupName)
			if strings.Contains(resourceName, ".") || strings.Contains(resourceName, ":") {
				g.CountSkipped(importreport.ReasonProviderManaged, "aws_db_option_group", resourceName)
				continue // skip default Default OptionGroups like default.mysql5.6
			}
			if option, setting, masked := rdsMaskedOptionSetting(optionGroup); masked {
				log.Printf("Skipping RDS option group %s: AWS masks the value of setting %s in option %s, so its configuration cannot be exported", resourceName, setting, option)
				g.CountSkipped(importreport.ReasonCredential, "aws_db_option_group", resourceName)
				continue
			}
			g.Resources = append(g.Resources, newRDSOptionGroupResource(optionGroup))
		}
	}
	return nil
}

// AWS returns passwords in option settings as "****". Provider read copies the
// mask into state unless it equals the setting's default, so exporting it would
// set the literal value and omitting it would plan to remove the setting.
func rdsMaskedOptionSetting(group rdstypes.OptionGroup) (option, setting string, masked bool) {
	const mask = "****"
	for _, o := range group.Options {
		for _, s := range o.OptionSettings {
			if StringValue(s.Value) == mask && StringValue(s.DefaultValue) != mask {
				return StringValue(o.OptionName), StringValue(s.Name), true
			}
		}
	}
	return "", "", false
}

// Provider read reports an option's port and version only when the prior state
// has them, so discovery seeds both. Settings are always read.
func newRDSOptionGroupResource(group rdstypes.OptionGroup) terraformutils.Resource {
	name := StringValue(group.OptionGroupName)
	attributes := map[string]string{"option.#": strconv.Itoa(len(group.Options))}
	for i, option := range group.Options {
		prefix := "option." + strconv.Itoa(i) + "."
		attributes[prefix+"option_name"] = StringValue(option.OptionName)
		attributes[prefix+"db_security_group_memberships.#"] = "0"
		attributes[prefix+"option_settings.#"] = "0"
		attributes[prefix+"vpc_security_group_memberships.#"] = "0"
		if option.Port != nil {
			attributes[prefix+"port"] = strconv.Itoa(int(*option.Port))
		}
		if version := StringValue(option.OptionVersion); version != "" {
			attributes[prefix+"version"] = version
		}
	}
	resource := terraformutils.NewResource(name, name, "aws_db_option_group", "aws", attributes, RDSAllowEmptyValues, map[string]interface{}{})
	resource.IgnoreKeys = append(resource.IgnoreKeys, "^name_prefix$")
	return resource
}

func (g *RDSGenerator) loadEventSubscription(svc *rdsSDKReader) error {
	p := rds.NewDescribeEventSubscriptionsPaginator(svc, &rds.DescribeEventSubscriptionsInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeEventSubscriptions", page.Marker, false); err != nil {
			return err
		}
		for _, eventSubscription := range page.EventSubscriptionsList {
			// CustomerAwsId is the account number shared by every subscription.
			resourceName := StringValue(eventSubscription.CustSubscriptionId)
			if g.foreign(func(owner *engineOwner) bool { return owner.ownsSubscription(eventSubscription) }) {
				g.CountSkipped(importreport.ReasonOwnership, "aws_db_event_subscription", resourceName)
				continue
			}
			g.countUnready(rdsStatusImportable(StringValue(eventSubscription.Status)), "aws_db_event_subscription", resourceName, awsStateReason(StringValue(eventSubscription.Status)))
			if resourceName == "" || !rdsStatusImportable(StringValue(eventSubscription.Status)) {
				continue
			}
			resource := terraformutils.NewSimpleResource(
				resourceName,
				resourceName,
				"aws_db_event_subscription",
				"aws",
				RDSAllowEmptyValues,
			)
			resource.IgnoreKeys = append(resource.IgnoreKeys, "^name_prefix$")
			g.Resources = append(g.Resources, resource)
		}
	}
	return nil
}

// Global clusters are visible outside their writer's region. A secondary
// cluster owns its regional resources, not another copy of the global cluster.
func rdsLocalGlobalCluster(cluster rdstypes.GlobalCluster, region string) bool {
	if StringValue(cluster.Status) != "available" || rdsForeignEngine(cluster.Engine) ||
		(cluster.FailoverState != nil && cluster.FailoverState.Status != "") {
		return false
	}
	local := false
	for _, member := range cluster.GlobalClusterMembers {
		if !aws.ToBool(member.IsWriter) {
			continue
		}
		writer, err := arn.Parse(StringValue(member.DBClusterArn))
		if local || err != nil || writer.Service != "rds" || writer.Region == "" || writer.Region != region {
			return false
		}
		local = true
	}
	return local
}

// rdsGlobalClusterSkip returns why rdsLocalGlobalCluster refused a cluster. The
// region that has its writer imports it, but a cluster can have no writer.
func rdsGlobalClusterSkip(cluster rdstypes.GlobalCluster, region string) importreport.Reason {
	if rdsForeignEngine(cluster.Engine) {
		return importreport.ReasonUnsupported // no service imports these
	}
	if status := StringValue(cluster.Status); status != "available" {
		return awsStateReason(status)
	}
	if cluster.FailoverState != nil && cluster.FailoverState.Status != "" {
		return importreport.ReasonNotReady
	}
	for _, member := range cluster.GlobalClusterMembers {
		writer, err := arn.Parse(StringValue(member.DBClusterArn))
		if aws.ToBool(member.IsWriter) && err == nil && writer.Service == "rds" && writer.Region != "" && writer.Region != region {
			return importreport.ReasonOwnership
		}
	}
	return importreport.ReasonUnsupported
}

func (g *RDSGenerator) loadRDSGlobalClusters(svc *rdsSDKReader, region string) error {
	p := rds.NewDescribeGlobalClustersPaginator(svc, &rds.DescribeGlobalClustersInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeGlobalClusters", page.Marker, false); err != nil {
			return err
		}
		for _, cluster := range page.GlobalClusters {
			resourceName := StringValue(cluster.GlobalClusterIdentifier)
			if resourceName == "" {
				continue
			}
			if !rdsLocalGlobalCluster(cluster, region) {
				if err := g.skipResource(rdsGlobalClusterSkip(cluster, region), "rds_global_cluster", resourceName, "requires a stable Aurora writer in "+region); err != nil {
					return err
				}
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				resourceName,
				resourceName,
				"aws_rds_global_cluster",
				"aws",
				RDSAllowEmptyValues,
			))
		}
	}
	return nil
}

// Generate TerraformResources from AWS API,
// from each database create 1 TerraformResource.
// Need only database name as ID for terraform resource
// AWS api support paging
func (g *RDSGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*rdsSDKReader)(rds.NewFromConfig(config))

	if err := g.loadDBClusters(svc); err != nil {
		return err
	}
	if err := g.loadDBClusterSnapshots(svc); err != nil {
		return err
	}
	if err := g.loadDBInstances(svc); err != nil {
		return err
	}
	if err := g.loadDBInstanceSnapshots(svc); err != nil {
		return err
	}
	if err := g.loadDBProxies(svc); err != nil {
		return err
	}
	if err := g.loadDBParameterGroups(svc); err != nil {
		return err
	}
	if err := g.loadDBSubnetGroups(svc); err != nil {
		return err
	}
	if err := g.loadOptionGroups(svc); err != nil {
		return err
	}

	if err := g.loadEventSubscription(svc); err != nil {
		return err
	}

	if err := g.loadRDSGlobalClusters(svc, config.Region); err != nil {
		return err
	}

	if err := g.loadDBClusterParameterGroups(svc); err != nil {
		return fmt.Errorf("describe DB cluster parameter groups: %w", err)
	}
	return g.loadDBClusterEndpoints(svc)
}

func rdsDBProxyEndpointImportID(proxyName, endpointName string) string {
	return strings.Join([]string{proxyName, endpointName}, "/")
}

func rdsDBProxyTargetImportID(proxyName, targetGroupName, targetType, resourceID string) string {
	return strings.Join([]string{proxyName, targetGroupName, targetType, resourceID}, "/")
}

func rdsRoleAssociationImportID(resourceID, roleARN string) string {
	return fmt.Sprintf("%s,%s", resourceID, roleARN)
}

func rdsRoleAssociationStatusImportable(status string) bool {
	return strings.EqualFold(status, "active")
}

func rdsClusterRoleAssociationImportIDSupported(roleARN string) bool {
	return !strings.Contains(roleARN, ",")
}

func rdsClusterRoleAssociationsSplitSafe(roles []rdstypes.DBClusterRole) bool {
	for _, role := range roles {
		roleARN := StringValue(role.RoleArn)
		if roleARN == "" {
			continue
		}
		if !rdsRoleAssociationStatusImportable(StringValue(role.Status)) || !rdsClusterRoleAssociationImportIDSupported(roleARN) {
			return false
		}
	}
	return true
}

func rdsCompositeResourceName(parts ...string) string {
	var cleanParts []string
	for _, part := range parts {
		if part != "" {
			cleanParts = append(cleanParts, part)
		}
	}
	if len(cleanParts) == 0 {
		return "rds_resource"
	}
	encoded := make([]string, 0, len(cleanParts))
	for _, part := range cleanParts {
		encoded = append(encoded, fmt.Sprintf("%d_%s", len(part), part))
	}
	return strings.Join(encoded, "__")
}

func rdsResourceName(parts ...string) string {
	var cleanParts []string
	for _, part := range parts {
		if part != "" {
			cleanParts = append(cleanParts, part)
		}
	}
	if len(cleanParts) == 0 {
		return "rds_resource"
	}
	return strings.Join(cleanParts, "_")
}

func rdsIAMRoleResourceName(roleARN string) string {
	resource := arnLastSegment(roleARN, ":")
	return strings.TrimPrefix(resource, "role/")
}

func rdsCustomClusterEndpoint(endpoint rdstypes.DBClusterEndpoint) bool {
	kind := StringValue(endpoint.CustomEndpointType)
	return StringValue(endpoint.EndpointType) == "CUSTOM" && StringValue(endpoint.Status) == "available" &&
		(kind == "READER" || kind == "ANY") && (len(endpoint.StaticMembers) == 0 || len(endpoint.ExcludedMembers) == 0)
}

func rdsDefaultDBProxyEndpoint(endpoint rdstypes.DBProxyEndpoint) bool {
	return endpoint.IsDefault != nil && *endpoint.IsDefault
}

func rdsDefaultDBProxyTargetGroup(targetGroup rdstypes.DBProxyTargetGroup) bool {
	return targetGroup.IsDefault != nil && *targetGroup.IsDefault
}

func (g *RDSGenerator) PostConvertHook() error {
	type target struct{ kind, name string }
	refs := make(map[target]string)
	for _, r := range g.Resources {
		attr := "name"
		switch r.InstanceInfo.Type {
		case "aws_db_parameter_group", "aws_db_subnet_group", "aws_db_option_group", "aws_rds_cluster_parameter_group":
		case "aws_rds_cluster":
			attr = "cluster_identifier"
		case "aws_db_instance":
			attr = "identifier"
		case "aws_rds_global_cluster":
			attr = "global_cluster_identifier"
		default:
			continue
		}
		if name := r.InstanceState.Attributes[attr]; name != "" {
			refs[target{r.InstanceInfo.Type, name}] = "${" + r.InstanceInfo.Type + "." + r.ResourceName + "." + attr + "}"
		}
	}

	for _, r := range g.Resources {
		link := func(field, kind string) {
			name, _ := r.Item[field].(string)
			if ref, ok := refs[target{kind, name}]; ok {
				r.Item[field] = ref
			}
		}
		switch r.InstanceInfo.Type {
		case "aws_db_instance":
			// A replica inherits these; most conflict with a replication source.
			if r.Item["replicate_source_db"] != nil || r.Item["replicate_source_db_cluster"] != nil {
				delete(r.Item, "username")
				delete(r.Item, "engine_version")
				delete(r.Item, "engine")
				delete(r.Item, "db_name")
				delete(r.Item, "character_set_name")
			}
			// The FQDN is derived for a directory ID and conflicts with it.
			if r.Item["domain"] != nil {
				delete(r.Item, "domain_fqdn")
			}
			link("parameter_group_name", "aws_db_parameter_group")
			link("option_group_name", "aws_db_option_group")
		case "aws_db_instance_role_association":
			link("db_instance_identifier", "aws_db_instance")
		case "aws_rds_cluster_role_association":
			link("db_cluster_identifier", "aws_rds_cluster")
		case "aws_rds_cluster_endpoint":
			link("cluster_identifier", "aws_rds_cluster")
		case "aws_rds_cluster":
			link("global_cluster_identifier", "aws_rds_global_cluster")
			link("db_cluster_parameter_group_name", "aws_rds_cluster_parameter_group")
			link("db_instance_parameter_group_name", "aws_db_parameter_group")
		case "aws_rds_cluster_instance":
			// Read as zero while Performance Insights is off, but not a valid argument.
			if r.Item["performance_insights_retention_period"] == "0" {
				delete(r.Item, "performance_insights_retention_period")
			}
			link("cluster_identifier", "aws_rds_cluster")
			link("db_parameter_group_name", "aws_db_parameter_group")
		default:
			continue
		}
		link("db_subnet_group_name", "aws_db_subnet_group")
	}
	return nil
}
