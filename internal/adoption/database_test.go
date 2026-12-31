// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// Every type of one database class can own the database, so a move must not
// ignore the state of another type.
func TestCompetingDatabaseOwners(t *testing.T) {
	const dbi = "db-ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	cluster := func(kind string) string { return kind + ` "attributes":{"id":"orders"}` }
	member := func(kind string) string {
		return kind + ` "attributes":{"id":"orders","identifier":"orders","dbi_resource_id":"` + dbi + `"}`
	}
	instance := func(name, engine string) string {
		return `aws_db_instance "attributes":{"id":"` + dbi + `","identifier":"` + name + `","dbi_resource_id":"` + dbi + `","engine":"` + engine + `"}`
	}
	standalone := inventory.Collection{Type: "aws_db_instance", Status: inventory.Complete, Resources: []inventory.Resource{{ID: dbi, Name: "orders", Ownership: "external", Config: map[string]string{"engine": "docdb"}}}}
	for _, tc := range []struct {
		name, kind, owner, other string
		scans                    []inventory.Collection
		moves                    bool
	}{
		{name: "RDS owns a DocumentDB cluster", kind: "aws_docdb_cluster", owner: cluster("aws_docdb_cluster"), other: cluster("aws_rds_cluster")},
		{name: "RDS owns a Neptune cluster", kind: "aws_neptune_cluster", owner: cluster("aws_neptune_cluster"), other: cluster("aws_rds_cluster")},
		{name: "DocumentDB owns an RDS cluster", kind: "aws_rds_cluster", owner: cluster("aws_rds_cluster"), other: cluster("aws_docdb_cluster")},
		{name: "another cluster", kind: "aws_docdb_cluster", owner: cluster("aws_docdb_cluster"), other: `aws_rds_cluster "attributes":{"id":"reports"}`, moves: true},
		{name: "RDS owns a DocumentDB member", kind: "aws_docdb_cluster_instance", owner: member("aws_docdb_cluster_instance"), other: member("aws_rds_cluster_instance")},
		{name: "RDS owns it, both scanned", kind: "aws_docdb_cluster_instance", owner: member("aws_docdb_cluster_instance"), other: member("aws_rds_cluster_instance"), scans: []inventory.Collection{standalone}},
		{name: "Neptune owns an RDS member", kind: "aws_rds_cluster_instance", owner: member("aws_rds_cluster_instance"), other: member("aws_neptune_cluster_instance")},
		{name: "standalone instance", kind: "aws_docdb_cluster_instance", owner: member("aws_docdb_cluster_instance"), other: instance("orders", "docdb")},
		{name: "renamed instance", kind: "aws_docdb_cluster_instance", owner: member("aws_docdb_cluster_instance"), other: instance("old", "docdb")},
		{name: "renamed instance, resolved", kind: "aws_docdb_cluster_instance", owner: member("aws_docdb_cluster_instance"), other: instance("old", "docdb"), scans: []inventory.Collection{standalone}},
		{name: "unknown engine", kind: "aws_neptune_cluster_instance", owner: member("aws_neptune_cluster_instance"), other: instance("orders", "")},
		{name: "other engine", kind: "aws_docdb_cluster_instance", owner: member("aws_docdb_cluster_instance"), other: instance("orders", "postgres"), moves: true},
		{name: "Neptune owns an RDS cluster", kind: "aws_rds_cluster", owner: cluster("aws_rds_cluster"), other: cluster("aws_neptune_cluster")},
		{name: "another cluster, RDS scanned", kind: "aws_rds_cluster", owner: cluster("aws_rds_cluster"), other: `aws_docdb_cluster "attributes":{"id":"reports"}`, moves: true},
		{name: "DocumentDB owns an RDS member", kind: "aws_rds_cluster_instance", owner: member("aws_rds_cluster_instance"), other: member("aws_docdb_cluster_instance")},
		{name: "Neptune owns it, both scanned", kind: "aws_rds_cluster_instance", owner: member("aws_rds_cluster_instance"), other: member("aws_neptune_cluster_instance"), scans: []inventory.Collection{standalone}},
		{name: "standalone instance, RDS scanned", kind: "aws_rds_cluster_instance", owner: member("aws_rds_cluster_instance"), other: instance("orders", "aurora-mysql")},
		{name: "other engine, RDS scanned", kind: "aws_rds_cluster_instance", owner: member("aws_rds_cluster_instance"), other: instance("orders", "postgres"), moves: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := inventory.Resource{ID: "orders", Name: "orders", Ownership: "account", Evidence: []string{"caller-account", inventory.TagsInspected, inventory.StacksInspected}, Config: map[string]string{"engine": "aurora-mysql"}}
			s := identitySnapshot(t, "us-east-1", append([]inventory.Collection{{Type: tc.kind, Status: inventory.Complete, Resources: []inventory.Resource{r}}}, tc.scans...)...)
			binding := "aws:" + testAccount + ":us-east-1"
			other := lineageState(t, "other", "", tc.other)
			target := []string{"1:" + tc.kind + ".new=orders"}
			for _, states := range [][]string{
				{identityState(t, "", tc.owner, tc.other)},
				{identityState(t, "", tc.owner), other},
			} {
				bindings := []string{"1:" + binding, "2:" + binding}[:len(states)]
				out, err := CompareSnapshot(s, states, bindings, target, "")
				if err != nil {
					t.Fatal(err)
				}
				for _, f := range out.Findings {
					if f.Type == tc.kind && f.Item == 1 && (f.Block != "") != tc.moves {
						t.Errorf("%d states: %+v", len(states), f)
					}
				}
			}
		})
	}
}

