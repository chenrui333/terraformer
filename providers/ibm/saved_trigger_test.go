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
	flat := map[string]string{"trigger_id": "one"}
	for _, tc := range []struct {
		name    string
		rows    []terraformutils.Resource
		refused bool
	}{
		{"with its trigger", []terraformutils.Resource{row(property, "", flat), row(trigger, "", flat)}, false},
		{"typed state", []terraformutils.Resource{row(property, `{"trigger_id":"one"}`, nil), row(trigger, `{"trigger_id":"one"}`, nil)}, false},
		{"without a trigger", []terraformutils.Resource{row(property, "", flat)}, true},
		{"other trigger", []terraformutils.Resource{row(property, `{"trigger_id":"one"}`, nil), row(trigger, `{"trigger_id":"two"}`, nil)}, true},
		{"incomplete row", []terraformutils.Resource{{InstanceInfo: row(property, "", nil).InstanceInfo}}, false},
	} {
		if err := (&IBMProvider{}).ValidateImportPlan(map[string][]terraformutils.Resource{"ibm_cd_toolchain": tc.rows}); (err != nil) != tc.refused {
			t.Errorf("%s: error = %v, want a refusal %t", tc.name, err, tc.refused)
		}
	}
}
