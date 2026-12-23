// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestRDSGroupReferences(t *testing.T) {
	group := func(kind, label string) terraformutils.Resource {
		return terraformutils.NewResource("shared", label, kind, "aws", map[string]string{"name": "shared"}, nil, nil)
	}
	cluster := newRDSClusterResource(rdstypes.DBCluster{DBClusterIdentifier: aws.String("primary")})
	cluster.InstanceState.Attributes["cluster_identifier"] = "primary"
	cluster.Item = map[string]interface{}{"db_cluster_parameter_group_name": "shared", "db_subnet_group_name": "shared"}
	member := newRDSClusterInstanceResource("writer", "primary")
	member.Item = map[string]interface{}{"cluster_identifier": "primary", "db_parameter_group_name": "shared", "db_subnet_group_name": "external", "performance_insights_retention_period": "0"}
	replica := terraformutils.NewSimpleResource("replica", "replica", "aws_db_instance", "aws", nil)
	replica.Item = map[string]interface{}{"replicate_source_db": "source", "engine": "postgres", "character_set_name": "AL32UTF8", "parameter_group_name": "shared"}
	directory := terraformutils.NewSimpleResource("joined", "joined", "aws_db_instance", "aws", nil)
	directory.Item = map[string]interface{}{"domain": "d-1234567890", "domain_fqdn": "corp.example.test", "engine": "sqlserver-se"}

	g := &RDSGenerator{}
	g.Resources = []terraformutils.Resource{
		member, replica, cluster,
		group("aws_db_parameter_group", "instance-params"),
		group("aws_rds_cluster_parameter_group", "cluster-params"),
		group("aws_db_subnet_group", "private"),
		directory,
	}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		resource terraformutils.Resource
		field    string
		want     string
	}{
		{member, "cluster_identifier", "${aws_rds_cluster." + cluster.ResourceName + ".cluster_identifier}"},
		{member, "db_parameter_group_name", "${aws_db_parameter_group." + g.Resources[3].ResourceName + ".name}"},
		{member, "db_subnet_group_name", "external"},
		{replica, "parameter_group_name", "${aws_db_parameter_group." + g.Resources[3].ResourceName + ".name}"},
		{cluster, "db_cluster_parameter_group_name", "${aws_rds_cluster_parameter_group." + g.Resources[4].ResourceName + ".name}"},
		{cluster, "db_subnet_group_name", "${aws_db_subnet_group." + g.Resources[5].ResourceName + ".name}"},
	} {
		if got := tc.resource.Item[tc.field]; got != tc.want {
			t.Errorf("%s.%s = %v, want %s", tc.resource.ResourceName, tc.field, got, tc.want)
		}
	}
	for _, field := range []string{"engine", "character_set_name"} {
		if _, ok := replica.Item[field]; ok {
			t.Errorf("replica retained conflicting %s", field)
		}
	}
	if _, ok := member.Item["performance_insights_retention_period"]; ok {
		t.Error("cluster member retained an invalid zero retention period")
	}
	if _, ok := directory.Item["domain_fqdn"]; ok || directory.Item["engine"] != "sqlserver-se" {
		t.Errorf("directory member = %v, want engine without domain_fqdn", directory.Item)
	}
}

func rdsTestDiscovery(t *testing.T, pages map[string]string) (*RDSGenerator, *rdsSDKReader) {
	t.Helper()
	service := discoveryService(func(req *http.Request) (*http.Response, error) {
		if err := req.ParseForm(); err != nil {
			return nil, err
		}
		action := req.PostForm.Get("Action")
		body, ok := pages[action]
		if !ok {
			t.Errorf("unexpected %s request", action)
		}
		return discoveryXML(200, "<"+action+"Response><"+action+"Result>"+body+"</"+action+"Result></"+action+"Response>")
	})
	cfg, err := service.generateConfig()
	if err != nil {
		t.Fatal(err)
	}
	return &RDSGenerator{}, (*rdsSDKReader)(rds.NewFromConfig(cfg))
}

func rdsTestIdentities(resources []terraformutils.Resource) string {
	ids := make([]string, 0, len(resources))
	for _, r := range resources {
		ids = append(ids, r.InstanceInfo.Type+"="+r.InstanceState.ID)
	}
	return strings.Join(ids, " ")
}

