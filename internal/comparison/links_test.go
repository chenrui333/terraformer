// SPDX-License-Identifier: Apache-2.0

package comparison

import (
	"encoding/json"
	"strings"
	"testing"
)

const linked = `{"version":1,"provider":"aws","account":"111111111111","region":"us-east-1","collections":[
	{"type":"aws_db_instance","status":"complete","resources":[{"id":"db-A","ownership":"account","config":{"engine":"postgres","engine_version":"16","private_key":"never printed"},"links":[{"relation":"private-network","type":"aws_vpc","id":"shared","account":"111111111111","region":"us-east-1"}]}]},
	{"type":"aws_vpc","status":"complete","resources":[{"id":"shared","name":"same","ownership":"account"},{"id":"other","name":"same","ownership":"account"}]}]}`

const migrationPairs = `{"left":{"account":"111111111111","region":"us-east-1"},"right":{"account":"222222222222","region":"us-west-2"},"pairs":[
	{"logical_id":"database","type":"aws_db_instance","left":"db-A","right":"db-B","expected":[{"field":"engine_version","left":"16","right":"17"}]},
	{"logical_id":"network","type":"aws_vpc","left":"shared","right":"new"},
	{"logical_id":"other","type":"aws_vpc","left":"other","right":"other"}]}`

func TestTypedMigration(t *testing.T) {
	right := strings.NewReplacer("111111111111", "222222222222", "us-east-1", "us-west-2", "shared", "new", "db-A", "db-B", `"16"`, `"17"`).Replace(linked)
	for _, tc := range []struct{ name, change, kind, readiness string }{
		{"mapped", `"id":"new"`, "", "partial_projection"},
		{"retargeted", `"id":"other"`, "drift", "review_changes"},
		{"unresolved name", `"id":"same"`, "ambiguous", "resolve_identity"},
		{"inferred", `"id":"other","inferred":true`, "unknown", "incomplete"},
		{"foreign ID collision", `"id":"new","account":"333333333333"`, "ambiguous", "resolve_identity"},
		{"wrong region", `"id":"new","region":"us-east-1"`, "ambiguous", "resolve_identity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			destination := strings.Replace(right, `"id":"new","account":"222222222222","region":"us-west-2"`, tc.change, 1)
			r := compareJSON(t, linked, destination, migrationPairs)
			if r.Compared != 3 || len(r.Migration) != 2 || r.Migration[0].Readiness != tc.readiness {
				t.Fatalf("wrong configuration parity or readiness: %+v", r)
			}
			if p := r.Migration[0].Configuration; p.Equal != 1 || p.Expected != 1 || p.Unobserved == 0 || p.Unknown+p.Drift != 0 {
				t.Fatalf("unexpected configuration parity: %+v", p)
			}
			if len(r.Findings) == 0 || r.Findings[0].Kind != "expected" || r.Findings[0].Field != "engine_version" {
				t.Fatalf("missing scoped exception: %+v", r)
			}
			if tc.kind == "" && len(r.Findings) != 1 || tc.kind != "" && (len(r.Findings) != 2 || r.Findings[1].Field != "dependencies" || r.Findings[1].Kind != tc.kind) {
				t.Fatalf("unexpected relationship verdict: %+v", r)
			}
			data, err := json.Marshal(r)
			if err != nil || strings.Contains(string(data), "private") || strings.Contains(string(data), "333333333333") {
				t.Fatalf("non-public metadata in output: %s (%v)", data, err)
			}
		})
	}
}

func TestUnresolvedGatewayPreservesObservedRouteDrift(t *testing.T) {
	const left = `{"version":1,"provider":"aws","account":"111111111111","region":"us-east-1","collections":[
		{"type":"aws_route_table","status":"complete","resources":[
			{"id":"rtb-12345678","ownership":"account","dependencies":["lgw-11111111111111111"],
			 "links":[{"relation":"route","type":"aws_nat_gateway","id":"nat-12345678","account":"111111111111"}]}]},
		{"type":"aws_nat_gateway","status":"complete","resources":[
			{"id":"nat-12345678","ownership":"account"},{"id":"nat-87654321","ownership":"account"}]}]}`
	right := strings.Replace(left, "nat-12345678", "nat-87654321", 1)
	r := compareJSON(t, left, right, "")
	if len(r.Findings) != 2 || r.Findings[0].Kind != "ambiguous" || r.Findings[1].Kind != "drift" {
		t.Fatalf("expected both the unresolved local gateway and the NAT route change: %+v", r)
	}
	for _, f := range r.Findings {
		if f.Type != "aws_route_table" || f.Field != "dependencies" {
			t.Fatalf("unexpected finding: %+v", f)
		}
	}
}

