// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

// Saved plans do not run the hook that leaves such a property out.
func TestSavedTriggerPropertyNeedsItsTrigger(t *testing.T) {
	row := func(kind, attributes string, flat map[string]string) terraformutils.Resource {
		// The published ID, as in the state that the provider reads.
		id := "p/one"
		switch {
		case flat != nil:
			id = flat["pipeline_id"] + "/" + flat["trigger_id"]
		case strings.Contains(attributes, `"two"`):
			id = "p/two"
		}
		if strings.HasSuffix(kind, "_property") {
			id += "/env"
		}
		r := terraformutils.NewResource(id, kind, kind, "ibm", flat, nil, nil)
		if attributes != "" {
			if !strings.Contains(attributes, `"id"`) {
				attributes = `{"id":"` + id + `",` + attributes[1:]
			}
			r.InstanceState.TypedAttributes = json.RawMessage(attributes)
		}
		return r
	}
	const trigger, property = "ibm_cd_tekton_pipeline_trigger", "ibm_cd_tekton_pipeline_trigger_property"
	flat := func(pipeline, id string) map[string]string {
		return map[string]string{"pipeline_id": pipeline, "trigger_id": id}
	}
	withID := func(id string, r terraformutils.Resource) terraformutils.Resource {
		if typed := r.InstanceState.TypedAttributes; typed != nil {
			r.InstanceState.TypedAttributes = json.RawMessage(strings.Replace(string(typed), `"`+r.InstanceState.ID+`"`, `"`+id+`"`, 1))
		}
		r.InstanceState.ID = id
		return r
	}
	withoutID := func(typed string, r terraformutils.Resource) terraformutils.Resource {
		r.InstanceState.TypedAttributes = json.RawMessage(typed)
		return r
	}
	const one, two = `{"pipeline_id":"p","trigger_id":"one"}`, `{"pipeline_id":"p","trigger_id":"two"}`
	for _, tc := range []struct {
		name    string
		rows    []terraformutils.Resource
		refused bool
	}{
		{"with its trigger", []terraformutils.Resource{row(property, "", flat("p", "one")), row(trigger, "", flat("p", "one"))}, false},
		{"typed state", []terraformutils.Resource{row(property, one, nil), row(trigger, one, nil)}, false},
		{"both states", []terraformutils.Resource{row(property, one, flat("p", "one")), row(trigger, one, flat("p", "one"))}, false},
		{"without a trigger", []terraformutils.Resource{row(property, "", flat("p", "one"))}, true},
		{"other trigger", []terraformutils.Resource{row(property, one, nil), row(trigger, two, nil)}, true},
		{"trigger of another pipeline", []terraformutils.Resource{row(property, "", flat("q", "one")), row(trigger, "", flat("p", "one"))}, true},
		{"no pipeline", []terraformutils.Resource{row(property, "", flat("", "one")), row(trigger, "", flat("", "one"))}, true},
		{"states that differ", []terraformutils.Resource{row(property, two, flat("p", "one")), row(trigger, one, nil), row(trigger, two, nil)}, true},
		{"trigger with states that differ", []terraformutils.Resource{row(property, one, nil), row(trigger, one, flat("p", "two"))}, true},
		{"state that cannot be read", []terraformutils.Resource{row(property, `{"trigger_id":1}`, flat("p", "one")), row(trigger, one, nil)}, true},
		{"property with the ID of another trigger", []terraformutils.Resource{withID("q/two/env", row(property, one, flat("p", "one"))), row(trigger, one, nil)}, true},
		{"property without a name in the ID", []terraformutils.Resource{withID("p/one", row(property, one, nil)), row(trigger, one, nil)}, true},
		{"trigger with the ID of another one", []terraformutils.Resource{row(property, one, nil), withID("p/two", row(trigger, one, flat("p", "one")))}, true},
		{"typed state with another ID", []terraformutils.Resource{row(property, `{"id":"q/two/env","pipeline_id":"p","trigger_id":"one"}`, nil), row(trigger, one, nil)}, true},
		// The typed state is published as it is. A flat one gets a missing ID.
		{"typed state without an ID", []terraformutils.Resource{withoutID(one, row(property, one, nil)), row(trigger, one, nil)}, true},
		{"typed state with an empty ID", []terraformutils.Resource{row(property, `{"id":null,"pipeline_id":"p","trigger_id":"one"}`, nil), row(trigger, one, nil)}, true},
		{"typed trigger without an ID", []terraformutils.Resource{row(property, one, nil), withoutID(one, row(trigger, one, nil))}, true},
		{"flat state with an empty ID", []terraformutils.Resource{row(property, "", map[string]string{"id": "", "pipeline_id": "p", "trigger_id": "one"}), row(trigger, one, nil)}, true},
		{"flat state with its ID", []terraformutils.Resource{row(property, "", map[string]string{"id": "p/one/env", "pipeline_id": "p", "trigger_id": "one"}), row(trigger, one, nil)}, false},
		{"flat state with another ID", []terraformutils.Resource{row(property, "", map[string]string{"id": "q/two/env", "pipeline_id": "p", "trigger_id": "one"}), row(trigger, one, nil)}, true},
		{"incomplete row", []terraformutils.Resource{{InstanceInfo: row(property, "", nil).InstanceInfo}}, false},
	} {
		if err := (&IBMProvider{}).ValidateImportPlan(map[string][]terraformutils.Resource{"ibm_cd_toolchain": tc.rows}); (err != nil) != tc.refused {
			t.Errorf("%s: error = %v, want a refusal %t", tc.name, err, tc.refused)
		}
	}
}