func TestRDSInstanceOwnership(t *testing.T) {
	g, svc := rdsTestDiscovery(t, map[string]string{"DescribeDBInstances": `<DBInstances>
		<DBInstance><DBInstanceIdentifier>orders</DBInstanceIdentifier><Engine>postgres</Engine><DBInstanceStatus>available</DBInstanceStatus>
			<MasterUserSecret><SecretStatus>active</SecretStatus></MasterUserSecret></DBInstance>
		<DBInstance><DBInstanceIdentifier>reports</DBInstanceIdentifier><Engine>postgres</Engine><DBInstanceStatus>available</DBInstanceStatus>
			<ReadReplicaSourceDBClusterIdentifier>multi-az</ReadReplicaSourceDBClusterIdentifier></DBInstance>
		<DBInstance><DBInstanceIdentifier>orders-replica</DBInstanceIdentifier><Engine>postgres</Engine><DBInstanceStatus>available</DBInstanceStatus>
			<DBInstanceArn>arn:aws:rds:us-east-1:123456789012:db:orders-replica</DBInstanceArn>
			<ReadReplicaSourceDBInstanceIdentifier>orders</ReadReplicaSourceDBInstanceIdentifier></DBInstance>
		<DBInstance><DBInstanceIdentifier>remote-replica</DBInstanceIdentifier><Engine>postgres</Engine><DBInstanceStatus>available</DBInstanceStatus>
			<ReadReplicaSourceDBInstanceIdentifier>arn:aws:rds:eu-west-1:123456789012:db:orders</ReadReplicaSourceDBInstanceIdentifier></DBInstance>
		<DBInstance><DBInstanceIdentifier>writer</DBInstanceIdentifier><Engine>aurora-mysql</Engine><DBInstanceStatus>available</DBInstanceStatus>
			<DBClusterIdentifier>aurora</DBClusterIdentifier></DBInstance>
		<DBInstance><DBInstanceIdentifier>multi-az-instance-1</DBInstanceIdentifier><Engine>postgres</Engine><DBInstanceStatus>available</DBInstanceStatus>
			<DBClusterIdentifier>multi-az</DBClusterIdentifier></DBInstance>
		<DBInstance><DBInstanceIdentifier>graph</DBInstanceIdentifier><Engine>neptune</Engine><DBInstanceStatus>available</DBInstanceStatus>
			<DBClusterIdentifier>graphs</DBClusterIdentifier></DBInstance>
	</DBInstances>`})
	if err := g.loadDBInstances(svc); err != nil {
		t.Fatal(err)
	}
	if got, want := rdsTestIdentities(g.Resources), "aws_db_instance=orders aws_db_instance=reports aws_db_instance=orders-replica aws_db_instance=remote-replica aws_rds_cluster_instance=writer"; got != want {
		t.Fatalf("resources = %s, want %s", got, want)
	}
	orders, reports := g.Resources[0].InstanceState.Attributes, g.Resources[1].InstanceState.Attributes
	if orders["skip_final_snapshot"] != "false" || orders["manage_master_user_password"] != "true" {
		t.Errorf("orders = %v, want final snapshots and an RDS-managed password", orders)
	}
	if _, ok := reports["manage_master_user_password"]; ok || reports["replicate_source_db_cluster"] != "multi-az" {
		t.Errorf("reports = %v, want only a cluster replication source", reports)
	}
	for i, want := range map[int]string{2: "arn:aws:rds:us-east-1:123456789012:db:orders", 3: "arn:aws:rds:eu-west-1:123456789012:db:orders"} {
		if got := g.Resources[i].InstanceState.Attributes["replicate_source_db"]; got != want {
			t.Errorf("%s source = %q, want %q", g.Resources[i].InstanceState.ID, got, want)
		}
	}
}

func TestRDSClusterForwardingSettings(t *testing.T) {
	g, svc := rdsTestDiscovery(t, map[string]string{"DescribeDBClusters": `<DBClusters>
		<DBCluster><DBClusterIdentifier>aurora</DBClusterIdentifier><Engine>aurora-mysql</Engine><Status>available</Status>
			<LocalWriteForwardingStatus>enabled</LocalWriteForwardingStatus></DBCluster>
		<DBCluster><DBClusterIdentifier>secondary</DBClusterIdentifier><Engine>aurora-mysql</Engine><Status>available</Status>
			<GlobalWriteForwardingRequested>true</GlobalWriteForwardingRequested></DBCluster>
		<DBCluster><DBClusterIdentifier>documents</DBClusterIdentifier><Engine>docdb</Engine><Status>available</Status></DBCluster>
	</DBClusters>`})
	if err := g.loadDBClusters(svc); err != nil {
		t.Fatal(err)
	}
	if got, want := rdsTestIdentities(g.Resources), "aws_rds_cluster=aurora aws_rds_cluster=secondary"; got != want {
		t.Fatalf("resources = %s, want %s", got, want)
	}
	for i, want := range [][2]string{{"false", "true"}, {"true", "false"}} {
		attrs := g.Resources[i].InstanceState.Attributes
		if got := [2]string{attrs["enable_global_write_forwarding"], attrs["enable_local_write_forwarding"]}; got != want {
			t.Errorf("%s forwarding = %v, want %v", g.Resources[i].InstanceState.ID, got, want)
		}
	}
}

