// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"

	"github.com/aws/aws-sdk-go-v2/service/organizations"
	"github.com/aws/aws-sdk-go-v2/service/organizations/types"
)

var organizationAllowEmptyValues = []string{"tags."}

type OrganizationGenerator struct {
	AWSService
}

type organizationClient interface {
	ListAccountsForParent(context.Context, *organizations.ListAccountsForParentInput, ...func(*organizations.Options)) (*organizations.ListAccountsForParentOutput, error)
	ListOrganizationalUnitsForParent(context.Context, *organizations.ListOrganizationalUnitsForParentInput, ...func(*organizations.Options)) (*organizations.ListOrganizationalUnitsForParentOutput, error)
	ListTargetsForPolicy(context.Context, *organizations.ListTargetsForPolicyInput, ...func(*organizations.Options)) (*organizations.ListTargetsForPolicyOutput, error)
}

func (g *OrganizationGenerator) traverseNode(svc organizationClient, parentID string) error {
	var accountNextToken *string
	seen := awsPageTokens{}
	for {
		accountsForParent, err := svc.ListAccountsForParent(context.TODO(),
			&organizations.ListAccountsForParentInput{
				ParentId:  aws.String(parentID),
				NextToken: accountNextToken,
			})
		if err != nil {
			return fmt.Errorf("list organization accounts for parent %s: %w", parentID, err)
		}
		if err := seen.check("ListAccountsForParent", accountsForParent.NextToken, false); err != nil {
			return err
		}
		for _, account := range accountsForParent.Accounts {
			// Closed accounts stay listed for 90 days, but cannot be read.
			if account.State == types.AccountStateClosed {
				if err := g.skipResource(importreport.ReasonDeleted, "organizations_account", StringValue(account.Id), "the account is closed"); err != nil {
					return err
				}
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				StringValue(account.Id),
				StringValue(account.Name),
				"aws_organizations_account",
				"aws",
				map[string]string{
					"id":  StringValue(account.Id),
					"arn": StringValue(account.Arn),
				},
				organizationAllowEmptyValues,
				map[string]interface{}{},
			))
		}
		accountNextToken = accountsForParent.NextToken
		if !awsHasMorePages(accountNextToken) {
			break
		}
	}

	var unitNextToken *string
	seen = awsPageTokens{}
	for {
		unitsForParent, err := svc.ListOrganizationalUnitsForParent(context.TODO(),
			&organizations.ListOrganizationalUnitsForParentInput{
				ParentId:  aws.String(parentID),
				NextToken: unitNextToken,
			})
		if err != nil {
			return fmt.Errorf("list organization units for parent %s: %w", parentID, err)
		}
		if err := seen.check("ListOrganizationalUnitsForParent", unitsForParent.NextToken, false); err != nil {
			return err
		}
		for _, unit := range unitsForParent.OrganizationalUnits {
			unitID := StringValue(unit.Id)
			g.Resources = append(g.Resources, terraformutils.NewResource(
				unitID,
				StringValue(unit.Name),
				"aws_organizations_organizational_unit",
				"aws",
				map[string]string{
					"id":  unitID,
					"arn": StringValue(unit.Arn),
				},
				organizationAllowEmptyValues,
				map[string]interface{}{},
			))
			if err := g.traverseNode(svc, unitID); err != nil {
				return err
			}
		}
		unitNextToken = unitsForParent.NextToken
		if !awsHasMorePages(unitNextToken) {
			break
		}
	}
	return nil
}

