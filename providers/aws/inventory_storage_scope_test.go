// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"net/http"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestInventoryStorageReplicaScope(t *testing.T) {
	c := dataScan(t, "aws_db_instance", func(*http.Request) (*http.Response, error) {
		return discoveryXML(200, `<DescribeDBInstancesResponse><DescribeDBInstancesResult><DBInstances><DBInstance>
<DBInstanceIdentifier>copy</DBInstanceIdentifier><DbiResourceId>db-ABCDEFGHIJKLMNOPQRSTUVWXYZ</DbiResourceId><DBInstanceArn>arn:aws:rds:us-east-1:123456789012:db:copy</DBInstanceArn><Engine>mysql</Engine><DBInstanceStatus>available</DBInstanceStatus>
<ReadReplicaSourceDBInstanceIdentifier>arn:aws:rds:us-west-2:123456789012:db:primary</ReadReplicaSourceDBInstanceIdentifier>
</DBInstance></DBInstances></DescribeDBInstancesResult></DescribeDBInstancesResponse>`)
	})
	if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Config["replica_source"] != "arn:aws:rds:us-west-2:123456789012:db:primary" || len(c.Resources[0].Dependencies) != 0 || len(c.Resources[0].Links) != 0 {
		t.Fatal(c)
	}
}

func TestInventoryStorageUnverifiedDomain(t *testing.T) {
	c := dataScan(t, "aws_opensearch_outbound_connection", func(*http.Request) (*http.Response, error) {
		return discoveryXML(200, `{"Connections":[{"ConnectionId":"ccs-1234","LocalDomainInfo":{"AWSDomainInformation":{"DomainName":"orders","OwnerId":"123456789012","Region":"us-east-1"}},"RemoteDomainInfo":{"AWSDomainInformation":{"DomainName":"orders","Region":"us-east-1"}}}]}`)
	})
	if c.Status != inventory.Incomplete || len(c.Resources) != 1 || len(c.Resources[0].Links) != 1 || c.Resources[0].Links[0].Relation != "local-domain" {
		t.Fatal("remote domain without an owner must not be resolved locally")
	}
}