func TestRDSEventSubscriptionsUseTheirNames(t *testing.T) {
	g, svc := rdsTestDiscovery(t, map[string]string{"DescribeEventSubscriptions": `<EventSubscriptionsList>
		<EventSubscription><CustomerAwsId>123456789012</CustomerAwsId><CustSubscriptionId>failover</CustSubscriptionId><Status>active</Status></EventSubscription>
		<EventSubscription><CustomerAwsId>123456789012</CustomerAwsId><CustSubscriptionId>backup</CustSubscriptionId><Status>topic-not-exist</Status></EventSubscription>
		<EventSubscription><CustomerAwsId>123456789012</CustomerAwsId><CustSubscriptionId>old</CustSubscriptionId><Status>deleting</Status></EventSubscription>
	</EventSubscriptionsList>`})
	if err := g.loadEventSubscription(svc); err != nil {
		t.Fatal(err)
	}
	if got, want := rdsTestIdentities(g.Resources), "aws_db_event_subscription=failover aws_db_event_subscription=backup"; got != want {
		t.Fatalf("resources = %s, want %s", got, want)
	}
}

func TestRDSProxyTargetsExcludeClusterMembers(t *testing.T) {
	pages := map[string]string{
		"DescribeDBProxies": `<DBProxies>
			<member><DBProxyName>old</DBProxyName><Status>deleting</Status></member>
			<member><DBProxyName>app</DBProxyName><Status>available</Status></member></DBProxies>`,
		"DescribeDBProxyTargetGroups": `<TargetGroups><member><TargetGroupName>default</TargetGroupName><IsDefault>true</IsDefault></member></TargetGroups>`,
		"DescribeDBProxyTargets": `<Targets>
			<member><Type>RDS_INSTANCE</Type><RdsResourceId>writer</RdsResourceId><TrackedClusterId>aurora</TrackedClusterId></member>
			<member><Type>TRACKED_CLUSTER</Type><RdsResourceId>aurora</RdsResourceId></member></Targets>`,
		"DescribeDBProxyEndpoints": `<DBProxyEndpoints/>`,
	}
	g, svc := rdsTestDiscovery(t, pages)
	if err := g.loadDBProxies(svc); err != nil {
		t.Fatal(err)
	}
	if got, want := rdsTestIdentities(g.Resources), "aws_db_proxy=app aws_db_proxy_default_target_group=app aws_db_proxy_target=app/default/TRACKED_CLUSTER/aurora"; got != want {
		t.Fatalf("resources = %s, want %s", got, want)
	}

	// Child filters that cannot match this proxy must not read its children.
	g, svc = rdsTestDiscovery(t, map[string]string{"DescribeDBProxies": pages["DescribeDBProxies"]})
	if err := g.ParseFilters([]string{
		"db_proxy_target=other/default/TRACKED_CLUSTER/aurora", "db_proxy_default_target_group=other", "db_proxy_endpoint=other/reader",
	}); err != nil {
		t.Fatal(err)
	}
	if err := g.loadDBProxies(svc); err != nil {
		t.Fatal(err)
	}
	if got := rdsTestIdentities(g.Resources); got != "aws_db_proxy=app" {
		t.Fatalf("filtered resources = %s", got)
	}
}

