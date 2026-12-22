// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"errors"
	"log"
	"strings"
)

// cloudflareFeatureUnavailable reports that the plan lacks a feature or the
// account never enabled it. Cloudflare returns these with several statuses,
// including 403. A token without permission gets a different message, such as
// "Authentication error" or "Unauthorized to access requested resource", and
// must stop the import instead.
func cloudflareFeatureUnavailable(err error) bool {
	var apiErr interface {
		error
		ErrorMessages() []string
	}
	if !errors.As(err, &apiErr) {
		return false
	}
	for _, message := range append(apiErr.ErrorMessages(), apiErr.Error()) {
		message = strings.ToLower(message)
		for _, marker := range []string{
			"feature is not available",
			"not configured",
			"not enabled",
			"not entitled",
			"only available on",
			"please enable r2",
			"requires a paid plan",
			"upgrade your plan",
		} {
			if strings.Contains(message, marker) {
				return true
			}
		}
	}
	return false
}

func logCloudflareFeatureUnavailable(name, scope string) {
	log.Printf("Skipping Cloudflare %s for %s: not enabled or not included in the plan", name, scope)
}
