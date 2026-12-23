// SPDX-License-Identifier: Apache-2.0

package github

import (
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/pkg/errors"
	"github.com/zclconf/go-cty/cty"
)

type GithubProvider struct { //nolint
	terraformutils.Provider
	owner          string
	token          string
	baseURL        string
	appID          int64
	installationID int64
	pem            string
	scope          githubScope
}

func (p GithubProvider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{}
}

func (p GithubProvider) GetProviderData(_ ...string) map[string]interface{} {
	return map[string]interface{}{
		"provider": map[string]interface{}{
			"github": map[string]interface{}{
				"owner":    p.owner,
				"base_url": p.baseURL,
			},
		},
	}
}

func (p *GithubProvider) GetConfig() cty.Value {
	if p.appID != 0 && p.installationID != 0 && p.pem != "" {
		return cty.ObjectVal(map[string]cty.Value{
			"owner":    cty.StringVal(p.owner),
			"base_url": cty.StringVal(p.baseURL),
			"app_auth": cty.ListVal(
				[]cty.Value{
					cty.ObjectVal(map[string]cty.Value{
						"id":              cty.StringVal(strconv.FormatInt(p.appID, 10)),
						"installation_id": cty.StringVal(strconv.FormatInt(p.installationID, 10)),
						"pem_file":        cty.StringVal(p.pem),
					}),
				},
			),
		})
	}
	return cty.ObjectVal(map[string]cty.Value{
		"owner":    cty.StringVal(p.owner),
		"token":    cty.StringVal(p.token),
		"base_url": cty.StringVal(p.baseURL),
	})
}

func githubTarget(args []string) (string, error) {
	if len(args) == 0 || args[0] == "" {
		return "", errors.New("github: owner is required")
	}
	if len(args) < 3 {
		return githubDefaultURL, nil
	}
	return normalizeGithubBaseURL(args[2])
}

// InitPlan renders only public settings. Never route ambient credentials to an
// endpoint supplied by an editable plan, even in the generated provider block.
func (p *GithubProvider) InitPlan(args []string) error {
	*p = GithubProvider{baseURL: githubDefaultURL}
	saved, err := githubTarget(args)
	if err != nil {
		return err
	}
	trusted, err := normalizeGithubBaseURL(os.Getenv("GITHUB_BASE_URL"))
	if err != nil || saved != trusted {
		return errors.New("github: set GITHUB_BASE_URL to the trusted discovery endpoint before replay")
	}
	p.owner, p.baseURL = args[0], trusted
	return nil
}

func (p *GithubProvider) Init(args []string) error {
	*p = GithubProvider{baseURL: githubDefaultURL}
	baseURL, err := githubTarget(args)
	if err != nil {
		return err
	}

	token := ""
	var appID int64
	var installationID int64
	pem := ""
	if appIDValue := os.Getenv("GITHUB_APP_ID"); appIDValue != "" {
		parsedAppID, err := strconv.ParseInt(appIDValue, 10, 64)
		if err != nil {
			return err
		}
		appID = parsedAppID
	}
	if installationIDValue := os.Getenv("GITHUB_APP_INSTALLATION_ID"); installationIDValue != "" {
		parsedInstallationID, err := strconv.ParseInt(installationIDValue, 10, 64)
		if err != nil {
			return err
		}
		installationID = parsedInstallationID
	}
	if pemValue := os.Getenv("GITHUB_APP_PEM_FILE"); pemValue != "" {
		pem = strings.ReplaceAll(pemValue, `\n`, "\n")
	}

	if len(args) > 1 && args[1] != "" {
		token = args[1]
	} else {
		token = os.Getenv("GITHUB_TOKEN")
		if token == "" && (appID == 0 || installationID == 0 || pem == "") {
			return errors.New("token requirement")
		}
	}
	p.owner = args[0]
	p.token = token
	p.baseURL = baseURL
	p.appID = appID
	p.installationID = installationID
	p.pem = pem
	return nil
}

