// SPDX-License-Identifier: Apache-2.0

package gcp

// InitialCleanup keeps name-based discovery filters and addresses, but the
// import fallback receives only an ID, not the seeded project and region.
func (g *RegionInstanceGroupManagersGenerator) InitialCleanup() {
	g.GCPService.InitialCleanup()
	for _, r := range g.Resources {
		attrs := r.InstanceState.Attributes
		r.InstanceState.Meta = map[string]interface{}{
			"import_id": "projects/" + attrs["project"] + "/regions/" + attrs["region"] + "/instanceGroupManagers/" + attrs["name"],
		}
	}
}
