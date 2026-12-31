// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// reviewObject is one remote object and the state types that can mean it.
type reviewObject struct {
	kind, id, arn string
	aliases       []string
}

func reviewObjects() (databaseObjects, all []reviewObject) {
	const rds = "arn:aws:rds:us-east-1:" + testAccount
	objects := []reviewObject{
		{kind: "aws_vpc", id: "vpc-0123456789abcdef0", arn: "arn:aws:ec2:us-east-1:" + testAccount + ":vpc/vpc-0123456789abcdef0", aliases: []string{"aws_default_vpc"}},
		{kind: "aws_security_group", id: "sg-0123456789abcdef0", aliases: []string{"aws_security_group_rule"}},
		{kind: "aws_kms_alias", id: "alias/app"},
		{kind: "aws_db_instance", id: "db-ABCDEFGHIJKLMNOPQRSTUVWXYZ", arn: rds + ":db:orders", aliases: databases[1]},
	}
	for _, kind := range databases[0] {
		objects = append(objects, reviewObject{kind, "orders", rds + ":cluster:orders", databases[0]})
	}
	for _, kind := range databases[1][1:] {
		objects = append(objects, reviewObject{kind, "orders", rds + ":db:orders", databases[1]})
	}
	for _, tc := range vettedCases() {
		if DatabaseClass(tc.kind) == "" {
			objects = append(objects, reviewObject{kind: tc.kind, id: tc.resource.ID, arn: tc.arn})
		}
	}
	return slices.DeleteFunc(slices.Clone(objects), func(o reviewObject) bool {
		_, canMove := ProposalEligibility(o.kind)
		return !canMove || DatabaseClass(o.kind) == ""
	}), objects
}

func pick[T any](r *rand.Rand, values ...T) T { return values[r.IntN(len(values))] }

type stateObject struct{ kind, id string }

// randomState writes a state whose resources can be unprintable, incomplete or
// in conflict with each other.
func randomState(t *testing.T, r *rand.Rand, objects []reviewObject, lineage string) (string, []stateObject) {
	t.Helper()
	var resources []any
	var written []stateObject
	for n := range 1 + r.IntN(2) {
		o := pick(r, objects...)
		kind := o.kind
		if len(o.aliases) > 0 && r.IntN(2) == 0 {
			kind = pick(r, o.aliases...)
		}
		id := o.id
		attributes := map[string]any{"id": id}
		if DatabaseClass(kind) == "aws_db_instance" {
			id = "orders"
			attributes = map[string]any{"id": id, "identifier": id, "dbi_resource_id": "db-ABCDEFGHIJKLMNOPQRSTUVWXYZ", "engine": pick(r, "", "docdb", "neptune", "aurora-mysql", "postgres")}
			if kind == "aws_db_instance" {
				attributes["id"] = attributes["dbi_resource_id"]
			}
			if r.IntN(4) == 0 {
				delete(attributes, "dbi_resource_id")
			}
		}
		switch r.IntN(12) {
		case 0:
			id, attributes["id"] = "", ""
		case 1:
			id, attributes["id"] = "a,b", "a,b"
		}
		if DatabaseClass(kind) != "" && id == "orders" && r.IntN(8) == 0 {
			attributes["id"] = o.arn // The provider accepts it, too.
		}
		if o.arn != "" && r.IntN(2) == 0 {
			attributes["arn"] = o.arn
		}
		instance := map[string]any{"attributes": attributes}
		if key := pick[any](r, nil, nil, nil, nil, nil, nil, nil, nil, 0, -1, "a", "a,b", `x"]y`, "é", "${z}", ""); key != nil {
			instance["index_key"] = key
		}
		if r.IntN(8) == 0 {
			instance["deposed"] = pick(r, "0123abcd", "no")
		}
		if r.IntN(8) == 0 {
			instance["status"] = "tainted"
		}
		resource := map[string]any{"mode": "managed", "type": kind, "name": fmt.Sprint("old", n), "provider": `provider["registry.terraform.io/hashicorp/aws"]`, "instances": []any{instance}}
		if module := pick(r, "", "", "", "", "", "", "module.a", `module.a["b"]`, `module.a["b,c"]`, "module.é", "bad module"); module != "" {
			resource["module"] = module
		}
		resources, written = append(resources, resource), append(written, stateObject{kind, id})
	}
	if r.IntN(2) == 0 { // Proves the scope of a state without a binding.
		const id = "vpc-0fedcba9876543210"
		resources = append(resources, map[string]any{"mode": "managed", "type": "aws_vpc", "name": "scope", "provider": `provider["registry.terraform.io/hashicorp/aws"]`,
			"instances": []any{map[string]any{"attributes": map[string]any{"id": id, "arn": "arn:aws:ec2:us-east-1:" + testAccount + ":vpc/" + id}}}})
	}
	raw, err := json.Marshal(map[string]any{"version": 4, "lineage": lineage, "resources": resources})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, written
}

