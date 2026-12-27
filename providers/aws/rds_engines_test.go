// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"net/http"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

// The RDS API lists the objects of RDS, DocumentDB and Neptune together. Each
// one belongs to a single service.
func TestDatabaseEnginesHaveOneOwner(t *testing.T) {
	pages := map[string]string{
		"DescribeDBClusters": `<DBClusters>
			<DBCluster><DBClusterIdentifier>orders</DBClusterIdentifier><Engine>aurora-mysql</Engine><Status>available</Status><DBSubnetGroup>shared</DBSubnetGroup>
				<DBClusterMembers><DBClusterMember><DBInstanceIdentifier>orders-1</DBInstanceIdentifier></DBClusterMember></DBClusterMembers></DBCluster>
			<DBCluster><DBClusterIdentifier>documents</DBClusterIdentifier><Engine>docdb</Engine><Status>available</Status><DBSubnetGroup>documents</DBSubnetGroup>
				<DBClusterMembers><DBClusterMember><DBInstanceIdentifier>documents-1</DBInstanceIdentifier></DBClusterMember></DBClusterMembers></DBCluster>
			<DBCluster><DBClusterIdentifier>graph</DBClusterIdentifier><Engine>neptune</Engine><Status>available</Status><DBSubnetGroup>graph</DBSubnetGroup>
				<DBClusterMembers><DBClusterMember><DBInstanceIdentifier>graph-1</DBInstanceIdentifier></DBClusterMember></DBClusterMembers></DBCluster>
		</DBClusters>`,
		"DescribeDBInstances": `<DBInstances>
			<DBInstance><DBInstanceIdentifier>orders-1</DBInstanceIdentifier><Engine>aurora-mysql</Engine><DBInstanceStatus>available</DBInstanceStatus><DBClusterIdentifier>orders</DBClusterIdentifier></DBInstance>
			<DBInstance><DBInstanceIdentifier>documents-1</DBInstanceIdentifier><Engine>docdb</Engine><DBInstanceStatus>available</DBInstanceStatus><DBClusterIdentifier>documents</DBClusterIdentifier></DBInstance>
			<DBInstance><DBInstanceIdentifier>graph-1</DBInstanceIdentifier><Engine>neptune</Engine><DBInstanceStatus>available</DBInstanceStatus><DBClusterIdentifier>graph</DBClusterIdentifier></DBInstance>
		</DBInstances>`,
		"DescribeDBClusterParameterGroups": `<DBClusterParameterGroups>
			<DBClusterParameterGroup><DBClusterParameterGroupName>orders</DBClusterParameterGroupName><DBParameterGroupFamily>aurora-mysql8.0</DBParameterGroupFamily></DBClusterParameterGroup>
			<DBClusterParameterGroup><DBClusterParameterGroupName>documents</DBClusterParameterGroupName><DBParameterGroupFamily>docdb5.0</DBParameterGroupFamily></DBClusterParameterGroup>
			<DBClusterParameterGroup><DBClusterParameterGroupName>graph</DBClusterParameterGroupName><DBParameterGroupFamily>neptune1.3</DBParameterGroupFamily></DBClusterParameterGroup>
		</DBClusterParameterGroups>`,
		"DescribeDBParameterGroups": `<DBParameterGroups>
			<DBParameterGroup><DBParameterGroupName>orders-instance</DBParameterGroupName><DBParameterGroupFamily>aurora-mysql8.0</DBParameterGroupFamily></DBParameterGroup>
			<DBParameterGroup><DBParameterGroupName>graph-instance</DBParameterGroupName><DBParameterGroupFamily>neptune1.3</DBParameterGroupFamily></DBParameterGroup>
		</DBParameterGroups>`,
		"DescribeDBSubnetGroups": `<DBSubnetGroups>
			<DBSubnetGroup><DBSubnetGroupName>shared</DBSubnetGroupName></DBSubnetGroup>
			<DBSubnetGroup><DBSubnetGroupName>documents</DBSubnetGroupName></DBSubnetGroup>
			<DBSubnetGroup><DBSubnetGroupName>graph</DBSubnetGroupName></DBSubnetGroup>
			<DBSubnetGroup><DBSubnetGroupName>unused</DBSubnetGroupName></DBSubnetGroup>
		</DBSubnetGroups>`,
		"DescribeDBClusterEndpoints": `<DBClusterEndpoints>
			<DBClusterEndpointList><DBClusterEndpointIdentifier>reports</DBClusterEndpointIdentifier><DBClusterIdentifier>orders</DBClusterIdentifier><EndpointType>CUSTOM</EndpointType><CustomEndpointType>READER</CustomEndpointType><Status>available</Status></DBClusterEndpointList>
			<DBClusterEndpointList><DBClusterEndpointIdentifier>paths</DBClusterEndpointIdentifier><DBClusterIdentifier>graph</DBClusterIdentifier><EndpointType>CUSTOM</EndpointType><CustomEndpointType>READER</CustomEndpointType><Status>available</Status></DBClusterEndpointList>
		</DBClusterEndpoints>`,
	}
	var filters []string
	service := func() AWSService {
		return discoveryService(func(req *http.Request) (*http.Response, error) {
			if err := req.ParseForm(); err != nil {
				return nil, err
			}
			action := req.PostForm.Get("Action")
			if name := req.PostForm.Get("Filters.Filter.1.Name"); name != "" {
				filters = append(filters, action+" "+name+"="+req.PostForm.Get("Filters.Filter.1.Values.Value.1"))
			}
			// Answer with every engine, as if AWS ignored the filter.
			return discoveryXML(200, "<"+action+"Response><"+action+"Result>"+pages[action]+"</"+action+"Result></"+action+"Response>")
		})
	}
	database := &RDSGenerator{AWSService: service()}
	documents := &DocDBGenerator{AWSService: service()}
	graph := &NeptuneGenerator{AWSService: service()}
	for _, tc := range []struct {
		name      string
		load      func() error
		resources func() []terraformutils.Resource
		want      string
	}{
		{"rds", database.InitResources, database.GetResources, "aws_rds_cluster=orders aws_rds_cluster_instance=orders-1 aws_db_parameter_group=orders-instance" +
			" aws_db_subnet_group=shared aws_db_subnet_group=unused aws_rds_cluster_parameter_group=orders aws_rds_cluster_endpoint=reports"},
		{"docdb", documents.InitResources, documents.GetResources, "aws_docdb_cluster=documents aws_docdb_cluster_instance=documents-1 aws_docdb_subnet_group=documents aws_docdb_cluster_parameter_group=documents"},
		{"neptune", graph.InitResources, graph.GetResources, "aws_neptune_cluster=graph aws_neptune_cluster_instance=graph-1 aws_neptune_cluster_endpoint=graph:paths" +
			" aws_neptune_cluster_parameter_group=graph aws_neptune_parameter_group=graph-instance aws_neptune_subnet_group=graph"},
	} {
		filters = nil
		if err := tc.load(); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := rdsTestIdentities(tc.resources()); got != tc.want {
			t.Errorf("%s:\ngot  %s\nwant %s", tc.name, got, tc.want)
		}
		wantFilters := map[string][]string{
			"docdb":   {"DescribeDBClusters engine=docdb"},
			"neptune": {"DescribeDBClusters engine=neptune", "DescribeDBInstances engine=neptune"},
		}[tc.name]
		if !stringSlicesEqual(filters, wantFilters) {
			t.Errorf("%s: sent filters %v, want %v", tc.name, filters, wantFilters)
		}
	}
}

