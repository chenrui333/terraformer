// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"fmt"
	"log"
	"reflect"
	"strconv"
	"testing"

	"github.com/zclconf/go-cty/cty"
)

func TestSimpleReference(t *testing.T) {
	importResources := map[string][]Resource{
		"type1": {prepare("ID1", "type1", map[string]string{
			"type2_ref": "ID2",
		}, map[string]interface{}{
			"type2_ref": "ID2",
		})},
		"type2": {prepareNoAttrs("ID2", "type2")},
	}

	resourceConnections := map[string]map[string][]string{
		"type1": {
			"type2": {"type2_ref", "id"},
		},
	}
	resources := ConnectServices(importResources, true, resourceConnections)

	if !reflect.DeepEqual(resources["type1"][0].Item, map[string]interface{}{
		"type2_ref": "${data.terraform_remote_state.type2.outputs.type2_tfer--name-type2_id}",
	}) {
		t.Errorf("failed to connect %v", resources["type1"][0].Item)
	}
}

func TestManyReferences(t *testing.T) {
	importResources := map[string][]Resource{
		"type1": {prepare("ID1", "type1", map[string]string{
			"type2_ref1": "ID2",
			"type2_ref2": "ID2",
		}, map[string]interface{}{
			"type2_ref1": "ID2",
			"type2_ref2": "ID2",
		})},
		"type2": {prepareNoAttrs("ID2", "type2")},
	}

	resourceConnections := map[string]map[string][]string{
		"type1": {
			"type2": {
				"type2_ref1", "id",
				"type2_ref2", "id",
			},
		},
	}
	resources := ConnectServices(importResources, true, resourceConnections)

	if !reflect.DeepEqual(resources["type1"][0].Item, map[string]interface{}{
		"type2_ref1": "${data.terraform_remote_state.type2.outputs.type2_tfer--name-type2_id}",
		"type2_ref2": "${data.terraform_remote_state.type2.outputs.type2_tfer--name-type2_id}",
	}) {
		t.Errorf("failed to connect %v", resources["type1"][0].Item)
	}
}

func TestResourceGroups(t *testing.T) {
	importResources := map[string][]Resource{
		"group1": {prepare("ID1", "type1", map[string]string{
			"type2_ref1": "ID2",
			"type2_ref2": "ID2",
		}, map[string]interface{}{
			"type2_ref1": "ID2",
			"type2_ref2": "ID2",
		}),
			prepareNoAttrs("ID3", "type3")},
		"group2": {
			prepare("ID2", "type2", map[string]string{
				"uid": "ID2",
			}, map[string]interface{}{
				"uid": "ID2",
			}),
			prepareNoAttrs("ID4", "type4")},
	}

	resourceConnections := map[string]map[string][]string{
		"group1": {
			"group2": {
				"type2_ref1", "uid",
				"type2_ref2", "uid",
			},
		},
	}
	resources := ConnectServices(importResources, true, resourceConnections)

	if !reflect.DeepEqual(resources["group1"][0].Item, map[string]interface{}{
		"type2_ref1": "${data.terraform_remote_state.group2.outputs.type2_tfer--name-type2_uid}",
		"type2_ref2": "${data.terraform_remote_state.group2.outputs.type2_tfer--name-type2_uid}",
	}) {
		t.Errorf("failed to connect %v", resources["group1"][0].Item)
	}
}

func TestNestedReference(t *testing.T) {
	importResources := map[string][]Resource{
		"type1": {prepare("ID1", "type1", map[string]string{
			"nested.type2_ref": "ID2",
		}, mapI("nested", mapI("type2_ref", "ID2")))},
		"type2": {prepareNoAttrs("ID2", "type2")},
	}

	resourceConnections := map[string]map[string][]string{
		"type1": {
			"type2": {"nested.type2_ref", "id"},
		},
	}
	resources := ConnectServices(importResources, true, resourceConnections)

	if !reflect.DeepEqual(resources["type1"][0].Item, mapI("nested", mapI("type2_ref", "${data.terraform_remote_state.type2.outputs.type2_tfer--name-type2_id}"))) {
		t.Errorf("failed to connect %v", resources)
	}
}

