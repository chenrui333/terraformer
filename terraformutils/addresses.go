// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"crypto/sha256"
	"fmt"
	"strings"
)

// SeparateAddresses adds a digest of the import ID to the names of different
// objects that share an address, which would stop the import. An address that
// another resource refers to stays, because the reference could mean either.
func SeparateAddresses(resources []Resource) {
	owners := make(map[string]resourceIdentity, len(resources))
	shared := make(map[string]bool)
	for i := range resources {
		id, ok := identityOf(&resources[i])
		if !ok {
			continue
		}
		address := resources[i].InstanceInfo.Id
		if owner, exists := owners[address]; !exists {
			owners[address] = id
		} else if owner != id {
			shared[address] = true
		}
	}
	if len(shared) == 0 {
		return
	}
	for i := range resources {
		rewriteStrings(resources[i].AdditionalFields, func(text string) (string, bool) {
			for address := range shared {
				if strings.Contains(text, "${"+address+".") {
					delete(shared, address)
				}
			}
			return "", false
		})
	}
	for i := range resources {
		r := &resources[i]
		if id, ok := identityOf(r); ok && shared[r.InstanceInfo.Id] {
			r.ResourceName += fmt.Sprintf("-%x", sha256.Sum256([]byte(id.id)))[:17]
			r.InstanceInfo.Id = r.InstanceInfo.Type + "." + r.ResourceName
		}
	}
}
