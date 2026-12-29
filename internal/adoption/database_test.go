// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"bytes"
	"os"
	"path/filepath"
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
		{name: "DocumentDB owns an RDS cluster", kind: "aws_rds_cluster", owner: cluster("aws_rds_cluster"), other: cluster("aws_docdb_cluster")},
		{name: "Neptune owns an RDS cluster", kind: "aws_rds_cluster", owner: cluster("aws_rds_cluster"), other: cluster("aws_neptune_cluster")},
		{name: "another cluster", kind: "aws_rds_cluster", owner: cluster("aws_rds_cluster"), other: `aws_docdb_cluster "attributes":{"id":"reports"}`, moves: true},
		{name: "DocumentDB owns an RDS member", kind: "aws_rds_cluster_instance", owner: member("aws_rds_cluster_instance"), other: member("aws_docdb_cluster_instance")},
		{name: "Neptune owns an RDS member", kind: "aws_rds_cluster_instance", owner: member("aws_rds_cluster_instance"), other: member("aws_neptune_cluster_instance")},
		{name: "Neptune owns it, both scanned", kind: "aws_rds_cluster_instance", owner: member("aws_rds_cluster_instance"), other: member("aws_neptune_cluster_instance"), scans: []inventory.Collection{standalone}},
		{name: "standalone instance", kind: "aws_rds_cluster_instance", owner: member("aws_rds_cluster_instance"), other: instance("orders", "aurora-mysql")},
		{name: "other engine", kind: "aws_rds_cluster_instance", owner: member("aws_rds_cluster_instance"), other: instance("orders", "postgres"), moves: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := inventory.Resource{ID: "orders", Name: "orders", Ownership: "account", Evidence: []string{"caller-account", inventory.TagsInspected, inventory.StacksInspected}, Config: map[string]string{"engine": "aurora-mysql"}}
			s := identitySnapshot(t, "us-east-1", append([]inventory.Collection{{Type: tc.kind, Status: inventory.Complete, Resources: []inventory.Resource{r}}}, tc.scans...)...)
			binding := "aws:" + testAccount + ":us-east-1"
			other := relineage(t, identityState(t, "", tc.other))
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
		{name: "keyed cluster", kind: "aws_rds_cluster", first: []string{`aws_rds_cluster "attributes":{"id":"orders"}`, "aws_neptune_cluster" + keyed}},
		{name: "ARN of another cluster", kind: "aws_rds_cluster", first: []string{`aws_rds_cluster "attributes":{"id":"orders"}`, `aws_neptune_cluster "attributes":{"id":"` + arn + `reports","arn":"` + arn + `reports"}`}, moves: true},
		{name: "unbound ARN of another cluster", kind: "aws_rds_cluster", first: []string{`aws_rds_cluster "attributes":{"id":"orders"}`}, second: []string{vpc, `aws_docdb_cluster "attributes":{"id":"` + arn + `reports"}`}, moves: true},
		{name: "ARN of the cluster", kind: "aws_rds_cluster", first: []string{`aws_rds_cluster "attributes":{"id":"orders"}`, `aws_neptune_cluster "attributes":{"id":"` + arn + `orders"}`}},
		{name: "unbound ARN of the cluster", kind: "aws_rds_cluster", first: []string{`aws_rds_cluster "attributes":{"id":"orders"}`}, second: []string{vpc, `aws_neptune_cluster "attributes":{"id":"` + arn + `orders"}`}},
		{name: "ARN of a snapshot", kind: "aws_rds_cluster", first: []string{`aws_rds_cluster "attributes":{"id":"orders"}`, `aws_neptune_cluster "attributes":{"id":"arn:aws:rds:us-east-1:` + testAccount + `:cluster-snapshot:reports"}`}},
		{name: "keyed member alone", kind: "aws_rds_cluster_instance", first: []string{"aws_neptune_cluster_instance" + keyed}},
		{name: "keyed member", kind: "aws_rds_cluster_instance", first: []string{member("aws_rds_cluster_instance", "orders"), "aws_docdb_cluster_instance" + keyed}},
		{name: "unbound member", kind: "aws_rds_cluster_instance", first: []string{member("aws_rds_cluster_instance", "orders")}, second: []string{vpc, member("aws_neptune_cluster_instance", "orders")}},
		{name: "unbound other member", kind: "aws_rds_cluster_instance", first: []string{member("aws_rds_cluster_instance", "orders")}, second: []string{vpc, member("aws_neptune_cluster_instance", "reports")}, moves: true},
		{name: "unbound cluster", kind: "aws_rds_cluster", first: []string{`aws_rds_cluster "attributes":{"id":"orders"}`}, second: []string{vpc, `aws_docdb_cluster "attributes":{"id":"orders"}`}},
		{name: "unbound cluster with an unreadable ID", kind: "aws_rds_cluster", first: []string{`aws_rds_cluster "attributes":{"id":"orders"}`}, second: []string{vpc, `aws_docdb_cluster "attributes":{"id":"Orders,1"}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := inventory.Resource{ID: "orders", Ownership: "account", Evidence: []string{"caller-account", inventory.TagsInspected, inventory.StacksInspected}}
			s := identitySnapshot(t, "us-east-1", inventory.Collection{Type: tc.kind, Status: inventory.Complete, Resources: []inventory.Resource{r}})
			states := []string{identityState(t, "", tc.first...)}
			if tc.second != nil {
				states = append(states, relineage(t, identityState(t, "", tc.second...)))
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

func relineage(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(t.TempDir(), "other.json")
	if err := os.WriteFile(path, bytes.Replace(raw, []byte(`"fixture"`), []byte(`"other"`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
