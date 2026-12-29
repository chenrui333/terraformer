// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"encoding/json"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

// Saved plans do not run the hook that leaves such a property out.
func TestSavedTriggerPropertyNeedsItsTrigger(t *testing.T) {
	row := func(kind, attributes string, flat map[string]string) terraformutils.Resource {
		r := terraformutils.NewResource(kind, kind, kind, "ibm", flat, nil, nil)
		if attributes != "" {
			r.InstanceState.TypedAttributes = json.RawMessage(attributes)
		}
		return r
	}
	const trigger, property = "ibm_cd_tekton_pipeline_trigger", "ibm_cd_tekton_pipeline_trigger_property"
	flat := func(pipeline, id string) map[string]string {
		return map[string]string{"pipeline_id": pipeline, "trigger_id": id}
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
		{"incomplete row", []terraformutils.Resource{{InstanceInfo: row(property, "", nil).InstanceInfo}}, false},
	} {
		if err := (&IBMProvider{}).ValidateImportPlan(map[string][]terraformutils.Resource{"ibm_cd_toolchain": tc.rows}); (err != nil) != tc.refused {
			t.Errorf("%s: error = %v, want a refusal %t", tc.name, err, tc.refused)
		}
	}
}
