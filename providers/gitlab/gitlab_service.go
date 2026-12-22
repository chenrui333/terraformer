// SPDX-License-Identifier: Apache-2.0

package gitlab

import (
	"encoding/json"
	"regexp"

	"github.com/chenrui333/terraformer/terraformutils"
	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

const gitLabDefaultURL = "https://gitlab.com/api/v4/"

type GitLabService struct { //nolint
	terraformutils.Service
}

// TfSanitize encodes punctuation as -HEX-. Escape a literal introduction
// first so e.g. release/next and release-002F-next get different addresses.
var escapePrefix = regexp.MustCompile(`-([0-9A-F]{4})`)

func childResourceName(parent, name string) string {
	return parent + "___" + escapePrefix.ReplaceAllString(name, "-002D-$1")
}

// PostConvertHook removes runner registration tokens returned by both parent
// reads. Computed fields are excluded from HCL, but still reach saved state.
func (g *GitLabService) PostConvertHook() error {
	for i := range g.Resources {
		r := &g.Resources[i]
		if r.InstanceInfo.Type == "gitlab_tag_protection" {
			keepOneTagGrantee(r.Item)
			continue
		}
		if r.InstanceInfo.Type != "gitlab_group" && r.InstanceInfo.Type != "gitlab_project" {
			continue
		}
		delete(r.Item, "runners_token")
		state := r.InstanceState
		delete(state.Attributes, "runners_token")
		if len(state.TypedAttributes) == 0 {
			continue
		}
		var attrs map[string]json.RawMessage
		if err := json.Unmarshal(state.TypedAttributes, &attrs); err != nil {
			// Rebuild from the sanitized flatmap in ConvertTypedStates.
			state.TypedAttributes = nil
			continue
		}
		if _, ok := attrs["runners_token"]; ok {
			attrs["runners_token"] = json.RawMessage("null")
			raw, err := json.Marshal(attrs)
			if err != nil {
				state.TypedAttributes = nil
				continue
			}
			state.SetTypedAttributes(raw)
		}
	}
	return nil
}

// The API reports a role beside the user, group or deploy key of every entry,
// but the provider accepts exactly one of them in configuration.
func keepOneTagGrantee(item map[string]any) {
	entries, _ := item["allowed_to_create"].([]any)
	for _, entry := range entries {
		grantee, _ := entry.(map[string]any)
		if grantee["user_id"] != nil || grantee["group_id"] != nil || grantee["deploy_key_id"] != nil {
			delete(grantee, "access_level")
		}
	}
}

func (g *GitLabService) createClient() (*gitlab.Client, error) {
	if g.GetArgs()["base_url"].(string) == gitLabDefaultURL {
		return g.createRegularClient()
	}
	return g.createEnterpriseClient()
}

func (g *GitLabService) createRegularClient() (*gitlab.Client, error) {
	return gitlab.NewClient(g.Args["token"].(string))
}

func (g *GitLabService) createEnterpriseClient() (*gitlab.Client, error) {
	return gitlab.NewClient(g.Args["token"].(string), gitlab.WithBaseURL(g.GetArgs()["base_url"].(string)))
}
