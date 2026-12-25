// SPDX-License-Identifier: Apache-2.0

package adoption

import "github.com/chenrui333/terraformer/internal/inventory"

// ProposalEligibility reports type-level support, not object ownership or
// destination safety. A catalog import ID alone cannot authorize proposals.
func ProposalEligibility(typ string) (canImport, canMove bool) {
	spec, ok := inventory.Lookup(typ)
	if !ok || spec.StateID == nil || !originalType(typ) {
		return false, false
	}
	return spec.ImportByID, true
}