func TestConnectServicesNestedListsAndOutputKeys(t *testing.T) {
	const (
		selfLink = "${data.terraform_remote_state.parents.outputs.network_tfer--name-network_self_link}"
		id       = "${data.terraform_remote_state.parents.outputs.subnet_tfer--name-subnet_id}"
		dotted   = "${data.terraform_remote_state.parents.outputs.network_tfer--name-network_meta.0.uid}"
	)
	item := map[string]interface{}{
		"blocks": []interface{}{
			mapI("refs", []interface{}{"net/url", "sub", "net/url", "net", 42}),
			mapI("refs", []string{"sub", "unknown", "net/url"}),
			mapI("other", "sub"),
		},
		"owner": "net/url",
		"uid":   "é/42",
	}
	parents := []Resource{
		prepare("net", "network", map[string]string{"self_link": "net/url", "meta.0.uid": "é/42"}, nil),
		prepareNoAttrs("sub", "subnet"),
	}
	resources := map[string][]Resource{
		"parents": parents,
		"children": {
			{Item: item},
			{Item: mapI("owner", "sub")},
		},
	}
	connections := map[string]map[string][]string{
		"children": {"parents": {"blocks.refs", "id", "owner", "self_link", "uid", "meta.0.uid"}},
	}
	ConnectServices(resources, true, connections)
	want := map[string]interface{}{
		"blocks": []interface{}{
			mapI("refs", []interface{}{selfLink, id, selfLink, "net", 42}),
			mapI("refs", []string{id, "unknown", selfLink}),
			mapI("other", "sub"),
		},
		"owner": selfLink,
		"uid":   dotted,
	}
	if !reflect.DeepEqual(item, want) || resources["children"][1].Item["owner"] != id {
		t.Fatalf("unexpected links: %v, %v", item, resources["children"][1].Item)
	}
}

func TestConnectServicesReorderedDiscovery(t *testing.T) {
	a := prepare("a", "first", map[string]string{"name": "shared", "self_link": ""}, nil)
	b := prepare("b", "second", map[string]string{"name": "shared"}, nil)
	for _, parents := range [][]Resource{{a, b}, {b, a}} {
		item := map[string]any{"ids": []string{"a", "", "b"}, "name": "shared"}
		ConnectServices(map[string][]Resource{"parents": parents, "children": {{Item: item}}}, true,
			map[string]map[string][]string{"children": {"parents": {"ids", "id", "name", "name"}}})
		want := []string{
			"${data.terraform_remote_state.parents.outputs.first_tfer--name-first_id}", "",
			"${data.terraform_remote_state.parents.outputs.second_tfer--name-second_id}",
		}
		if item["name"] != "shared" || !reflect.DeepEqual(item["ids"], want) {
			t.Errorf("ambiguous or empty target changed dependencies: %v", item)
		}
	}
}

func TestConnectServicesReplacementOrder(t *testing.T) {
	const (
		first  = "${data.terraform_remote_state.local.outputs.first_tfer--name-first_id}"
		last   = "${data.terraform_remote_state.local.outputs.last_tfer--name-last_id}"
		second = "${data.terraform_remote_state.local.outputs.second_tfer--name-second_uid}"
	)
	rows := []Resource{
		prepareNoAttrs("duplicate", "first"),
		prepare("duplicate", "second", map[string]string{"uid": "duplicate"}, nil),
		prepareNoAttrs(first, "last"),
	}
	rows[0].Item = map[string]interface{}{
		"refs":    []string{"duplicate", first, "unmatched"},
		"ordered": "duplicate",
	}
	ConnectServices(map[string][]Resource{"group": rows}, false, map[string]map[string][]string{
		"group": {"group": {"refs", "id", "ordered", "uid", "ordered", "id"}},
	})
	// Only the uid pair is unambiguous for "duplicate"; the id pair still
	// resolves the separate literal target without cascading replacements.
	want := map[string]interface{}{"refs": []string{"duplicate", last, "unmatched"}, "ordered": second}
	if !reflect.DeepEqual(rows[0].Item, want) {
		t.Fatalf("got %v, want %v", rows[0].Item, want)
	}
}

func TestConnectServicesCompetingServices(t *testing.T) {
	item := mapI("ref", "shared")
	ConnectServices(map[string][]Resource{
		"children": {{Item: item}},
		"z":        {prepareNoAttrs("shared", "z")},
		"a":        {prepareNoAttrs("shared", "a")},
	}, true, map[string]map[string][]string{
		"children": {"z": {"ref", "id"}, "a": {"ref", "id"}},
	})
	if got := item["ref"]; got != "${data.terraform_remote_state.a.outputs.a_tfer--name-a_id}" {
		t.Fatalf("competing services chose %v, want a", got)
	}
}

