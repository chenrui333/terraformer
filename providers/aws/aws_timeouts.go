// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"encoding/json"

	"github.com/chenrui333/terraformer/terraformutils"
)

// Flatmap can seed timeouts as an object with all null children. The AWS
// provider preserves that synthetic object on read, but the CLIs plan its
// removal. Preserve real timeouts and the rest of the typed snapshot.
func normalizeAWSResourceTimeouts(r *terraformutils.Resource) error {
	state := r.InstanceState
	if len(state.TypedAttributes) == 0 {
		return nil
	}
	var attrs map[string]json.RawMessage
	if err := json.Unmarshal(state.TypedAttributes, &attrs); err != nil {
		return err
	}
	var timeouts map[string]json.RawMessage
	if raw := attrs["timeouts"]; len(raw) == 0 || raw[0] != '{' {
		return nil
	} else if err := json.Unmarshal(raw, &timeouts); err != nil {
		return err
	}
	for _, value := range timeouts {
		if string(value) != "null" {
			return nil
		}
	}
	attrs["timeouts"] = json.RawMessage("null")
	raw, err := json.Marshal(attrs)
	if err != nil {
		return err
	}
	state.SetTypedAttributes(raw)
	delete(r.Item, "timeouts")
	return nil
}