// A filter for one Neptune type does not list the clusters as resources, but
// other types still depend on them.
func TestNeptuneFilteredTypesNeedTheirCluster(t *testing.T) {
	pages := map[string]string{
		"DescribeDBClusters": `<DBClusters><DBCluster><DBClusterIdentifier>graph</DBClusterIdentifier><Engine>neptune</Engine><Status>available</Status><DBSubnetGroup>graph</DBSubnetGroup></DBCluster></DBClusters>`,
		"DescribeDBSubnetGroups": `<DBSubnetGroups><DBSubnetGroup><DBSubnetGroupName>orders</DBSubnetGroupName></DBSubnetGroup>
			<DBSubnetGroup><DBSubnetGroupName>graph</DBSubnetGroupName></DBSubnetGroup></DBSubnetGroups>`,
	}
	g := &NeptuneGenerator{AWSService: discoveryService(func(req *http.Request) (*http.Response, error) {
		if err := req.ParseForm(); err != nil {
			return nil, err
		}
		action := req.PostForm.Get("Action")
		return discoveryXML(200, "<"+action+"Response><"+action+"Result>"+pages[action]+"</"+action+"Result></"+action+"Response>")
	})}
	if err := g.ParseFilters([]string{"neptune_subnet_group=graph"}); err != nil {
		t.Fatal(err)
	}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	if got, want := rdsTestIdentities(g.Resources), "aws_neptune_subnet_group=graph"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
