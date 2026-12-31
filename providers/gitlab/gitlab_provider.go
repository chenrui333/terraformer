// SPDX-License-Identifier: Apache-2.0

package gitlab

import (
	"net/http"
	"os"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/pkg/errors"
	"github.com/zclconf/go-cty/cty"
	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

type GitLabProvider struct { //nolint
	terraformutils.Provider
	group     string
	token     string
	baseURL   string
	subgroups string
}

func (p GitLabProvider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{}
}

func (p GitLabProvider) GetProviderData(_ ...string) map[string]interface{} {
	return map[string]interface{}{
		"provider": map[string]interface{}{
			"gitlab": map[string]interface{}{
				// TODO: Should I add some default config here?
				// "token": p.token,
				// "base_url": p.baseURL,
			},
		},
	}
}

func (p *GitLabProvider) GetConfig() cty.Value {
	return cty.ObjectVal(map[string]cty.Value{
		"token": cty.StringVal(p.token),
		// NOTE: Real provider doesn't support empty/null base_url, only set when there's value
		"base_url": cty.StringVal(p.baseURL),
	})
}

// ValidateFilters prevents retired selectors from silently matching the
// entire remaining service. Reject secret-bearing filters before saving plans.
func (GitLabProvider) ValidateFilters(raw, _ []string) error {
	filters, err := terraformutils.ParseFilters(raw)
	if err != nil {
		return err
	}
	for _, f := range filters {
		switch strings.TrimPrefix(f.ServiceName, "gitlab_") {
		case "group_variable", "project_variable", "project_value":
			return errors.New("gitlab: CI/CD variables are not imported; remove the variable filter")
		}
		if f.FieldPath == "runners_token" {
			return errors.New("gitlab: runner registration tokens cannot be used as filters")
		}
	}
	return nil
}

// Init GitLabProvider with group
func (p *GitLabProvider) Init(args []string) error {
	p.group = ""
	p.token = ""
	p.baseURL = gitLabDefaultURL
	p.subgroups = subgroupsUnset

	if len(args) < 1 || args[0] == "" {
		return errors.New("gitlab: group is required")
	}

	group := args[0]
	token := ""
	baseURL := gitLabDefaultURL
	if len(args) > 1 && args[1] != "" {
		token = args[1]
	} else {
		token = os.Getenv("GITLAB_TOKEN")
		if token == "" {
			return errors.New("token requirement")
		}
	}
	if len(args) > 2 && args[2] != "" {
		baseURL = args[2]
	}
	if len(args) > 3 {
		switch args[3] {
		case subgroupsUnset, subgroupsInclude, subgroupsExclude:
			p.subgroups = args[3]
		default:
			return errors.New("gitlab: --include-subgroups must be true or false")
		}
	}
	p.group = group
	p.token = token
	p.baseURL = baseURL
	return nil
}

// Throttled reports that GitLab still limits the requests after all retries.
func (*GitLabProvider) Throttled(err error) bool {
	return gitlab.HasStatusCode(err, http.StatusTooManyRequests)
}

func (p *GitLabProvider) GetName() string {
	return "gitlab"
}

func (p *GitLabProvider) InitService(serviceName string, verbose bool) error {
	if !terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), serviceName, verbose, p.GetName()) {
		return errors.New(p.GetName() + ": " + serviceName + " not supported service")
	}
	p.Service.SetArgs(map[string]interface{}{
		"group":     p.group,
		"token":     p.token,
		"base_url":  p.baseURL,
		"subgroups": p.subgroups,
	})
	return nil
}

// GetSupportedService return map of support service for gitlab
func (p *GitLabProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	return map[string]terraformutils.ServiceGenerator{
		"projects": &ProjectGenerator{},
		"groups":   &GroupGenerator{},
	}
}
