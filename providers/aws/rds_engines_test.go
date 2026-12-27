// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"net/http"
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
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
			<DBCluster><DBClusterIdentifier>paths</DBClusterIdentifier><Engine>neptune</Engine><Status>available</Status><DBSubnetGroup>default</DBSubnetGroup></DBCluster>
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
			<DBSubnetGroup><DBSubnetGroupName>default</DBSubnetGroupName></DBSubnetGroup>
			<DBSubnetGroup><DBSubnetGroupName>unused</DBSubnetGroupName></DBSubnetGroup>
		</DBSubnetGroups>`,
		"DescribeDBClusterEndpoints": `<DBClusterEndpoints>
			<DBClusterEndpointList><DBClusterEndpointIdentifier>reports</DBClusterEndpointIdentifier><DBClusterIdentifier>orders</DBClusterIdentifier><EndpointType>CUSTOM</EndpointType><CustomEndpointType>READER</CustomEndpointType><Status>available</Status></DBClusterEndpointList>
			<DBClusterEndpointList><DBClusterEndpointIdentifier>changing</DBClusterEndpointIdentifier><DBClusterIdentifier>orders</DBClusterIdentifier><EndpointType>CUSTOM</EndpointType><CustomEndpointType>READER</CustomEndpointType><Status>modifying</Status></DBClusterEndpointList>
			<DBClusterEndpointList><DBClusterIdentifier>orders</DBClusterIdentifier><EndpointType>READER</EndpointType><Status>creating</Status></DBClusterEndpointList>
			<DBClusterEndpointList><DBClusterEndpointIdentifier>paths</DBClusterEndpointIdentifier><DBClusterIdentifier>graph</DBClusterIdentifier><EndpointType>CUSTOM</EndpointType><CustomEndpointType>READER</CustomEndpointType><Status>available</Status></DBClusterEndpointList>
		</DBClusterEndpoints>`,
		"DescribeEventSubscriptions": `<EventSubscriptionsList>
			<EventSubscription><CustSubscriptionId>orders-events</CustSubscriptionId><Status>active</Status><SourceType>db-cluster</SourceType><SourceIdsList><SourceId>orders</SourceId></SourceIdsList></EventSubscription>
			<EventSubscription><CustSubscriptionId>document-events</CustSubscriptionId><Status>active</Status><SourceType>db-cluster</SourceType><SourceIdsList><SourceId>documents</SourceId></SourceIdsList></EventSubscription>
			<EventSubscription><CustSubscriptionId>document-instances</CustSubscriptionId><Status>active</Status><SourceType>db-instance</SourceType><SourceIdsList><SourceId>documents-1</SourceId></SourceIdsList></EventSubscription>
			<EventSubscription><CustSubscriptionId>graph-events</CustSubscriptionId><Status>active</Status><SourceType>db-instance</SourceType><SourceIdsList><SourceId>graph-1</SourceId></SourceIdsList></EventSubscription>
			<EventSubscription><CustSubscriptionId>mixed-events</CustSubscriptionId><Status>active</Status><SourceType>db-cluster</SourceType><SourceIdsList><SourceId>documents</SourceId><SourceId>graph</SourceId></SourceIdsList></EventSubscription>
			<EventSubscription><CustSubscriptionId>unnamed-events</CustSubscriptionId><Status>active</Status><SourceType>db-cluster</SourceType></EventSubscription>
			<EventSubscription><CustSubscriptionId>all-events</CustSubscriptionId><Status>active</Status></EventSubscription>
			<EventSubscription><CustSubscriptionId>same-name</CustSubscriptionId><Status>active</Status><SourceType>db-snapshot</SourceType><SourceIdsList><SourceId>documents</SourceId></SourceIdsList></EventSubscription>
		</EventSubscriptionsList>`,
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
	skips := map[string]*importreport.Skips{"rds": {}, "docdb": {}, "neptune": {}}
	database.CollectSkips(skips["rds"])
	documents.CollectSkips(skips["docdb"])
	graph.CollectSkips(skips["neptune"])
	for _, tc := range []struct {
		name      string
		load      func() error
		resources func() []terraformutils.Resource
		want      string
		skipped   []importreport.Skip
	}{
		{"rds", database.InitResources, database.GetResources, "aws_rds_cluster=orders aws_rds_cluster_instance=orders-1 aws_db_parameter_group=orders-instance" +
			" aws_db_subnet_group=shared aws_db_subnet_group=default aws_db_subnet_group=unused" +
			" aws_db_event_subscription=orders-events aws_db_event_subscription=mixed-events aws_db_event_subscription=unnamed-events aws_db_event_subscription=all-events aws_db_event_subscription=same-name" +
			" aws_rds_cluster_parameter_group=orders aws_rds_cluster_endpoint=reports", []importreport.Skip{
			{Reason: importreport.ReasonNotReady, Type: "aws_rds_cluster_endpoint", Objects: 1},
			{Reason: importreport.ReasonOwnership, Type: "aws_db_event_subscription", Objects: 3},
			{Reason: importreport.ReasonOwnership, Type: "aws_db_subnet_group", Objects: 2},
		}},
		{"docdb", documents.InitResources, documents.GetResources, "aws_docdb_cluster=documents aws_docdb_cluster_instance=documents-1 aws_docdb_subnet_group=documents aws_docdb_cluster_parameter_group=documents" +
			" aws_docdb_event_subscription=document-events aws_docdb_event_subscription=document-instances", []importreport.Skip{
			{Reason: importreport.ReasonOwnership, Type: "aws_docdb_event_subscription", Objects: 6},
			{Reason: importreport.ReasonOwnership, Type: "aws_docdb_subnet_group", Objects: 4},
		}},
		{"neptune", graph.InitResources, graph.GetResources, "aws_neptune_cluster=graph aws_neptune_cluster=paths aws_neptune_cluster_instance=graph-1 aws_neptune_cluster_endpoint=graph:paths" +
			" aws_neptune_cluster_parameter_group=graph aws_neptune_parameter_group=graph-instance aws_neptune_subnet_group=graph aws_neptune_event_subscription=graph-events", []importreport.Skip{
			{Reason: importreport.ReasonOwnership, Type: "aws_neptune_event_subscription", Objects: 7},
			{Reason: importreport.ReasonOwnership, Type: "aws_neptune_subnet_group", Objects: 4},
		}},
	} {
		filters = nil
		if err := tc.load(); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := rdsTestIdentities(tc.resources()); got != tc.want {
			t.Errorf("%s:\ngot  %s\nwant %s", tc.name, got, tc.want)
		}
		if got := skips[tc.name].All(); !slices.Equal(got, tc.skipped) {
			t.Errorf("%s: left out %v, want %v", tc.name, got, tc.skipped)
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