// No combination of states, bindings and targets may panic, print an invalid
// block, or propose to take over a database that another state object can own.
func TestReviewProperties(t *testing.T) {
	const reviews = 3000
	competing, objects := reviewObjects()
	blocks, databaseMoves := 0, 0
	for seed := range uint64(reviews) {
		t.Run("", func(t *testing.T) {
			r := rand.New(rand.NewPCG(seed, 24)) //nolint:gosec // Reproducible input.
			// Few objects per review, so that they meet.
			chosen := []reviewObject{pick(r, objects...), pick(r, objects...)}
			if seed%2 == 0 { // Types that compete for one database.
				chosen = []reviewObject{pick(r, competing...)}
			}
			var collections []inventory.Collection
			var targets, bindings, states []string
			for _, o := range chosen {
				if slices.ContainsFunc(collections, func(c inventory.Collection) bool { return c.Type == o.kind }) {
					continue
				}
				row := inventory.Resource{ID: o.id, Name: "orders", Ownership: "account", Evidence: []string{"caller-account", inventory.TagsInspected, inventory.StacksInspected}, Config: map[string]string{"engine": pick(r, "aurora-mysql", "docdb")}}
				collections = append(collections, inventory.Collection{Type: o.kind, Status: pick(r, inventory.Complete, inventory.Complete, inventory.Incomplete), Resources: []inventory.Resource{row}})
				targets = append(targets, "1:"+o.kind+pick(r, ".new", `.new["a"]`, ".old0")+"="+o.id)
			}
			var owned []stateObject
			for n := range 1 + r.IntN(2) {
				path, written := randomState(t, r, chosen, fmt.Sprint("state-", n))
				states, owned = append(states, path), append(owned, written...)
				if r.IntN(4) != 0 {
					bindings = append(bindings, fmt.Sprintf("%d:aws:%s:us-east-1", n+1, testAccount))
				}
			}
			defer func() {
				if v := recover(); v != nil {
					raw, _ := os.ReadFile(states[0])
					t.Fatalf("seed %d: panic: %v\ntargets %v\nstate 1: %s", seed, v, targets, raw)
				}
			}()
			out, err := CompareSnapshot(identitySnapshot(t, "us-east-1", collections...), states, bindings, targets, "")
			if err != nil {
				return // Refused, which is always safe.
			}
			if err := out.Human(io.Discard); err != nil {
				t.Fatal(err)
			}
			if _, err := json.Marshal(out); err != nil {
				t.Fatal(err)
			}
			for _, f := range out.Findings {
				if f.Block == "" {
					continue
				}
				blocks++
				if _, d := hclsyntax.ParseConfig([]byte(f.Block+"\n"), "review.tf", hcl.InitialPos); d.HasErrors() {
					t.Fatalf("seed %d: %s: %v", seed, f.Block, d)
				}
				class := DatabaseClass(f.Type)
				if class == "" || f.Type == "aws_db_instance" {
					continue
				}
				owners, want := 0, 0 // An import needs an object without an owner.
				if strings.HasPrefix(f.Block, "moved") {
					databaseMoves++
					want = 1
				}
				for _, o := range owned {
					if DatabaseClass(o.kind) == class && o.kind != "aws_db_instance" && (o.id == "orders" || o.id == "") {
						owners++
					}
				}
				if owners != want {
					t.Fatalf("seed %d: proposed a database with %d possible owners: %+v, %v", seed, owners, f, owned)
				}
			}
		})
	}
	if blocks < reviews/20 || databaseMoves < 10 {
		t.Fatalf("the reviews hardly propose anything: %d blocks, %d database moves", blocks, databaseMoves)
	}
}