func TestRDSSnapshotsExcludeServiceOwned(t *testing.T) {
	g, svc := rdsTestDiscovery(t, map[string]string{
		"DescribeDBSnapshots": `<DBSnapshots>
			<DBSnapshot><DBSnapshotIdentifier>rds:orders-2024-01-02-03-04</DBSnapshotIdentifier><SnapshotType>automated</SnapshotType></DBSnapshot>
			<DBSnapshot><DBSnapshotIdentifier>awsbackup:job-1</DBSnapshotIdentifier><SnapshotType>awsbackup</SnapshotType></DBSnapshot>
			<DBSnapshot><DBSnapshotIdentifier>orders-release</DBSnapshotIdentifier><SnapshotType>manual</SnapshotType></DBSnapshot>
		</DBSnapshots>`,
		"DescribeDBClusterSnapshots": `<DBClusterSnapshots>
			<DBClusterSnapshot><DBClusterSnapshotIdentifier>rds:aurora-2024-01-02-03-04</DBClusterSnapshotIdentifier><SnapshotType>automated</SnapshotType></DBClusterSnapshot>
			<DBClusterSnapshot><DBClusterSnapshotIdentifier>awsbackup:job-2</DBClusterSnapshotIdentifier><SnapshotType>manual</SnapshotType></DBClusterSnapshot>
			<DBClusterSnapshot><DBClusterSnapshotIdentifier>aurora-release</DBClusterSnapshotIdentifier><SnapshotType>manual</SnapshotType></DBClusterSnapshot>
		</DBClusterSnapshots>`,
	})
	if err := g.loadDBInstanceSnapshots(svc); err != nil {
		t.Fatal(err)
	}
	if err := g.loadDBClusterSnapshots(svc); err != nil {
		t.Fatal(err)
	}
	if got, want := rdsTestIdentities(g.Resources), "aws_db_snapshot=orders-release aws_db_cluster_snapshot=aurora-release"; got != want {
		t.Fatalf("resources = %s, want %s", got, want)
	}
}

func TestRDSOptionGroupsSkipMaskedSettings(t *testing.T) {
	group := func(name, value, fallback string) string {
		return `<OptionGroup><OptionGroupName>` + name + `</OptionGroupName><Options><Option><OptionName>OEM_AGENT</OptionName><OptionSettings>
			<OptionSetting><Name>OMS_HOST</Name><Value>oms.example.test</Value></OptionSetting>
			<OptionSetting><Name>AGENT_REGISTRATION_PASSWORD</Name><Value>` + value + `</Value>` + fallback + `</OptionSetting>
		</OptionSettings></Option></Options></OptionGroup>`
	}
	g, svc := rdsTestDiscovery(t, map[string]string{"DescribeOptionGroups": `<OptionGroupsList>` +
		group("masked", "****", "") + group("unset", "****", "<DefaultValue>****</DefaultValue>") + group("plain", "visible", "") +
		`</OptionGroupsList>`})
	if err := g.loadOptionGroups(svc); err != nil {
		t.Fatal(err)
	}
	if got, want := rdsTestIdentities(g.Resources), "aws_db_option_group=unset aws_db_option_group=plain"; got != want {
		t.Fatalf("resources = %s, want %s", got, want)
	}
}

func TestRDSOptionGroupSeedsPortAndVersion(t *testing.T) {
	r := newRDSOptionGroupResource(rdstypes.OptionGroup{
		OptionGroupName: aws.String("oracle"),
		Options: []rdstypes.Option{
			{OptionName: aws.String("STATSPACK")},
			{OptionName: aws.String("OEM_AGENT"), Port: aws.Int32(3872), OptionVersion: aws.String("13.5.0.0.v1")},
		},
	})
	attrs := r.InstanceState.Attributes
	if attrs["option.#"] != "2" || attrs["option.1.port"] != "3872" || attrs["option.1.version"] != "13.5.0.0.v1" {
		t.Fatalf("attributes = %v", attrs)
	}
	if _, ok := attrs["option.0.port"]; ok {
		t.Fatalf("attributes = %v, want no port for STATSPACK", attrs)
	}
}

func TestRDSCorePagesRejectRepeatedMarker(t *testing.T) {
	g, svc := rdsTestDiscovery(t, map[string]string{"DescribeDBInstances": `<DBInstances/><Marker>again</Marker>`})
	if err := g.loadDBInstances(svc); err == nil || !strings.Contains(err.Error(), "repeat") {
		t.Fatalf("error = %v, want a repeated marker failure", err)
	}
}

