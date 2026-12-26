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

// COS, Key Protect and other selectors all emit ibm_resource_instance. Only
// the provider sees names from different selectors together. Qualify collisions
// before plan validation, leaving unrelated names and import IDs untouched.
func (p *IBMProvider) PostProcessImportResources(services map[string][]terraformutils.Resource) map[string][]terraformutils.Resource {
	if len(services) < 2 {
		return services
	}
	owners := make(map[string]string)
	for _, rows := range services {
		for i := range rows {
			r := &rows[i]
			if r.InstanceInfo.Type != "ibm_resource_instance" && r.InstanceInfo.Type != "ibm_iam_authorization_policy" {
				continue
			}
			addr := r.InstanceInfo.Id
			if id, exists := owners[addr]; !exists {
				owners[addr] = r.InstanceState.ID
			} else if id != r.InstanceState.ID {
				owners[addr] = ""
			}
		}
	}
	for service, rows := range services {
		renamed := make(map[string]string)
		for i := range rows {
			r := &rows[i]
			addr := r.InstanceInfo.Id
			if owner, exists := owners[addr]; !exists || owner != "" {
				continue
			}
			// Normalized IBM display names cannot contain a double hyphen.
			r.ResourceName += "--" + service
			r.InstanceInfo.Id = r.InstanceInfo.Type + "." + r.ResourceName
			renamed[addr] = r.InstanceInfo.Id
		}
		if len(renamed) == 0 {
			continue
		}
		// These are the only IBM fields that reference an instance label.
		// Do not substitute arbitrary strings in user-supplied configuration.
		for i := range rows {
			for _, fields := range []map[string]interface{}{rows[i].Item, rows[i].AdditionalFields} {
				if deps, ok := fields["depends_on"].([]string); ok {
					for j, dep := range deps {
						if addr, ok := renamed[dep]; ok {
							deps[j] = addr
						}
					}
				}
				for _, key := range []string{"resource_instance_id", "instance_id"} {
					value, ok := fields[key].(string)
					if !ok || !strings.HasPrefix(value, "${") {
						continue
					}
					if dot := strings.LastIndexByte(value, '.'); dot > 2 {
						if addr, ok := renamed[value[2:dot]]; ok {
							fields[key] = "${" + addr + value[dot:]
						}
					}
				}
			}
		}
	}
	return services
}