// The report cannot print every address, and an unbound state proves no scope.
// Such an owner still blocks the move.
func TestUnprovenDatabaseOwners(t *testing.T) {
	vpc := `aws_vpc "attributes":{"id":"vpc-0123456789abcdef0","arn":"arn:aws:ec2:us-east-1:` + testAccount + `:vpc/vpc-0123456789abcdef0"}`
	const arn = "arn:aws:rds:us-east-1:" + testAccount + ":cluster:"
	const keyed = ` "index_key":"a,b","attributes":{"id":"orders","dbi_resource_id":"db-ABCDEFGHIJKLMNOPQRSTUVWXYZ"}`
	member := func(kind, id string) string {
		return kind + ` "attributes":{"id":"` + id + `","identifier":"` + id + `","arn":"arn:aws:rds:us-east-1:` + testAccount + `:db:` + id + `"}`
	}
	for _, tc := range []struct {
		name, kind string
		first      []string
		second     []string // In a state without a binding.
		moves      bool
	}{
		{name: "keyed cluster alone", kind: "aws_docdb_cluster", first: []string{"aws_neptune_cluster" + keyed}},
		{name: "keyed cluster", kind: "aws_docdb_cluster", first: []string{`aws_docdb_cluster "attributes":{"id":"orders"}`, "aws_neptune_cluster" + keyed}},
		{name: "keyed cluster, RDS scanned", kind: "aws_rds_cluster", first: []string{`aws_rds_cluster "attributes":{"id":"orders"}`, "aws_neptune_cluster" + keyed}},
		{name: "ARN of another cluster", kind: "aws_rds_cluster", first: []string{`aws_rds_cluster "attributes":{"id":"orders"}`, `aws_neptune_cluster "attributes":{"id":"` + arn + `reports","arn":"` + arn + `reports"}`}, moves: true},
		{name: "unbound ARN of another cluster", kind: "aws_rds_cluster", first: []string{`aws_rds_cluster "attributes":{"id":"orders"}`}, second: []string{vpc, `aws_docdb_cluster "attributes":{"id":"` + arn + `reports"}`}, moves: true},
		{name: "ARN of the cluster", kind: "aws_rds_cluster", first: []string{`aws_rds_cluster "attributes":{"id":"orders"}`, `aws_neptune_cluster "attributes":{"id":"` + arn + `orders"}`}},
		{name: "unbound ARN of the cluster", kind: "aws_rds_cluster", first: []string{`aws_rds_cluster "attributes":{"id":"orders"}`}, second: []string{vpc, `aws_neptune_cluster "attributes":{"id":"` + arn + `orders"}`}},
		{name: "ARN of a snapshot", kind: "aws_rds_cluster", first: []string{`aws_rds_cluster "attributes":{"id":"orders"}`, `aws_neptune_cluster "attributes":{"id":"arn:aws:rds:us-east-1:` + testAccount + `:cluster-snapshot:reports"}`}},
		{name: "keyed member alone", kind: "aws_docdb_cluster_instance", first: []string{"aws_neptune_cluster_instance" + keyed}},
		{name: "unbound member", kind: "aws_docdb_cluster_instance", first: []string{`aws_docdb_cluster_instance "attributes":{"id":"orders"}`}, second: []string{vpc, member("aws_rds_cluster_instance", "orders")}},
		{name: "unbound other member", kind: "aws_docdb_cluster_instance", first: []string{`aws_docdb_cluster_instance "attributes":{"id":"orders"}`}, second: []string{vpc, member("aws_rds_cluster_instance", "reports")}, moves: true},
		{name: "unbound cluster", kind: "aws_docdb_cluster", first: []string{`aws_docdb_cluster "attributes":{"id":"orders"}`}, second: []string{vpc, `aws_neptune_cluster "attributes":{"id":"orders"}`}},
		{name: "unbound cluster with an unreadable ID", kind: "aws_docdb_cluster", first: []string{`aws_docdb_cluster "attributes":{"id":"orders"}`}, second: []string{vpc, `aws_neptune_cluster "attributes":{"id":"Orders,1"}`}},
		{name: "keyed member alone, RDS scanned", kind: "aws_rds_cluster_instance", first: []string{"aws_neptune_cluster_instance" + keyed}},
		{name: "keyed member", kind: "aws_rds_cluster_instance", first: []string{member("aws_rds_cluster_instance", "orders"), "aws_docdb_cluster_instance" + keyed}},
		{name: "unbound member, RDS scanned", kind: "aws_rds_cluster_instance", first: []string{member("aws_rds_cluster_instance", "orders")}, second: []string{vpc, member("aws_neptune_cluster_instance", "orders")}},
		{name: "unbound other member, RDS scanned", kind: "aws_rds_cluster_instance", first: []string{member("aws_rds_cluster_instance", "orders")}, second: []string{vpc, member("aws_neptune_cluster_instance", "reports")}, moves: true},
		{name: "unbound cluster, RDS scanned", kind: "aws_rds_cluster", first: []string{`aws_rds_cluster "attributes":{"id":"orders"}`}, second: []string{vpc, `aws_docdb_cluster "attributes":{"id":"orders"}`}},
		{name: "unbound cluster with an unreadable ID, RDS scanned", kind: "aws_rds_cluster", first: []string{`aws_rds_cluster "attributes":{"id":"orders"}`}, second: []string{vpc, `aws_docdb_cluster "attributes":{"id":"Orders,1"}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := inventory.Resource{ID: "orders", Ownership: "account", Evidence: []string{"caller-account", inventory.TagsInspected, inventory.StacksInspected}}
			s := identitySnapshot(t, "us-east-1", inventory.Collection{Type: tc.kind, Status: inventory.Complete, Resources: []inventory.Resource{r}})
			states := []string{identityState(t, "", tc.first...)}
			if tc.second != nil {
				states = append(states, lineageState(t, "other", "", tc.second...))
			}
			out, err := CompareSnapshot(s, states, []string{"1:aws:" + testAccount + ":us-east-1"}, []string{"1:" + tc.kind + ".new=orders"}, "")
			if err != nil {
				t.Fatal(err)
			}
			if f := out.Findings[0]; (f.Block != "") != tc.moves {
				t.Fatalf("%+v", f)
			}
		})
	}
}

func TestReplicationSubnetGroupIdentity(t *testing.T) {
	const kind = "aws_dms_replication_subnet_group"
	vetted := func(id string) inventory.Collection {
		return inventory.Collection{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{{ID: id, Ownership: "account", Evidence: []string{"caller-account", inventory.TagsInspected, inventory.StacksInspected}}}}
	}
	review := func(id, arn string) (Report, error) {
		state := identityState(t, "", kind+` "attributes":{"id":"`+id+`","replication_subnet_group_arn":"`+arn+`"}`)
		return CompareSnapshot(identitySnapshot(t, "us-east-1", vetted(id)), []string{state}, []string{"1:aws:" + testAccount + ":us-east-1"}, []string{"1:" + kind + ".new=" + id}, "")
	}
	const prefix = "arn:aws:dms:us-east-1:" + testAccount + ":subgrp:"
	if out, err := review("private", prefix+"private"); err != nil || out.Findings[0].Block == "" {
		t.Fatalf("no move: %+v, %v", out, err)
	}
	for _, arn := range []string{prefix + "other", "arn:aws:dms:us-east-1:210987654321:subgrp:private", "arn:aws:dms:eu-west-1:" + testAccount + ":subgrp:private"} {
		if _, err := review("private", arn); err == nil {
			t.Errorf("accepted %s", arn)
		}
	}
	for _, id := range []string{"default", "default-vpc-0123456789abcdef0"} {
		if out, err := review(id, prefix+id); err != nil || out.Findings[0].Block != "" {
			t.Errorf("proposed the group that DMS creates: %+v, %v", out, err)
		}
	}
}