func TestRDSOptionalDiscoveryFailures(t *testing.T) {
	for _, tc := range []struct {
		code string
		page int
		skip bool
	}{
		{"UnsupportedOperation", 1, true},
		{"UnsupportedOperation", 2, false},
		{"AccessDenied", 1, false},
		{"Throttling", 2, false},
		{"repeat", 2, false},
	} {
		calls := 0
		service := discoveryService(func(*http.Request) (*http.Response, error) {
			calls++
			if calls > tc.page {
				t.Fatal("continued after invalid page")
			}
			if calls == tc.page && tc.code != "repeat" {
				return discoveryXML(400, `<ErrorResponse><Error><Code>`+tc.code+`</Code><Message>failed</Message></Error></ErrorResponse>`)
			}
			return discoveryXML(200, `<DescribeDBClusterEndpointsResponse><DescribeDBClusterEndpointsResult><Marker>again</Marker></DescribeDBClusterEndpointsResult></DescribeDBClusterEndpointsResponse>`)
		})
		cfg, err := service.generateConfig()
		if err != nil {
			t.Fatal(err)
		}
		g := &RDSGenerator{}
		err = g.loadDBClusterEndpoints((*rdsSDKReader)(rds.NewFromConfig(cfg)))
		if calls != tc.page || (err == nil) != tc.skip || (err != nil && !strings.Contains(err.Error(), tc.code)) {
			t.Fatalf("%+v: calls = %d, error = %v", tc, calls, err)
		}
	}
}

func TestRDSDBProxyEndpointImportID(t *testing.T) {
	got := rdsDBProxyEndpointImportID("proxy", "endpoint")
	want := "proxy/endpoint"
	if got != want {
		t.Fatalf("rdsDBProxyEndpointImportID() = %q, want %q", got, want)
	}
}

func TestRDSDBProxyTargetImportID(t *testing.T) {
	got := rdsDBProxyTargetImportID("proxy", "default", "RDS_INSTANCE", "database-1")
	want := "proxy/default/RDS_INSTANCE/database-1"
	if got != want {
		t.Fatalf("rdsDBProxyTargetImportID() = %q, want %q", got, want)
	}
}

func TestRDSRoleAssociationImportID(t *testing.T) {
	got := rdsRoleAssociationImportID("cluster-1", "arn:aws:iam::123456789012:role/service-role/rds")
	want := "cluster-1,arn:aws:iam::123456789012:role/service-role/rds"
	if got != want {
		t.Fatalf("rdsRoleAssociationImportID() = %q, want %q", got, want)
	}
}

func TestRDSAddDBInstanceRoleAssociations(t *testing.T) {
	roleARN := "arn:aws:iam::123456789012:role/service-role/rds-monitoring-role"
	commaRoleARN := "arn:aws:iam::123456789012:role/service-role/rds,monitoring-role"
	g := &RDSGenerator{}
	g.addDBInstanceRoleAssociations("db-1", []rdstypes.DBInstanceRole{
		{FeatureName: aws.String("s3Import")},
		{RoleArn: aws.String(roleARN)},
		{FeatureName: aws.String("s3Import"), RoleArn: aws.String(roleARN), Status: aws.String("PENDING")},
		{FeatureName: aws.String("s3Import"), RoleArn: aws.String(commaRoleARN), Status: aws.String("ACTIVE")},
		{FeatureName: aws.String("s3Import"), RoleArn: aws.String(roleARN), Status: aws.String("ACTIVE")},
	})

	if len(g.Resources) != 2 {
		t.Fatalf("len(Resources) = %d, want 2", len(g.Resources))
	}
	wantIDs := map[string]bool{
		"db-1," + commaRoleARN: false,
		"db-1," + roleARN:      false,
	}
	for _, resource := range g.Resources {
		if got, want := resource.InstanceInfo.Type, "aws_db_instance_role_association"; got != want {
			t.Fatalf("resource type = %q, want %q", got, want)
		}
		if _, ok := wantIDs[resource.InstanceState.ID]; !ok {
			t.Fatalf("resource ID = %q, want one of %v", resource.InstanceState.ID, wantIDs)
		}
		wantIDs[resource.InstanceState.ID] = true
		if got, want := resource.InstanceState.Attributes["feature_name"], "s3Import"; got != want {
			t.Fatalf("feature_name = %q, want %q", got, want)
		}
	}
	for id, seen := range wantIDs {
		if !seen {
			t.Fatalf("missing resource ID %q", id)
		}
	}
}

