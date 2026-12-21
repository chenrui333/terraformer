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
	cluster := newRDSClusterResource("primary")
	cluster.InstanceState.Attributes["cluster_identifier"] = "primary"
	cluster.Item = map[string]interface{}{"db_cluster_parameter_group_name": "shared", "db_subnet_group_name": "shared"}
	member := newRDSClusterInstanceResource("writer", "primary")
	member.Item = map[string]interface{}{"cluster_identifier": "primary", "db_parameter_group_name": "shared", "db_subnet_group_name": "external"}
	replica := terraformutils.NewSimpleResource("replica", "replica", "aws_db_instance", "aws", nil)
	replica.Item = map[string]interface{}{"replicate_source_db": "source", "engine": "postgres", "parameter_group_name": "shared"}

	g := &RDSGenerator{}
	g.Resources = []terraformutils.Resource{
		member, replica, cluster,
		group("aws_db_parameter_group", "instance-params"),
		group("aws_rds_cluster_parameter_group", "cluster-params"),
		group("aws_db_subnet_group", "private"),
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
	if _, ok := replica.Item["engine"]; ok {
		t.Error("replica retained conflicting engine")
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
	resource := newRDSClusterResource("cluster-1")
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
	g.addRDSCluster("cluster-1", []rdstypes.DBClusterRole{
		{FeatureName: aws.String("s3Import"), RoleArn: aws.String(roleARN), Status: aws.String("ACTIVE")},
	})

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
	g.addRDSCluster("cluster-1", []rdstypes.DBClusterRole{
		{FeatureName: aws.String("s3Import"), RoleArn: aws.String(commaRoleARN), Status: aws.String("ACTIVE")},
	})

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
		{name: "custom", endpoint: rdstypes.DBClusterEndpoint{EndpointType: aws.String("CUSTOM")}, want: true},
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
