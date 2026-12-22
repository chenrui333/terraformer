// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/ecr"
	"github.com/aws/aws-sdk-go-v2/service/ecr/types"

	"github.com/chenrui333/terraformer/terraformutils"
)

var ecrAllowEmptyValues = []string{"tags."}

// Keep this list aligned with the AWS provider v5.100 aws_ecr_account_setting schema.
var ecrAccountSettingNames = []string{
	"BASIC_SCAN_TYPE_VERSION",
	"REGISTRY_POLICY_SCOPE",
}

type ecrOptionalResourceLoader struct {
	name  string
	load  func() error
	types []string
}

type EcrGenerator struct {
	AWSService
}

func (g *EcrGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}

	svc := (*ecrSDKReader)(ecr.NewFromConfig(config))

	if err := g.getOptionalRegistryResources(
		ecrOptionalResourceLoader{name: "account settings", types: []string{"aws_ecr_account_setting"}, load: func() error { return g.getAccountSettings(svc) }},
		ecrOptionalResourceLoader{name: "registry policy", types: []string{"aws_ecr_registry_policy"}, load: func() error { return g.getRegistryPolicy(svc) }},
		ecrOptionalResourceLoader{name: "registry scanning configuration", types: []string{"aws_ecr_registry_scanning_configuration"}, load: func() error { return g.getRegistryScanningConfiguration(svc) }},
		ecrOptionalResourceLoader{name: "replication configuration", types: []string{"aws_ecr_replication_configuration"}, load: func() error { return g.getReplicationConfiguration(svc) }},
		ecrOptionalResourceLoader{name: "pull-through cache rules", types: []string{"aws_ecr_pull_through_cache_rule"}, load: func() error { return g.getPullThroughCacheRules(svc) }},
		ecrOptionalResourceLoader{name: "repository creation templates", types: []string{"aws_ecr_repository_creation_template"}, load: func() error { return g.getRepositoryCreationTemplates(svc) }},
	); err != nil {
		return err
	}

	p := ecr.NewDescribeRepositoriesPaginator(svc, &ecr.DescribeRepositoriesInput{})
	for p.HasMorePages() {
		page, e := p.NextPage(context.TODO())
		if e != nil {
			return e
		}
		for _, repository := range page.Repositories {
			start := len(g.Resources)
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				*repository.RepositoryName,
				*repository.RepositoryName,
				"aws_ecr_repository",
				"aws",
				ecrAllowEmptyValues))

			repositoryPolicy, err := svc.GetRepositoryPolicy(context.TODO(), &ecr.GetRepositoryPolicyInput{
				RepositoryName: repository.RepositoryName,
				RegistryId:     repository.RegistryId,
			})
			// The repository can be deleted after it was listed.
			var deleted *types.RepositoryNotFoundException
			if errors.As(err, &deleted) {
				g.Resources = g.Resources[:start]
				continue
			}
			var noPolicy *types.RepositoryPolicyNotFoundException
			if err != nil && !errors.As(err, &noPolicy) {
				if err := g.skipOptional(fmt.Sprintf("ECR policy of repository %q", *repository.RepositoryName), err, "aws_ecr_repository_policy"); err != nil {
					return err
				}
			}
			if err == nil && StringValue(repositoryPolicy.PolicyText) != "" {
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
					*repository.RepositoryName,
					*repository.RepositoryName,
					"aws_ecr_repository_policy",
					"aws",
					ecrAllowEmptyValues))
			}

			lifecyclePolicy, err := svc.GetLifecyclePolicy(context.TODO(), &ecr.GetLifecyclePolicyInput{
				RepositoryName: repository.RepositoryName,
				RegistryId:     repository.RegistryId,
			})
			if errors.As(err, &deleted) {
				g.Resources = g.Resources[:start]
				continue
			}
			var noLifecycle *types.LifecyclePolicyNotFoundException
			if err != nil && !errors.As(err, &noLifecycle) {
				if err := g.skipOptional(fmt.Sprintf("ECR lifecycle policy of repository %q", *repository.RepositoryName), err, "aws_ecr_lifecycle_policy"); err != nil {
					return err
				}
			}
			if err == nil && StringValue(lifecyclePolicy.LifecyclePolicyText) != "" {
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
					*repository.RepositoryName,
					*repository.RepositoryName,
					"aws_ecr_lifecycle_policy",
					"aws",
					ecrAllowEmptyValues))
			}
		}
	}
	return nil
}

func (g *EcrGenerator) getOptionalRegistryResources(loaders ...ecrOptionalResourceLoader) error {
	for _, loader := range loaders {
		if err := g.loadOptional("ECR "+loader.name, loader.load, loader.types...); err != nil {
			return err
		}
	}
	return nil
}

func (g *EcrGenerator) getAccountSettings(svc *ecrSDKReader) error {
	for _, settingName := range ecrAccountSettingNames {
		setting, err := svc.GetAccountSetting(context.TODO(), &ecr.GetAccountSettingInput{
			Name: &settingName,
		})
		if ecrInvalidParameter(err) {
			continue
		}
		if err != nil {
			if err := g.skipOptional(fmt.Sprintf("ECR account setting %q", settingName), err, "aws_ecr_account_setting"); err != nil {
				return err
			}
			continue
		}
		value := StringValue(setting.Value)
		if value == "" {
			continue
		}

		name := StringValue(setting.Name)
		if name == "" {
			name = settingName
		}
		resource, ok := newEcrAccountSettingResource(name, value)
		if !ok {
			continue
		}
		g.Resources = append(g.Resources, resource)
	}
	return nil
}