func TestRDSClusterInstanceResource(t *testing.T) {
	resource := newRDSClusterInstanceResource("db-1", "cluster-1")
	if got, want := resource.InstanceInfo.Type, "aws_rds_cluster_instance"; got != want {
		t.Fatalf("resource type = %q, want %q", got, want)
	}
	if got, want := resource.InstanceState.ID, "db-1"; got != want {
		t.Fatalf("resource ID = %q, want %q", got, want)
	}
	if got, want := resource.ResourceName, "tfer--9_cluster-1__4_db-1"; got != want {
		t.Fatalf("resource name = %q, want %q", got, want)
	}
	if got, want := resource.InstanceState.Attributes["cluster_identifier"], "cluster-1"; got != want {
		t.Fatalf("cluster_identifier = %q, want %q", got, want)
	}
	if got, want := resource.InstanceState.Attributes["identifier"], "db-1"; got != want {
		t.Fatalf("identifier = %q, want %q", got, want)
	}
	if !computeDBTestStringSliceContains(resource.IgnoreKeys, "^identifier_prefix$") {
		t.Fatalf("cluster instance IgnoreKeys = %v, want ^identifier_prefix$", resource.IgnoreKeys)
	}
}

func TestRDSClusterResourceKeepsIAMRolesByDefault(t *testing.T) {
	resource := newRDSClusterResource(rdstypes.DBCluster{DBClusterIdentifier: aws.String("cluster-1")})
	if got, want := resource.InstanceInfo.Type, "aws_rds_cluster"; got != want {
		t.Fatalf("resource type = %q, want %q", got, want)
	}
	if computeDBTestStringSliceContains(resource.IgnoreKeys, "^iam_roles$") {
		t.Fatalf("cluster IgnoreKeys = %v, should not strip iam_roles by default", resource.IgnoreKeys)
	}
}

func TestRDSAddClusterStripsIAMRolesWhenAssociationsOwnRoles(t *testing.T) {
	roleARN := "arn:aws:iam::123456789012:role/service-role/rds-cluster-role"
	g := &RDSGenerator{}
	g.addRDSCluster(rdstypes.DBCluster{DBClusterIdentifier: aws.String("cluster-1"), AssociatedRoles: []rdstypes.DBClusterRole{
		{FeatureName: aws.String("s3Import"), RoleArn: aws.String(roleARN), Status: aws.String("ACTIVE")},
	}})

	if len(g.Resources) != 2 {
		t.Fatalf("len(Resources) = %d, want 2", len(g.Resources))
	}
	cluster := g.Resources[0]
	if got, want := cluster.InstanceInfo.Type, "aws_rds_cluster"; got != want {
		t.Fatalf("cluster resource type = %q, want %q", got, want)
	}
	if !computeDBTestStringSliceContains(cluster.IgnoreKeys, "^iam_roles$") {
		t.Fatalf("cluster IgnoreKeys = %v, want ^iam_roles$", cluster.IgnoreKeys)
	}
	if got, want := g.Resources[1].InstanceInfo.Type, "aws_rds_cluster_role_association"; got != want {
		t.Fatalf("association resource type = %q, want %q", got, want)
	}
}

func TestRDSAddClusterKeepsIAMRolesWhenAssociationsCannotOwnAllRoles(t *testing.T) {
	commaRoleARN := "arn:aws:iam::123456789012:role/service-role/rds,cluster-role"
	g := &RDSGenerator{}
	g.addRDSCluster(rdstypes.DBCluster{DBClusterIdentifier: aws.String("cluster-1"), AssociatedRoles: []rdstypes.DBClusterRole{
		{FeatureName: aws.String("s3Import"), RoleArn: aws.String(commaRoleARN), Status: aws.String("ACTIVE")},
	}})

	if len(g.Resources) != 1 {
		t.Fatalf("len(Resources) = %d, want 1", len(g.Resources))
	}
	cluster := g.Resources[0]
	if got, want := cluster.InstanceInfo.Type, "aws_rds_cluster"; got != want {
		t.Fatalf("cluster resource type = %q, want %q", got, want)
	}
	if computeDBTestStringSliceContains(cluster.IgnoreKeys, "^iam_roles$") {
		t.Fatalf("cluster IgnoreKeys = %v, should keep iam_roles", cluster.IgnoreKeys)
	}
}

