// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

const ruleService = "security_policy_rules"
const ruleLocation = `{"vsys":{"name":"vsys2","ngfw_device":"localhost.localdomain"}}`
const ruleAnchor = `{"where":"before","pivot":"end","directly":true}`

func ruleFilter(names, position string) string {
	return "panos_security_policy_rules=" + base64.StdEncoding.EncodeToString([]byte(`{"location":`+ruleLocation+`,"names":`+names+`,"position":`+position+`}`))
}

func TestSecurityRuleExplicitSelection(t *testing.T) {
	p := PanosProvider{V2: true, location: objectLocation{kind: "vsys", name: "vsys2"}}
	if _, ok := p.GetSupportedService()[ruleService]; ok {
		t.Fatal("wildcard included security rules")
	}
	valid := ruleFilter(`["Z","A"]`, ruleAnchor)
	if err := p.InitService("addresses", false); err != nil {
		t.Fatal(err)
	}
	if err := p.GetService().ParseFilters([]string{valid}); err == nil {
		t.Fatal("rule selection silently ignored by object wildcard")
	}
	p.RuleGroups = []string{ruleService}
	if err := p.InitService(ruleService, false); err != nil {
		t.Fatal(err)
	}
	for _, filters := range [][]string{
		nil, {"security_policy_rules=vsys2:Z"}, {"Type=security_policy_rules;Name=name;Value=Z"},
		{valid, valid}, {valid, "Name=action;Value=allow"}, {ruleFilter(`[]`, ruleAnchor)},
		{ruleFilter(`["Z","Z"]`, ruleAnchor)}, {ruleFilter(`["end"]`, ruleAnchor)},
		{ruleFilter(`["*"]`, ruleAnchor)}, {ruleFilter(`["rule1"]`, ruleAnchor)},
		{ruleFilter(`["Z"]`, `null`)}, {ruleFilter(`["Z"]`, `{"where":"first"}`)},
		{ruleFilter(`["Z"]`, `{"where":"before","pivot":"end","directly":false}`)},
	} {
		if err := p.GetService().ParseFilters(filters); err == nil {
			t.Errorf("accepted ambiguous ownership: %v", filters)
		}
	}
	p.location.name = "other"
	if err := p.InitService(ruleService, false); err != nil {
		t.Fatal(err)
	}
	if err := p.GetService().ParseFilters([]string{valid}); err == nil {
		t.Fatal("accepted a cross-vsys rule selection")
	}
}

