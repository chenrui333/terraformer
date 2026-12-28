// SPDX-License-Identifier: Apache-2.0

package retired

import (
	"fmt"
	"strings"
)

// OctopusDeploy accepts service names and resource types.
func OctopusDeploy(name string) error {
	switch strings.TrimPrefix(name, "octopusdeploy_") {
	case "accounts", "certificates", "feeds", "account", "certificate", "feed":
		return fmt.Errorf("the Octopus Deploy provider no longer supports %q; regenerate the plan without it", name)
	}
	return nil
}
