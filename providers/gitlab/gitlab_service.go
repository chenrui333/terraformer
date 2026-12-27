// SPDX-License-Identifier: Apache-2.0

package gitlab

import (
	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/terraformutils"
	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

const gitLabDefaultURL = "https://gitlab.com/api/v4/"

type GitLabService struct { //nolint
	terraformutils.Service
}

// TfSanitize encodes punctuation as -HEX-. Escape a literal introduction
// first so e.g. release/next and release-002F-next get different addresses.
var escapePrefix = lazyregexp.New(`-([0-9A-F]{4})`)

func childResourceName(parent, name string) string {
	return parent + "___" + escapePrefix.ReplaceAllString(name, "-002D-$1")
}

func (g *GitLabService) PostConvertHook() error {
	for _, r := range g.Resources {
		if r.InstanceInfo.Type == "gitlab_tag_protection" {
			keepOneTagGrantee(r.Item)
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
