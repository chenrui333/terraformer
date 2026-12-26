// SPDX-License-Identifier: Apache-2.0

package aws

import (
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