func TestRDSAddClusterRoleAssociations(t *testing.T) {
	roleARN := "arn:aws:iam::123456789012:role/service-role/rds-cluster-role"
	commaRoleARN := "arn:aws:iam::123456789012:role/service-role/rds,cluster-role"
	g := &RDSGenerator{}
	added := g.addRDSClusterRoleAssociations("cluster-1", []rdstypes.DBClusterRole{
		{FeatureName: aws.String("s3Import"), RoleArn: aws.String(roleARN), Status: aws.String("PENDING")},
		{FeatureName: aws.String("s3Import"), RoleArn: aws.String(commaRoleARN), Status: aws.String("ACTIVE")},
		{FeatureName: aws.String("s3Import"), RoleArn: aws.String(roleARN), Status: aws.String("ACTIVE")},
	})
	if !added {
		t.Fatal("addRDSClusterRoleAssociations() = false, want true")
	}

	if len(g.Resources) != 1 {
		t.Fatalf("len(Resources) = %d, want 1", len(g.Resources))
	}
	resource := g.Resources[0]
	if got, want := resource.InstanceInfo.Type, "aws_rds_cluster_role_association"; got != want {
		t.Fatalf("resource type = %q, want %q", got, want)
	}
	if got, want := resource.InstanceState.ID, "cluster-1,"+roleARN; got != want {
		t.Fatalf("resource ID = %q, want %q", got, want)
	}
	if got, want := resource.InstanceState.Attributes["db_cluster_identifier"], "cluster-1"; got != want {
		t.Fatalf("db_cluster_identifier = %q, want %q", got, want)
	}
	if got, want := resource.InstanceState.Attributes["feature_name"], "s3Import"; got != want {
		t.Fatalf("feature_name = %q, want %q", got, want)
	}
}

func TestRDSAddClusterRoleAssociationsReturnsFalseWhenNoneAdded(t *testing.T) {
	g := &RDSGenerator{}
	added := g.addRDSClusterRoleAssociations("cluster-1", []rdstypes.DBClusterRole{
		{RoleArn: aws.String("arn:aws:iam::123456789012:role/service-role/rds-cluster-role"), Status: aws.String("PENDING")},
	})
	if added {
		t.Fatal("addRDSClusterRoleAssociations() = true, want false")
	}
	if len(g.Resources) != 0 {
		t.Fatalf("len(Resources) = %d, want 0", len(g.Resources))
	}
}