func newEcrAccountSettingResource(name, value string) (terraformutils.Resource, bool) {
	if name == "" || value == "" {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		name,
		name,
		"aws_ecr_account_setting",
		"aws",
		map[string]string{
			"name":  name,
			"value": value,
		},
		ecrAllowEmptyValues,
		map[string]interface{}{},
	)
	setAwsFrameworkResourcePreserveIDAfterRefresh(&resource)
	return resource, true
}

func (g *EcrGenerator) getRegistryPolicy(svc *ecrSDKReader) error {
	policy, err := svc.GetRegistryPolicy(context.TODO(), &ecr.GetRegistryPolicyInput{})
	if ecrRegistryPolicyNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	registryID := StringValue(policy.RegistryId)
	if registryID == "" || StringValue(policy.PolicyText) == "" {
		return nil
	}

	g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
		registryID,
		"registry-policy",
		"aws_ecr_registry_policy",
		"aws",
		ecrAllowEmptyValues))
	return nil
}

func (g *EcrGenerator) getRegistryScanningConfiguration(svc *ecrSDKReader) error {
	scanningConfiguration, err := svc.GetRegistryScanningConfiguration(context.TODO(), &ecr.GetRegistryScanningConfigurationInput{})
	if err != nil {
		return err
	}
	registryID := StringValue(scanningConfiguration.RegistryId)
	if registryID == "" || scanningConfiguration.ScanningConfiguration == nil || scanningConfiguration.ScanningConfiguration.ScanType == "" {
		return nil
	}

	g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
		registryID,
		"registry-scanning-configuration",
		"aws_ecr_registry_scanning_configuration",
		"aws",
		ecrAllowEmptyValues))
	return nil
}

func (g *EcrGenerator) getReplicationConfiguration(svc *ecrSDKReader) error {
	registry, err := svc.DescribeRegistry(context.TODO(), &ecr.DescribeRegistryInput{})
	if err != nil {
		return err
	}
	registryID := StringValue(registry.RegistryId)
	if registryID == "" || registry.ReplicationConfiguration == nil || len(registry.ReplicationConfiguration.Rules) == 0 {
		return nil
	}

	g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
		registryID,
		"replication-configuration",
		"aws_ecr_replication_configuration",
		"aws",
		ecrAllowEmptyValues))
	return nil
}

func (g *EcrGenerator) getPullThroughCacheRules(svc *ecrSDKReader) error {
	p := ecr.NewDescribePullThroughCacheRulesPaginator(svc, &ecr.DescribePullThroughCacheRulesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if ecrPullThroughCacheRuleNotFound(err) {
			// The unfiltered list should only return this before any rules are found.
			return nil
		}
		if err != nil {
			return err
		}
		for _, rule := range page.PullThroughCacheRules {
			prefix := StringValue(rule.EcrRepositoryPrefix)
			if prefix == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				prefix,
				prefix,
				"aws_ecr_pull_through_cache_rule",
				"aws",
				ecrAllowEmptyValues))
		}
	}
	return nil
}

func (g *EcrGenerator) getRepositoryCreationTemplates(svc *ecrSDKReader) error {
	p := ecr.NewDescribeRepositoryCreationTemplatesPaginator(svc, &ecr.DescribeRepositoryCreationTemplatesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if ecrTemplateNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, template := range page.RepositoryCreationTemplates {
			prefix := StringValue(template.Prefix)
			if prefix == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				prefix,
				prefix,
				"aws_ecr_repository_creation_template",
				"aws",
				ecrAllowEmptyValues))
		}
	}
	return nil
}

func (g *EcrGenerator) PostConvertHook() error {
	for i, resource := range g.Resources {
		switch resource.InstanceInfo.Type {
		case "aws_ecr_repository_policy", "aws_ecr_lifecycle_policy", "aws_ecr_registry_policy":
			g.wrapEcrPolicy(i, "policy")
		case "aws_ecr_repository_creation_template":
			g.wrapEcrPolicy(i, "repository_policy")
			g.wrapEcrPolicy(i, "lifecycle_policy")
		}
	}
	return nil
}

func (g *EcrGenerator) wrapEcrPolicy(resourceIndex int, field string) {
	policy, ok := g.Resources[resourceIndex].Item[field].(string)
	if !ok || policy == "" {
		return
	}
	g.Resources[resourceIndex].Item[field] = fmt.Sprintf("<<POLICY\n%s\nPOLICY", g.escapeAwsInterpolation(policy))
}

func ecrInvalidParameter(err error) bool {
	var invalidParameter *types.InvalidParameterException
	return errors.As(err, &invalidParameter)
}

func ecrRegistryPolicyNotFound(err error) bool {
	var notFound *types.RegistryPolicyNotFoundException
	return errors.As(err, &notFound)
}

func ecrPullThroughCacheRuleNotFound(err error) bool {
	var notFound *types.PullThroughCacheRuleNotFoundException
	return errors.As(err, &notFound)
}

func ecrTemplateNotFound(err error) bool {
	var notFound *types.TemplateNotFoundException
	return errors.As(err, &notFound)
}