func (g *OrganizationGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*organizationsSDKReader)(organizations.NewFromConfig(config))

	// Any member account can describe the organization, but only its management
	// account or a delegated administrator can list the roots. Start with the
	// roots, so that other accounts never claim the organization.
	var rootIDs []string
	seen := awsPageTokens{}
	rootPages := organizations.NewListRootsPaginator(svc, &organizations.ListRootsInput{})
	for rootPages.HasMorePages() {
		page, err := rootPages.NextPage(context.TODO())
		if err != nil {
			return awsDiscoveryError("organization roots, which only the management account or a delegated administrator can list", err)
		}
		if err := seen.check("ListRoots", page.NextToken, false); err != nil {
			return err
		}
		for _, root := range page.Roots {
			rootIDs = append(rootIDs, StringValue(root.Id))
		}
	}
	if err := g.addOrganization(svc); err != nil {
		return err
	}
	for _, rootID := range rootIDs {
		if err := g.traverseNode(svc, rootID); err != nil {
			return err
		}
	}

	seen = awsPageTokens{}
	p := organizations.NewListPoliciesPaginator(svc, &organizations.ListPoliciesInput{
		Filter: types.PolicyTypeServiceControlPolicy,
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListPolicies", page.NextToken, false); err != nil {
			return err
		}
		for _, policy := range page.Policies {
			policyID := StringValue(policy.Id)
			policyName := StringValue(policy.Name)
			if policy.AwsManaged {
				if err := g.skipResource(importreport.ReasonProviderManaged, "organizations_policy", policyID, "AWS manages this policy"); err != nil {
					return err
				}
			} else {
				g.Resources = append(g.Resources, terraformutils.NewResource(
					policyID,
					policyName,
					"aws_organizations_policy",
					"aws",
					map[string]string{
						"id":  policyID,
						"arn": StringValue(policy.Arn),
					},
					organizationAllowEmptyValues,
					map[string]interface{}{},
				))
			}

			if err := g.addPolicyAttachments(svc, policyID, policyName); err != nil {
				return err
			}
		}
	}

	return nil
}

// addOrganization adds the organization once. The provider reads and deletes
// whichever organization the credentials belong to and ignores the ID, so every
// further aws_organizations_organization would own the same object.
func (g *OrganizationGenerator) addOrganization(svc *organizationsSDKReader) error {
	output, err := svc.DescribeOrganization(context.TODO(), &organizations.DescribeOrganizationInput{})
	if err != nil {
		return awsDiscoveryError("the organization", err)
	}
	if output.Organization == nil {
		return errors.New("DescribeOrganization returned no organization")
	}
	id := StringValue(output.Organization.Id)
	// Releases before 0.21.0 used account IDs here.
	for _, selected := range slices.Sorted(maps.Keys(awsTypedIDFilterValues(g.Filter, "organizations_organization"))) {
		if selected != id {
			return importreport.Guidance(fmt.Sprintf("cannot import aws_organizations_organization %q: these credentials belong to organization %q", selected, id))
		}
	}
	g.Resources = append(g.Resources, terraformutils.NewResource(
		id,
		id,
		"aws_organizations_organization",
		"aws",
		map[string]string{
			"id":  id,
			"arn": StringValue(output.Organization.Arn),
		},
		organizationAllowEmptyValues,
		map[string]interface{}{},
	))
	return nil
}

func (g *OrganizationGenerator) addPolicyAttachments(svc organizationClient, policyID, policyName string) error {
	var nextToken *string
	seen := awsPageTokens{}
	for {
		targetsForPolicy, err := svc.ListTargetsForPolicy(context.TODO(),
			&organizations.ListTargetsForPolicyInput{
				PolicyId:  aws.String(policyID),
				NextToken: nextToken,
			})
		if err != nil {
			return fmt.Errorf("list organization targets for policy %s: %w", policyID, err)
		}
		if err := seen.check("ListTargetsForPolicy", targetsForPolicy.NextToken, false); err != nil {
			return err
		}
		for _, target := range targetsForPolicy.Targets {
			targetID := StringValue(target.TargetId)
			g.Resources = append(g.Resources, terraformutils.NewResource(
				targetID+":"+policyID,
				"pa-"+targetID+":"+policyName,
				"aws_organizations_policy_attachment",
				"aws",
				map[string]string{
					"policy_id": policyID,
					"target_id": targetID,
				},
				organizationAllowEmptyValues,
				map[string]interface{}{},
			))
		}
		nextToken = targetsForPolicy.NextToken
		if !awsHasMorePages(nextToken) {
			break
		}
	}
	return nil
}

// Accounts can share a name, and so can units below different parents.
func (g *OrganizationGenerator) PostRefreshCleanup() {
	g.Service.PostRefreshCleanup()
	resolveAWSAddressCollisions(g.Resources)
}

func (g *OrganizationGenerator) PostConvertHook() error {
	// Policies use ${...} for their own variables.
	terraformutils.EscapeResourceLiterals(g.Resources)
	return nil
}
