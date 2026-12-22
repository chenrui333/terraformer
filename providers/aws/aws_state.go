// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"encoding/json"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

// Let the provider build the prior state from its own import ID. The selector
// in ID can differ, and the provider assigns its native ID on import.
func awsImportFirst(r terraformutils.Resource, importID string) terraformutils.Resource {
	r.InstanceState.Meta = map[string]any{tfcompat.MetaKeyImportBeforeRead: true, "import_id": importID}
	return r
}

// The provider derives tags_all from tags and its default tags. It still
// accepts a configured value, but warns that a later version will not.
func removeComputedTags(resources []terraformutils.Resource) {
	for i := range resources {
		delete(resources[i].Item, "tags_all")
	}
}

// removeStateAttribute clears a top-level attribute in every representation
// of the resource, for values which must not reach configuration or state.
func removeStateAttribute(r *terraformutils.Resource, key string) error {
	delete(r.Item, key)
	state := r.InstanceState
	for path := range state.Attributes {
		if path == key || strings.HasPrefix(path, key+".") {
			delete(state.Attributes, path)
		}
	}
	if len(state.TypedAttributes) == 0 {
		return nil
	}
	var attrs map[string]json.RawMessage
	if err := json.Unmarshal(state.TypedAttributes, &attrs); err != nil {
		return err
	}
	if _, ok := attrs[key]; !ok {
		return nil
	}
	attrs[key] = json.RawMessage("null")
	raw, err := json.Marshal(attrs)
	if err != nil {
		return err
	}
	state.SetTypedAttributes(raw)
	return nil
}