func TestRDSClusterRoleAssociationsSplitSafe(t *testing.T) {
	roleARN := "arn:aws:iam::123456789012:role/service-role/rds-cluster-role"
	commaRoleARN := "arn:aws:iam::123456789012:role/service-role/rds,cluster-role"
	tests := []struct {
		name  string
		roles []rdstypes.DBClusterRole
		want  bool
	}{
		{name: "empty", want: true},
		{
			name: "active supported role",
			roles: []rdstypes.DBClusterRole{
				{RoleArn: aws.String(roleARN), Status: aws.String("ACTIVE")},
			},
			want: true,
		},
		{
			name: "pending role keeps inline ownership",
			roles: []rdstypes.DBClusterRole{
				{RoleArn: aws.String(commaRoleARN), Status: aws.String("PENDING")},
			},
			want: false,
		},
		{
			name: "active unsupported role keeps inline ownership",
			roles: []rdstypes.DBClusterRole{
				{RoleArn: aws.String(commaRoleARN), Status: aws.String("ACTIVE")},
			},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := rdsClusterRoleAssociationsSplitSafe(tt.roles)
			if got != tt.want {
				t.Fatalf("rdsClusterRoleAssociationsSplitSafe() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRDSResourceName(t *testing.T) {
	tests := []struct {
		name  string
		parts []string
		want  string
	}{
		{name: "filters empty parts", parts: []string{"", "cluster", "", "endpoint"}, want: "cluster_endpoint"},
		{name: "fallback", parts: nil, want: "rds_resource"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := rdsResourceName(tt.parts...)
			if got != tt.want {
				t.Fatalf("rdsResourceName() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRDSCompositeResourceName(t *testing.T) {
	if got, want := rdsCompositeResourceName(), "rds_resource"; got != want {
		t.Fatalf("rdsCompositeResourceName() = %q, want %q", got, want)
	}
	if got, want := rdsCompositeResourceName("cluster-1", "db-1"), "9_cluster-1__4_db-1"; got != want {
		t.Fatalf("rdsCompositeResourceName() = %q, want %q", got, want)
	}
	first := rdsCompositeResourceName("ab", "c")
	second := rdsCompositeResourceName("a", "bc")
	if first == second {
		t.Fatalf("rdsCompositeResourceName collision: %q == %q", first, second)
	}
}

func TestRDSIAMRoleResourceName(t *testing.T) {
	tests := []struct {
		name string
		arn  string
		want string
	}{
		{
			name: "role with path",
			arn:  "arn:aws:iam::123456789012:role/service-role/rds-monitoring-role",
			want: "service-role/rds-monitoring-role",
		},
		{
			name: "plain role",
			arn:  "arn:aws:iam::123456789012:role/rds-monitoring-role",
			want: "rds-monitoring-role",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := rdsIAMRoleResourceName(tt.arn)
			if got != tt.want {
				t.Fatalf("rdsIAMRoleResourceName() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRDSCustomClusterEndpoint(t *testing.T) {
	tests := []struct {
		name     string
		endpoint rdstypes.DBClusterEndpoint
		want     bool
	}{
		{name: "custom", endpoint: rdstypes.DBClusterEndpoint{
			EndpointType: aws.String("CUSTOM"), Status: aws.String("available"), CustomEndpointType: aws.String("ANY"),
		}, want: true},
		{name: "writer not supported", endpoint: rdstypes.DBClusterEndpoint{
			EndpointType: aws.String("CUSTOM"), Status: aws.String("available"), CustomEndpointType: aws.String("WRITER"),
		}},
		{name: "deleting", endpoint: rdstypes.DBClusterEndpoint{
			EndpointType: aws.String("CUSTOM"), Status: aws.String("deleting"), CustomEndpointType: aws.String("READER"),
		}},
		{name: "reader", endpoint: rdstypes.DBClusterEndpoint{EndpointType: aws.String("READER")}, want: false},
		{name: "empty", endpoint: rdstypes.DBClusterEndpoint{}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := rdsCustomClusterEndpoint(tt.endpoint)
			if got != tt.want {
				t.Fatalf("rdsCustomClusterEndpoint() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRDSDefaultDBProxyEndpoint(t *testing.T) {
	if !rdsDefaultDBProxyEndpoint(rdstypes.DBProxyEndpoint{IsDefault: aws.Bool(true)}) {
		t.Fatal("rdsDefaultDBProxyEndpoint() = false, want true")
	}
	if rdsDefaultDBProxyEndpoint(rdstypes.DBProxyEndpoint{IsDefault: aws.Bool(false)}) {
		t.Fatal("rdsDefaultDBProxyEndpoint() = true, want false")
	}
	if rdsDefaultDBProxyEndpoint(rdstypes.DBProxyEndpoint{}) {
		t.Fatal("rdsDefaultDBProxyEndpoint() = true for nil flag, want false")
	}
}

func TestRDSDefaultDBProxyTargetGroup(t *testing.T) {
	if !rdsDefaultDBProxyTargetGroup(rdstypes.DBProxyTargetGroup{IsDefault: aws.Bool(true)}) {
		t.Fatal("rdsDefaultDBProxyTargetGroup() = false, want true")
	}
	if rdsDefaultDBProxyTargetGroup(rdstypes.DBProxyTargetGroup{IsDefault: aws.Bool(false)}) {
		t.Fatal("rdsDefaultDBProxyTargetGroup() = true, want false")
	}
	if rdsDefaultDBProxyTargetGroup(rdstypes.DBProxyTargetGroup{}) {
		t.Fatal("rdsDefaultDBProxyTargetGroup() = true for nil flag, want false")
	}
}

func TestRDSStatusImportable(t *testing.T) {
	tests := []struct {
		status string
		want   bool
	}{
		{"available", true},
		{"backing-up", true},
		{"stopped", true},
		{"deleting", false},
		{"creating", false},
		{"failed", false},
		{"migration-failed", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.status, func(t *testing.T) {
			if got := rdsStatusImportable(tt.status); got != tt.want {
				t.Fatalf("rdsStatusImportable(%q) = %v, want %v", tt.status, got, tt.want)
			}
		})
	}
}

func TestRDSRoleAssociationStatusImportable(t *testing.T) {
	if !rdsRoleAssociationStatusImportable("ACTIVE") {
		t.Fatal("ACTIVE role association should be importable")
	}
	if rdsRoleAssociationStatusImportable("PENDING") {
		t.Fatal("PENDING role association should be skipped")
	}
	if rdsRoleAssociationStatusImportable("") {
		t.Fatal("empty role association status should be skipped")
	}
}

func TestRDSClusterRoleAssociationImportIDSupported(t *testing.T) {
	if !rdsClusterRoleAssociationImportIDSupported("arn:aws:iam::123456789012:role/service-role/rds-role") {
		t.Fatal("role ARN without comma should be supported")
	}
	if rdsClusterRoleAssociationImportIDSupported("arn:aws:iam::123456789012:role/service-role/rds,role") {
		t.Fatal("cluster role ARN with comma should be skipped")
	}
}