func TestUnresolvedPeerDoesNotHideObservedRemoval(t *testing.T) {
	const snapshot = `{"version":1,"provider":"aws","account":"111111111111","region":"us-east-1","collections":[
		{"type":"aws_route_table","status":"complete","resources":[{"id":"rtb-12345678","ownership":"account","links":[
			{"relation":"route","type":"aws_nat_gateway","id":"nat-12345678"},
			{"relation":"route","type":"aws_nat_gateway","id":"nat-87654321"}]}]},
		{"type":"aws_nat_gateway","status":"complete","resources":[{"id":"nat-12345678","ownership":"account"}]}]}`
	empty := strings.Split(snapshot, `"links":`)[0] + `"links":[]}]},{"type":"aws_nat_gateway","status":"complete","resources":[{"id":"nat-12345678","ownership":"account"}]}]}`
	for _, inputs := range [][2]string{{snapshot, empty}, {empty, snapshot}} {
		r := compareJSON(t, inputs[0], inputs[1], "")
		if len(r.Findings) != 2 || r.Findings[0].Kind != "ambiguous" || r.Findings[1].Kind != "drift" || r.Findings[1].Field != "dependencies" {
			t.Fatalf("unresolved route hid another observed route change: %+v", r)
		}
	}
}

func TestInferredNetworkRequiresObservedOwners(t *testing.T) {
	const snapshot = `{"version":1,"provider":"aws","account":"111111111111","region":"us-east-1","collections":[
		{"type":"aws_rds_cluster","status":"complete","resources":[{"id":"db","ownership":"account","links":[
			{"relation":"uses","type":"aws_security_group","id":"sg-a","inferred":true}]}]},
		{"type":"aws_security_group","status":"complete","resources":[{"id":"sg-a","ownership":"account","dependencies":["net"]}]},
		{"type":"aws_vpc","status":"complete","resources":[{"id":"net","ownership":"account"}]}]}`
	const pairs = `{"left":{"account":"111111111111","region":"us-east-1"},"right":{"account":"111111111111","region":"us-east-1"},"pairs":[{"type":"aws_security_group","logical_id":"group","left":"sg-a","right":"sg-a"}]}`
	for _, tc := range []struct {
		name, from, to string
		aligned        bool
	}{
		{"matched", "", "", true},
		{"explicit opposite", `,"inferred":true`, "", true},
		{"unverified ownership", `"sg-a","ownership":"account"`, `"sg-a","ownership":"unknown"`, false},
		{"external without owner", `"sg-a","ownership":"account"`, `"sg-a","ownership":"external"`, false},
		{"wrong scope", `"inferred":true`, `"inferred":true,"account":"333333333333"`, false},
		{"missing target", `"sg-a","inferred"`, `"sg-b","inferred"`, false},
		{"partial target", `"aws_security_group","status":"complete"`, `"aws_security_group","status":"incomplete"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			right := strings.Replace(snapshot, tc.from, tc.to, 1)
			r := compareJSON(t, snapshot, right, pairs)
			if tc.aligned {
				if len(r.Findings) != 0 {
					t.Fatalf("independently verified network references: %+v", r)
				}
			} else if len(r.Findings) == 0 || r.Findings[0].Type != "aws_rds_cluster" || r.Findings[0].Kind != "unknown" {
				t.Fatalf("unverified relationship did not remain unknown: %+v", r)
			}
		})
	}
}

func TestSharedOwnerRequiresExplicitBinding(t *testing.T) {
	shared := strings.Replace(linked, `"id":"shared","name":"same","ownership":"account"`, `"id":"shared","ownership":"external","owner_account":"333333333333"`, 1)
	shared = strings.Replace(shared, `"id":"shared","account":"111111111111"`, `"id":"shared","account":"333333333333"`, 1)
	if r := compareJSON(t, shared, shared, ""); r.Compared != 2 || len(r.Findings) != 3 || r.Findings[0].Kind != "ambiguous" {
		t.Fatalf("implicitly paired external target: %+v", r)
	}
	const mapping = `{"left":{"account":"111111111111","region":"us-east-1"},"right":{"account":"111111111111","region":"us-east-1"},"pairs":[{"type":"aws_vpc","logical_id":"shared_net","left":"shared","right":"shared","left_owner":"333333333333","right_owner":"333333333333"}]}`
	for _, bad := range []string{strings.Replace(mapping, `,"left_owner":"333333333333"`, "", 1), strings.Replace(mapping, "333333333333", "444444444444", 1)} {
		if _, err := Compare(strings.NewReader(shared), strings.NewReader(shared), strings.NewReader(bad)); err == nil {
			t.Fatal("mapping ignored missing or incorrect owner binding")
		}
	}
	r := compareJSON(t, shared, shared, mapping)
	if r.Compared != 3 || len(r.Findings) != 0 || r.Migration[1].OwnershipReview != 1 || r.Migration[1].Readiness != "review_ownership" {
		t.Fatalf("reviewed owner did not resolve: %+v", r)
	}
	inferred := strings.Replace(shared, `"id":"shared","account":"333333333333"`, `"id":"shared","inferred":true`, 1)
	if r := compareJSON(t, inferred, inferred, mapping); len(r.Findings) != 0 || r.Migration[1].OwnershipReview != 1 {
		t.Fatalf("verified foreign target lost its ownership review: %+v", r)
	}
	if r := compareJSON(t, inferred, inferred, ""); len(r.Findings) != 3 || r.Findings[0].Kind != "unknown" {
		t.Fatalf("matched foreign network without a reviewed mapping: %+v", r)
	}
	wrong := strings.Replace(shared, `"id":"shared","account":"333333333333"`, `"id":"shared","account":"111111111111"`, 1)
	if r := compareJSON(t, shared, wrong, mapping); len(r.Findings) != 1 || r.Findings[0].Kind != "ambiguous" {
		t.Fatalf("explicit account rewritten to foreign owner: %+v", r)
	}
}
