// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
)

// During discovery store parent identities, not labels: a later page or
// another parent may introduce a collision. Resolve them once names are final.
func parentID(kind, id string) string {
	return kind + ":" + id
}

func (g *IBMService) finishInventory() error {
	addresses := make(map[string]int, len(g.Resources))
	byID := make(map[string]string, len(g.Resources))
	for i := range g.Resources {
		addresses[g.Resources[i].InstanceInfo.Id]++
	}
	for i := range g.Resources {
		r := &g.Resources[i]
		info := r.InstanceInfo
		id := r.InstanceState.ID
		key := parentID(info.Type, id)
		if _, ok := byID[key]; ok {
			return fmt.Errorf("repeated %s identity %s", info.Type, id)
		}
		if addresses[info.Id] > 1 {
			// Reserve even the unique, unqualified names. The full ID
			// distinguishes parent-scoped children with the same local ID.
			suffix := id[strings.LastIndexByte(id, '/')+1:]
			for {
				label := r.ResourceName + "_" + strings.TrimPrefix(terraformutils.TfSanitize(suffix), "tfer--")
				address := info.Type + "." + label
				if addresses[address] == 0 {
					addresses[address] = 1
					r.ResourceName = label
					info.Id = address
					break
				}
				suffix += "_" + id
			}
		}
		byID[key] = info.Id
	}
	for i := range g.Resources {
		deps, _ := g.Resources[i].AdditionalFields["depends_on"].([]string)
		for j, dep := range deps {
			if address, ok := byID[dep]; ok {
				deps[j] = address
			}
		}
	}
	return nil
}
