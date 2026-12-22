// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"crypto/sha256"
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"
)

// Joined parent and child names can be ambiguous: a_b/c and a/b_c. Add an
// identity digest to every resource sharing an address, so the result doesn't
// depend on discovery order. Call this after filtering: a resource whose
// address is unique in the output must keep it.
func resolveAWSAddressCollisions(resources []terraformutils.Resource) {
	owners := make(map[string]string, len(resources))
	shared := map[string]bool{}
	for _, r := range resources {
		address := r.InstanceInfo.Id
		if id, ok := owners[address]; !ok {
			owners[address] = r.InstanceState.ID
		} else if id != r.InstanceState.ID {
			shared[address] = true
		}
	}
	if len(shared) == 0 {
		return
	}
	for i := range resources {
		r := &resources[i]
		if shared[r.InstanceInfo.Id] {
			digest := sha256.Sum256([]byte(r.InstanceState.ID))
			r.ResourceName += fmt.Sprintf("-%x", digest[:8])
			r.InstanceInfo.Id = r.InstanceInfo.Type + "." + r.ResourceName
		}
	}
}
