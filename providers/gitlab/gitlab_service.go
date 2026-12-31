// SPDX-License-Identifier: Apache-2.0

package gitlab

import (
	"context"
	"net/http"
	"time"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/terraformutils"
	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

const gitLabDefaultURL = "https://gitlab.com/api/v4/"

// Most limits of GitLab count the requests of one minute, some those of a day.
const longestRetryAfter = 2 * time.Minute

type GitLabService struct { //nolint
	terraformutils.Service
	ctx context.Context
}

// UseContext ends requests, and waits between them, with the command.
func (g *GitLabService) UseContext(ctx context.Context) { g.ctx = ctx }

func (g *GitLabService) context() context.Context {
	if g.ctx == nil {
		return context.Background()
	}
	return g.ctx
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
	options := []gitlab.ClientOptionFunc{
		// Some limits only name the time to wait. Without these options, the
		// client ignores it and gives up after a few seconds.
		gitlab.WithRetryAfterBackoff(), gitlab.WithRetryAfterMax(longestRetryAfter),
		gitlab.WithHTTPClient(http.DefaultClient),
	}
	if baseURL := g.GetArgs()["base_url"].(string); baseURL != gitLabDefaultURL {
		options = append(options, gitlab.WithBaseURL(baseURL))
	}
	return gitlab.NewClient(g.Args["token"].(string), options...)
}
