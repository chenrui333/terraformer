// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// SkipResource reports an object that discovery must not import. An ID filter
// that names it is a request for this object, so the import fails instead.
// The reason must contain neither credentials nor text from a response.
func (s *Service) SkipResource(resourceType, id, reason string) error {
	kind := strings.TrimPrefix(resourceType, s.ProviderName+"_")
	exact := false
	for _, filter := range s.Filter {
		if filter.FieldPath != "id" || filter.AcceptableValues == nil || !filter.IsApplicable(kind) {
			continue
		}
		if !slices.Contains(filter.AcceptableValues, id) {
			return nil
		}
		exact = true
	}
	if exact {
		return importreport.Guidance(fmt.Sprintf("cannot import %s %q: %s", resourceType, id, reason))
	}
	log.Printf("Skipping %s %q: %s", resourceType, id, reason)
	return nil
}
