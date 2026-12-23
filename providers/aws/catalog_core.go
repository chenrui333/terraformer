//go:build tfm_select && tfm_aws && tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"fmt"
	"sync"
)

const coreOnly = true

// Build the index from the actual registry. Never share mutable generators
// between scopes or retain them after validation.
var coreServices = sync.OnceValue(func() map[string]bool {
	catalog := new(AWSProvider).GetSupportedService()
	names := make(map[string]bool, len(catalog))
	for name := range catalog {
		names[name] = true
	}
	return names
})

// ValidateServiceSelection rejects ambiguous or unavailable names before
// wildcard expansion, exclusion, or multi-region routing can hide them.
func (*AWSProvider) ValidateServiceSelection(name string) error {
	if name == "*" {
		return fmt.Errorf("aws: wildcard discovery requires the complete AWS catalog; select explicit services or rebuild without -aws-core")
	}
	if !coreServices()[name] {
		return fmt.Errorf("aws: service %q is unavailable in this build; use import aws list or rebuild without -aws-core", name)
	}
	return nil
}
