// SPDX-License-Identifier: Apache-2.0

package github

import (
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	githubAPI "github.com/google/go-github/v93/github"
)

// These services authorize callers by the URL path alone.
var capabilityHosts = []string{"discord.com", "discordapp.com", "hooks.slack.com", "hooks.zapier.com", "maker.ifttt.com"}

// A long run of letters and digits, or a UUID, in a path is usually a token.
var pathToken = regexp.MustCompile(`[[:alnum:]]{16,}|[[:xdigit:]]{8}(?:-[[:xdigit:]]{4}){3}-[[:xdigit:]]{12}`)

func credentialURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return true
	}
	host := strings.ToLower(u.Hostname())
	if slices.Contains(capabilityHosts, host) || strings.HasSuffix(host, ".webhook.office.com") {
		return true
	}
	return slices.ContainsFunc(pathToken.FindAllString(u.Path, -1), func(s string) bool {
		return strings.ContainsAny(s, "0123456789") && strings.ContainsFunc(s, func(r rune) bool { return r > '9' })
	})
}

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
	case credentialURL(deliveryURL):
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

// checkWebhook repeats the discovery check on refreshed and saved resources: a
// secret can be added before refresh, and older plans contain the masked value.
func checkWebhook(r *terraformutils.Resource) error {
	if r.InstanceState == nil {
		return nil // The common inventory validator reports missing state.
	}
	type configuration struct{ URL, Secret string }
	attrs := r.InstanceState.Attributes
	configs := []configuration{{attrs["configuration.0.url"], attrs["configuration.0.secret"]}}
	documents := []any{r.Item}
	if raw := r.InstanceState.TypedAttributes; len(raw) != 0 {
		documents = append(documents, json.RawMessage(raw))
	}
	for _, document := range documents {
		var decoded struct{ Configuration []configuration }
		data, err := json.Marshal(document)
		if err == nil {
			err = json.Unmarshal(data, &decoded)
		}
		if err != nil {
			return fmt.Errorf("github: invalid %s configuration; regenerate the plan", r.InstanceInfo.Type)
		}
		configs = append(configs, decoded.Configuration...)
	}
	for _, config := range configs {
		if reason := webhookOmission(config.URL, config.Secret); reason != "" {
			return fmt.Errorf("github: cannot publish %s %s: %s; regenerate the plan", r.InstanceInfo.Type, r.InstanceState.ID, reason)
		}
	}
	return nil
}
