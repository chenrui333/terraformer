// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"crypto/sha256"
	"fmt"
	"log"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
)

var referencedAddress = lazyregexp.New(`\$\{([a-z][a-z0-9_]*\.[0-9A-Za-z_-]+)[.\[]`)

// SeparateAddresses adds a digest of the import ID to the names of different
// objects that share an address, which would stop the import. An address that
// another resource refers to stays, because the reference could mean either.
// Call it after all filters and the names of the provider: an address that is
// unique in the output must stay as it is.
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
		eachString(resources[i].AdditionalFields, func(text string) {
			delete(shared, text) // An entry of depends_on.
			for _, match := range referencedAddress.FindAllStringSubmatch(text, -1) {
				delete(shared, match[1])
			}
		})
	}
	for i := range resources {
		r := &resources[i]
		if id, ok := identityOf(r); ok && shared[r.InstanceInfo.Id] {
			r.Separate(r.ResourceName + fmt.Sprintf("-%x", sha256.Sum256([]byte(id.id)))[:17])
		}
	}
}

// Separate renames a resource whose name several objects share. Output keeps the
// shared name, to recognize an address that changes only because another object
// got or lost the same name.
func (r *Resource) Separate(name string) {
	if r.SharedName == "" {
		r.SharedName = r.ResourceName
	}
	old := r.InstanceInfo.Id
	r.ResourceName = name
	r.InstanceInfo.Id = r.InstanceInfo.Type + "." + name
	log.Printf("%s is now %s, because several objects have this name", old, r.InstanceInfo.Id)
}

func eachString(value any, visit func(string)) {
	switch value := value.(type) {
	case map[string]any:
		for _, field := range value {
			eachString(field, visit)
		}
	case []any:
		for _, item := range value {
			eachString(item, visit)
		}
	case []string:
		for _, text := range value {
			visit(text)
		}
	case string:
		visit(value)
	}
}
