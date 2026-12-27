// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// errCloudflareIncomplete marks a list that failed after its first page. The
// feature is evidently available, so no answer can justify a skip.
var errCloudflareIncomplete = errors.New("incomplete list")

// cloudflareLaterPage keeps a failure after the first page from looking like a
// missing or disabled feature: the first page has already answered.
func cloudflareLaterPage(page int, cursor string, err error) error {
	if page == 1 && cursor == "" {
		return err
	}
	return fmt.Errorf("%w: %w", errCloudflareIncomplete, err)
}

// cloudflareFeatureUnavailable reports that the plan lacks a feature or the
// account never enabled it. Cloudflare returns these with several statuses,
// including 403. A token without permission gets a different message, such as
// "Authentication error" or "Unauthorized to access requested resource", and
// must stop the import instead. Prefer a documented code over more wording.
func cloudflareFeatureUnavailable(err error) bool {
	if errors.Is(err, errCloudflareIncomplete) {
		return false
	}
	var apiErr interface {
		error
		ErrorMessages() []string
		ErrorCodes() []int
	}
	if !errors.As(err, &apiErr) {
		return false
	}
	for _, code := range apiErr.ErrorCodes() {
		switch code {
		case 10042, // NotEntitled: https://developers.cloudflare.com/r2/api/error-codes/
			100129: // Queues on a free plan: https://github.com/cloudflare/workers-sdk/issues/11210
			return true
		}
	}
	for _, message := range append(apiErr.ErrorMessages(), apiErr.Error()) {
		message = strings.ToLower(message)
		for _, marker := range []string{
			"feature is not available",
			"not configured",
			"not enabled",
			"not entitled",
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

// skipFeature reports a list that the plan or the account does not offer.
func (s *CloudflareService) skipFeature(name, scope string) {
	log.Printf("Skipping Cloudflare %s for %s: not enabled or not included in the plan", name, scope)
	s.CountUnread(importreport.ReasonUnavailable, "")
}
