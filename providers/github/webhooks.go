// SPDX-License-Identifier: Apache-2.0

package github

import (
	"log"

	"github.com/chenrui333/terraformer/internal/credentials"
	githubAPI "github.com/google/go-github/v93/github"
)

// webhookOmission explains why a webhook cannot be published, or returns "".
//
// GitHub masks a configured secret as "********". Provider 6.13.0 stores that
// mask on the first read. Dropping it gives a clean plan, but every later
// update then sends an empty secret, and GitHub stops signing deliveries.
func webhookOmission(deliveryURL, secret string) string {
	switch {
	case secret != "":
		return "GitHub does not return its secret, and an update without it would remove the secret"
	case deliveryURL == "":
		return "it has no delivery URL"
	case credentials.URL(deliveryURL):
		return "its delivery URL may contain a credential"
	}
	return ""
}

func importableWebhook(kind string, hook *githubAPI.Hook) bool {
	reason := webhookOmission(hook.GetConfig().GetURL(), hook.GetConfig().GetSecret())
	if reason != "" {
		log.Printf("[WARN] github: skipping %s webhook %d: %s", kind, hook.GetID(), reason)
	}
	return reason == ""
}