func TestSecurityRuleReadBoundaries(t *testing.T) {
	const path = "/config/devices/entry[@name='localhost.localdomain']/vsys/entry[@name='vsys2']/rulebase/security/rules/entry"
	const order = "start Z A end"
	const fields = `<rule-type>universal</rule-type><action>deny</action><from><member>any</member></from><to><member>dmz</member></to><source><member>any</member></source><destination><member>any</member></destination><service><member>any</member></service><application><member>any</member></application>`
	const attributes = `"rule_type":"universal","action":"deny","source_zones":["any"],"destination_zones":["dmz"],"source_addresses":["any"],"destination_addresses":["any"],"services":["any"],"applications":["any"],"audit_comment_wo":null`
	const first = `{"name":"Z",` + attributes + `}`
	const last = `{"name":"A",` + attributes + `}`
	const both = first + "," + last
	for _, tc := range []struct {
		name, initial, xml, rules, position, final string
		wantDiscoveryError, wantRefreshError       bool
	}{
		{"valid", order, fields, both, ruleAnchor, order, false, false},
		{"incomplete list", order, fields, both, ruleAnchor, order, true, false},
		{"missing prefix", "Z A end", fields, both, ruleAnchor, order, true, false},
		{"missing suffix", "start Z A", fields, both, ruleAnchor, order, true, false},
		{"noncontiguous", "start Z extra A end", fields, both, ruleAnchor, order, true, false},
		{"requires move", "start Z A gap end", fields, both, ruleAnchor, order, true, false},
		{"duplicate", "start Z A end Z", fields, both, ruleAnchor, order, true, false},
		{"missing action", order, strings.ReplaceAll(fields, "<action>deny</action>", ""), both, ruleAnchor, order, true, false},
		{"unsupported field", order, fields + "<target/>", both, ruleAnchor, order, true, false},
		{"partial read", order, fields, first, ruleAnchor, order, false, true},
		{"reordered read", order, fields, last + "," + first, ruleAnchor, order, false, true},
		{"extra read", order, fields, both + `,{"name":"end"}`, ruleAnchor, order, false, true},
		{"position cleared", order, fields, both, "null", order, false, true},
		{"action changed", order, fields, strings.ReplaceAll(both, "deny", "allow"), ruleAnchor, order, false, true},
		{"write only", order, fields, strings.ReplaceAll(both, "null", `"must-not-appear"`), ruleAnchor, order, false, true},
		{"prefix changed", order, fields, both, ruleAnchor, "other Z A end", false, true},
		{"suffix changed", order, fields, both, ruleAnchor, "start Z A extra end", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var refreshed atomic.Bool
			usePanosAPIServer(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.FormValue("type") == "op" {
					fmt.Fprint(w, `<response status="success"><result><system><model>PA-VM</model><sw-version>11.1.0</sw-version></system></result></response>`)
					return
				}
				if r.FormValue("type") != "config" || r.FormValue("action") != "get" {
					t.Error("unexpected PAN-OS operation")
				}
				if tc.name == "incomplete list" {
					fmt.Fprint(w, `<response status="success"><result total-count="9" count="4">`)
				} else {
					fmt.Fprint(w, `<response status="success"><result>`)
				}
				switch r.FormValue("xpath") {
				case path + "/@name":
					seq := tc.initial
					if refreshed.Load() {
						seq = tc.final
					}
					for _, name := range strings.Fields(seq) {
						fmt.Fprintf(w, `<entry name="%s"/>`, name)
					}
				case path + "[@name='Z']":
					fmt.Fprintf(w, `<entry name="Z" uuid="one">%s</entry>`, tc.xml)
				case path + "[@name='A']":
					fmt.Fprintf(w, `<entry name="A" uuid="two">%s</entry>`, tc.xml)
				default:
					t.Error("discovery read unselected rule content")
				}
				fmt.Fprint(w, `</result></response>`)
			})))
			p := PanosProvider{V2: true, RuleGroups: []string{ruleService}, location: objectLocation{kind: "vsys", name: "vsys2"}}
			if err := p.InitService(ruleService, false); err != nil {
				t.Fatal(err)
			}
			g := p.GetService()
			filter := ruleFilter(`["Z","A"]`, ruleAnchor)
			if err := g.ParseFilters([]string{filter}); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); (err != nil) != tc.wantDiscoveryError {
				t.Fatalf("unexpected discovery result: %v", err)
			}
			if tc.wantDiscoveryError {
				if len(g.GetResources()) != 0 {
					t.Fatal("partial discovery retained")
				}
				return
			}
			g.InitialCleanup()
			rows := g.GetResources()
			if len(rows) != 1 || rows[0].InstanceState.ID != strings.TrimPrefix(filter, "panos_security_policy_rules=") {
				t.Fatalf("lost selected import identity: %v", rows)
			}
			if err := p.ValidateImportPlan(map[string][]terraformutils.Resource{ruleService: rows}); err != nil {
				t.Fatal(err)
			}
			refreshed.Store(true)
			rows[0].InstanceState.TypedAttributes = json.RawMessage(`{"location":` + ruleLocation + `,"position":` + tc.position + `,"rules":[` + tc.rules + `]}`)
			if err := g.PostConvertHook(); (err != nil) != tc.wantRefreshError {
				t.Fatalf("unexpected refresh result: %v", err)
			}
			if !tc.wantRefreshError {
				encoded, err := json.Marshal(rows[0].Item)
				if err != nil || strings.Contains(string(encoded), "audit_comment") || strings.Contains(string(encoded), "start") || !strings.Contains(string(encoded), `"directly":true`) {
					t.Fatalf("unexpected rule group: %s (%v)", encoded, err)
				}
			}
		})
	}
}