func TestConnectServicesSkipsUnpublishedAndNullTargets(t *testing.T) {
	item := map[string]any{"manifest_id": "object", "optional": nil}
	ConnectServices(map[string][]Resource{
		"children": {{Item: item}},
		"parents":  {prepareNoAttrs("object", "kubernetes_manifest"), prepareNoAttrs("<nil>", "other")},
	}, true, map[string]map[string][]string{
		"children": {"parents": {"manifest_id", "id", "optional", "id"}},
	})
	if item["manifest_id"] != "object" || item["optional"] != nil {
		t.Fatalf("unexpected reference to missing output or null field: %v", item)
	}
}

func TestConnectServicesMissingAndTypedValues(t *testing.T) {
	item := map[string]interface{}{
		"nested": []interface{}{nil, map[string]interface{}{"ref": 42}},
		"absent": "",
		"odd":    "42",
	}
	parent := prepareNoAttrs("42", "parent")
	ConnectServices(map[string][]Resource{
		"children": {{Item: item}},
		"parents":  {{}, {InstanceState: parent.InstanceState}, parent},
		"invalid":  {parent},
	}, true, map[string]map[string][]string{
		"children": {"parents": {"nested.ref", "id", "absent", "missing"}, "invalid": {"odd", "id", "extra"}},
	})
	want := map[string]interface{}{
		"nested": []interface{}{nil, mapI("ref", "${data.terraform_remote_state.parents.outputs.parent_tfer--name-parent_id}")},
		"absent": "",
		"odd":    "42",
	}
	if !reflect.DeepEqual(item, want) {
		t.Fatalf("got %v, want %v", item, want)
	}
}

func BenchmarkConnectServices(b *testing.B) {
	for _, n := range []int{1, 100, 400} {
		for _, path := range []string{"parent", "blocks.refs"} {
			b.Run(fmt.Sprintf("%s/%dx%d", path, n, n), func(b *testing.B) {
				children, parents := make([]Resource, n), make([]Resource, n)
				refs := make([][]string, n)
				for i := range children {
					id := "id-" + strconv.Itoa(i)
					parents[i] = NewSimpleResource(id, id, "demo_child", "demo", nil)
					parents[i].InstanceState.Attributes["id"] = id
					children[i] = NewSimpleResource(id, id, "demo_child", "demo", nil)
					children[i].InstanceState.Attributes["id"] = id
					if path == "parent" {
						children[i].Item = mapI("parent", id)
					} else {
						refs[i] = []string{id, "unknown"}
						children[i].Item = mapI("blocks", []interface{}{mapI("refs", refs[i])})
					}
				}
				b.ReportAllocs()
				for b.Loop() {
					// Reset the source in the timed loop, as in the flat join baseline.
					for i := range children {
						child := &children[i]
						if path == "parent" {
							child.Item["parent"] = child.InstanceState.ID
						} else {
							refs[i][0] = child.InstanceState.ID
						}
					}
					ConnectServices(map[string][]Resource{"children": children, "parents": parents}, true,
						map[string]map[string][]string{"children": {"parents": {path, "id"}}})
				}
			})
		}
	}
}

func prepareNoAttrs(id, resourceType string) Resource {
	return prepare(id, resourceType, map[string]string{}, map[string]interface{}{})
}

func prepare(id, resourceType string, attributes map[string]string, attributesParsed map[string]interface{}) Resource {
	r := NewResource(id, "name-"+resourceType, resourceType, "provider", attributes, []string{}, map[string]interface{}{})
	r.InstanceState.Attributes["id"] = r.InstanceState.ID
	err := r.ParseTFstate(&MockedFlatmapParser{
		attributesParsed: attributesParsed,
	}, cty.NilType)
	if err != nil {
		log.Println(err)
	}
	return r
}

func mapI(key string, value interface{}) map[string]interface{} {
	return map[string]interface{}{key: value}
}

type MockedFlatmapParser struct {
	FlatmapParser
	attributesParsed map[string]interface{}
}

func TestOverrideDefinedStringMap(t *testing.T) {
	type identifier string
	values := map[string]identifier{"parent": "original"}
	WalkAndOverride("parent", "original", "linked", values)
	if values["parent"] != "linked" {
		t.Fatalf("parent = %q", values["parent"])
	}
}

func (p *MockedFlatmapParser) Parse(_ cty.Type) (map[string]interface{}, error) {
	return p.attributesParsed, nil
}
