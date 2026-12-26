// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"slices"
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
	// A toolchain's authorization policy is also listed by account-wide
	// IAM. Only the toolchain representation knows the source dependency.
	if iam, selected := services["ibm_iam"]; selected && len(services["ibm_cd_toolchain"]) != 0 {
		owned := make(map[string]bool)
		for _, r := range services["ibm_cd_toolchain"] {
			if r.InstanceInfo.Type == "ibm_iam_authorization_policy" {
				owned[r.InstanceState.ID] = true
			}
		}
		services["ibm_iam"] = slices.DeleteFunc(iam, func(r terraformutils.Resource) bool {
			return r.InstanceInfo.Type == "ibm_iam_authorization_policy" && owned[r.InstanceState.ID]
		})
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
		// Only an instance retained in this selector can be its child's
		// parent. A typed filter may remove the parent but keep the child.
		instances := make(map[string]string)
		for i := range rows {
			r := &rows[i]
			addr := r.InstanceInfo.Id
			if owner, exists := owners[addr]; exists && owner == "" {
				// Normalized IBM display names cannot contain a double hyphen.
				r.ResourceName += "--" + service
				r.InstanceInfo.Id = r.InstanceInfo.Type + "." + r.ResourceName
			}
			if r.InstanceInfo.Type == "ibm_resource_instance" {
				instances[addr] = r.InstanceInfo.Id
			}
		}
		// These are the only IBM fields that reference an instance label.
		// Do not substitute arbitrary strings in user-supplied configuration.
		for i := range rows {
			for _, fields := range []map[string]interface{}{rows[i].Item, rows[i].AdditionalFields} {
				if deps, ok := fields["depends_on"].([]string); ok {
					resolveInstanceDependencies(fields, deps, instances)
				}
				for _, key := range []string{"resource_instance_id", "instance_id"} {
					value, ok := fields[key].(string)
					if !ok || !strings.HasPrefix(value, "${") {
						continue
					}
					if dot := strings.LastIndexByte(value, '.'); dot > 2 {
						if addr, ok := instances[value[2:dot]]; ok && addr != value[2:dot] {
							fields[key] = "${" + addr + value[dot:]
						}
					}
				}
			}
		}
	}
	return services
}

func resolveInstanceDependencies(fields map[string]interface{}, deps []string, instances map[string]string) {
	var resolved []string
	for i, dep := range deps {
		if strings.HasPrefix(dep, "ibm_resource_instance.") {
			addr := instances[dep]
			if addr != dep && resolved == nil {
				// Item, AdditionalFields and sibling resources may share deps.
				resolved = make([]string, i, len(deps))
				copy(resolved, deps[:i])
			}
			if addr == "" {
				continue
			}
			dep = addr
		}
		if resolved != nil {
			resolved = append(resolved, dep)
		}
	}
	if resolved != nil {
		if len(resolved) == 0 {
			delete(fields, "depends_on")
		} else {
			fields["depends_on"] = resolved
		}
	}
}