func (p *GithubProvider) GetName() string {
	return "github"
}

// ValidateImport rejects duplicate ownership after service exclusions are applied.
func (*GithubProvider) ValidateImport(resources []string) error {
	if !slices.Contains(resources, "organization") {
		return nil
	}
	for _, service := range resources {
		switch service {
		case "members", "organization_blocks", "organization_projects":
			return errors.Errorf("github: organization already includes %s; select organization or its individual services, not both", service)
		}
	}
	return nil
}

// ValidateImportPlan also covers edited plans, before any GitHub authentication.
func (p *GithubProvider) ValidateImportPlan(services map[string][]terraformutils.Resource) error {
	if _, ok := services["organization"]; ok {
		if err := p.ValidateImport(slices.Sorted(maps.Keys(services))); err != nil {
			return err
		}
	}
	for _, rows := range services {
		for i := range rows {
			if info := rows[i].InstanceInfo; info != nil && (info.Type == "github_repository_webhook" || info.Type == "github_organization_webhook") {
				if err := checkWebhook(&rows[i]); err != nil {
					return err
				}
			}
		}
	}
	// An edited plan can rename both the aggregate and its selection. Its
	// rows still belong only to the aggregate or the matching split service.
	for service, rows := range services {
		if service == "organization" {
			continue
		}
		for i := range rows {
			info := rows[i].InstanceInfo
			if info == nil {
				continue // The common inventory validator reports missing state.
			}
			var owner string
			switch info.Type {
			case "github_membership":
				owner = "members"
			case "github_organization_block":
				owner = "organization_blocks"
			case "github_organization_project":
				owner = "organization_projects"
			default:
				continue
			}
			if service != owner {
				return errors.Errorf("github: %s cannot be imported under %q; select organization or %s", info.Type, service, owner)
			}
		}
	}
	return nil
}

func (p *GithubProvider) InitService(serviceName string, verbose bool) error {
	if !terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), serviceName, verbose, p.GetName()) {
		return errors.New(p.GetName() + ": " + serviceName + " not supported service")
	}
	p.Service.SetArgs(p.serviceArgs())
	return nil
}

func (p *GithubProvider) serviceArgs() map[string]interface{} {
	return map[string]interface{}{
		"org_id":          p.scope.orgID,
		"owner":           p.owner,
		"token":           p.token,
		"base_url":        p.baseURL,
		"app_id":          p.appID,
		"installation_id": p.installationID,
		"pem":             p.pem,
	}
}

// GetSupportedService return map of support service for Github
func (p *GithubProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	return map[string]terraformutils.ServiceGenerator{
		"actions_permissions":   &RepositorySettingsGenerator{types: []string{actionsPermissions, workflowPermissions}},
		"actions_runner_groups": &RepositorySettingsGenerator{types: []string{runnerGroup}},
		"environment_variables": &RepositorySettingsGenerator{types: []string{environmentVariable}},
		"actions_variables":     &RepositorySettingsGenerator{types: []string{organizationVariable, "actions_variable"}},
		"issue_labels":          &RepositorySettingsGenerator{types: []string{"issue_label"}},
		"members":               &MembersGenerator{},
		"organization":          &OrganizationGenerator{},
		"organization_blocks":   &OrganizationBlockGenerator{},
		"organization_projects": &OrganizationProjectGenerator{},
		"organization_rulesets": &RepositorySettingsGenerator{types: []string{organizationRuleset}},
		"organization_webhooks": &OrganizationWebhooksGenerator{},
		"repositories":          &RepositoriesGenerator{},
		"repository_environments": &RepositorySettingsGenerator{types: []string{
			"repository_environment", "repository_environment_deployment_policy",
		}},
		"repository_rulesets": &RepositorySettingsGenerator{types: []string{"repository_ruleset"}},
		"teams":               &TeamsGenerator{},
		"user_ssh_keys":       &UserSSHKeyGenerator{},
	}
}
