// SPDX-License-Identifier: Apache-2.0

package retired

import "errors"

// Google rejects the old service and its full and short filter types.
func Google(name string) error {
	switch name {
	case "regionInstanceGroups", "google_compute_region_instance_group", "compute_region_instance_group":
		return errors.New("google: regionInstanceGroups is unsupported: google_compute_region_instance_group is a data source only; regenerate without it and use regionInstanceGroupManagers only for managed instance group managers (see docs/gcp.md)")
	}
	return nil
}
