// SPDX-License-Identifier: Apache-2.0

package gcp

// InitialCleanup separates managers that have one name in several zones. The
// generator leaves the zone out of their ID because Google provider 1.x used
// the ID as the manager's name. Since 2.0 it reads the name and zone.
func (g *InstanceGroupManagersGenerator) InitialCleanup() {
	g.separateScopes("compute_instance_group_manager", "zone", "instanceGroupManagers")
	g.GCPService.InitialCleanup()
}
