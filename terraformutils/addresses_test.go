// SPDX-License-Identifier: Apache-2.0

package terraformutils

import "testing"

func TestSeparateAddresses(t *testing.T) {
	names := func(resources ...Resource) map[string]string {
		SeparateAddresses(resources)
		got := map[string]string{}
		for _, r := range resources {
			if r.InstanceInfo.Id != r.InstanceInfo.Type+"."+r.ResourceName {
				t.Errorf("address %q does not match the name %q", r.InstanceInfo.Id, r.ResourceName)
			}
			got[r.InstanceState.ID] = r.ResourceName
		}
		return got
	}
	row := func(id, name string) Resource { return NewSimpleResource(id, name, "test_thing", "test", nil) }
	got := names(row("a/www", "www"), row("b/www", "www"), row("c/api", "api"), row("d/dup", "dup"), row("d/dup", "dup"))
	if got["a/www"] == got["b/www"] || got["c/api"] != "tfer--api" || got["d/dup"] != "tfer--dup" {
		t.Errorf("names = %v", got)
	}
	if again := names(row("b/www", "www"), row("a/www", "www")); again["a/www"] != got["a/www"] || again["b/www"] != got["b/www"] {
		t.Errorf("names depend on the order: %v and %v", got, again)
	}
	for _, fields := range []map[string]any{
		{"parent": "${test_thing.tfer--www.id}"},
		{"rule": []any{map[string]any{"parent": "x-${test_thing.tfer--www[0].id}"}}},
		{"depends_on": []string{"test_thing.tfer--www"}},
	} {
		child := NewResource("child", "child", "test_child", "test", nil, nil, fields)
		if kept := names(row("a/www", "www"), row("b/www", "www"), child); kept["a/www"] != "tfer--www" || kept["b/www"] != "tfer--www" {
			t.Errorf("renamed the target of %v: %v", fields, kept)
		}
	}
}
