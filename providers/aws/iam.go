// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"

	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/smithy-go"
)

var IamAllowEmptyValues = []string{"tags."}

var IamAdditionalFields = map[string]interface{}{}

type IamGenerator struct {
	AWSService
}

func (g *IamGenerator) InitResources() error {
	config, err := g.generateConfig()
	if err != nil {
		return err
	}
	svc := (*iamSDKReader)(iam.NewFromConfig(config))
	g.Resources = nil
	for _, load := range []func(*iamSDKReader) error{
		g.getUsers, g.getGroups, g.getPolicies, g.getRoles, g.getInstanceProfiles,
	} {
		if err := load(svc); err != nil {
			return err
		}
	}
	for _, load := range []func(*iamSDKReader) error{
		g.getAccountAlias, g.getAccountPasswordPolicy, g.getOpenIDConnectProviders,
		g.getSAMLProviders, g.getServiceLinkedRoles,
	} {
		if err := load(svc); err != nil && !iamResourceMissing(err) {
			return err
		}
	}
	return nil
}

func (g *IamGenerator) getAccountAlias(svc *iamSDKReader) error {
	seen := awsPageTokens{}
	p := iam.NewListAccountAliasesPaginator(svc, &iam.ListAccountAliasesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListAccountAliases", page.Marker, page.IsTruncated); err != nil {
			return err
		}
		for _, alias := range page.AccountAliases {
			if alias == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				alias,
				alias,
				"aws_iam_account_alias",
				"aws",
				map[string]string{"account_alias": alias},
				IamAllowEmptyValues,
				IamAdditionalFields,
			))
		}
	}
	return nil
}

func (g *IamGenerator) getAccountPasswordPolicy(svc *iamSDKReader) error {
	if _, err := svc.GetAccountPasswordPolicy(context.TODO(), &iam.GetAccountPasswordPolicyInput{}); err != nil {
		return err
	}
	g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
		"iam-account-password-policy",
		"account_password_policy",
		"aws_iam_account_password_policy",
		"aws",
		IamAllowEmptyValues,
	))
	return nil
}

func (g *IamGenerator) getOpenIDConnectProviders(svc *iamSDKReader) error {
	output, err := svc.ListOpenIDConnectProviders(context.TODO(), &iam.ListOpenIDConnectProvidersInput{})
	if err != nil {
		return err
	}
	for _, provider := range output.OpenIDConnectProviderList {
		providerARN := StringValue(provider.Arn)
		if providerARN == "" {
			continue
		}
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
			providerARN,
			iamResourceName("oidc", iamOpenIDConnectProviderName(providerARN)),
			"aws_iam_openid_connect_provider",
			"aws",
			IamAllowEmptyValues,
		))
	}
	return nil
}

func (g *IamGenerator) getSAMLProviders(svc *iamSDKReader) error {
	output, err := svc.ListSAMLProviders(context.TODO(), &iam.ListSAMLProvidersInput{})
	if err != nil {
		return err
	}
	for _, provider := range output.SAMLProviderList {
		providerARN := StringValue(provider.Arn)
		providerName := arnLastSegment(providerARN, "/")
		if providerARN == "" || providerName == "" {
			continue
		}
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
			providerARN,
			iamResourceName("saml", providerName),
			"aws_iam_saml_provider",
			"aws",
			IamAllowEmptyValues,
		))
	}
	return nil
}

func iamOpenIDConnectProviderName(providerARN string) string {
	if _, providerName, ok := strings.Cut(providerARN, ":oidc-provider/"); ok {
		return providerName
	}
	return arnLastSegment(providerARN, "/")
}

func iamResourceName(parts ...string) string {
	segments := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			segments = append(segments, part)
		}
	}
	if len(segments) == 0 {
		return "iam_resource"
	}
	return strings.Join(segments, "/")
}

func iamResourceMissing(err error) bool {
	var noSuchEntity *types.NoSuchEntityException
	if errors.As(err, &noSuchEntity) {
		return true
	}
	var apiErr smithy.APIError
	return errors.As(err, &apiErr) && (apiErr.ErrorCode() == "NoSuchEntity" || apiErr.ErrorCode() == "NoSuchEntityException")
}

func (g *IamGenerator) getRoles(svc *iamSDKReader) error {
	seen := awsPageTokens{}
	p := iam.NewListRolesPaginator(svc, &iam.ListRolesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListRoles", page.Marker, page.IsTruncated); err != nil {
			return err
		}
		for _, role := range page.Roles {
			if strings.HasPrefix(StringValue(role.Path), "/aws-service-role/") {
				continue
			}
			roleName := StringValue(role.RoleName)
			start := len(g.Resources)
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				roleName,
				roleName,
				"aws_iam_role",
				"aws",
				IamAllowEmptyValues))
			if err := g.getRolePolicies(svc, roleName); err != nil {
				if iamResourceMissing(err) {
					// The role disappeared after ListRoles; discard its partial inventory.
					g.Resources = g.Resources[:start]
					continue
				}
				return fmt.Errorf("IAM role %q: %w", roleName, err)
			}
		}
	}
	return nil
}

func (g *IamGenerator) getRolePolicies(svc *iamSDKReader, roleName string) error {
	inline := iam.NewListRolePoliciesPaginator(svc, &iam.ListRolePoliciesInput{RoleName: &roleName})
	inlineTokens := awsPageTokens{}
	for inline.HasMorePages() {
		page, err := inline.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := inlineTokens.check("ListRolePolicies", page.Marker, page.IsTruncated); err != nil {
			return err
		}
		for _, policyName := range page.PolicyNames {
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				roleName+":"+policyName,
				roleName+"_"+policyName,
				"aws_iam_role_policy",
				"aws",
				IamAllowEmptyValues))
		}
	}
	attached := iam.NewListAttachedRolePoliciesPaginator(svc, &iam.ListAttachedRolePoliciesInput{RoleName: &roleName})
	attachedTokens := awsPageTokens{}
	for attached.HasMorePages() {
		page, err := attached.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := attachedTokens.check("ListAttachedRolePolicies", page.Marker, page.IsTruncated); err != nil {
			return err
		}
		for _, attachedPolicy := range page.AttachedPolicies {
			g.Resources = append(g.Resources, terraformutils.NewResource(
				roleName+"/"+*attachedPolicy.PolicyArn,
				roleName+"_"+*attachedPolicy.PolicyName,
				"aws_iam_role_policy_attachment",
				"aws",
				map[string]string{
					"role":       roleName,
					"policy_arn": *attachedPolicy.PolicyArn,
				},
				IamAllowEmptyValues,
				map[string]interface{}{}))
		}
	}
	return nil
}

func (g *IamGenerator) getUsers(svc *iamSDKReader) error {
	seen := awsPageTokens{}
	p := iam.NewListUsersPaginator(svc, &iam.ListUsersInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListUsers", page.Marker, page.IsTruncated); err != nil {
			return err
		}
		for _, user := range page.Users {
			resourceName := StringValue(user.UserName)
			start := len(g.Resources)
			g.Resources = append(g.Resources, terraformutils.NewResource(
				resourceName,
				StringValue(user.UserId),
				"aws_iam_user",
				"aws",
				map[string]string{
					"force_destroy": "false",
				},
				IamAllowEmptyValues,
				map[string]interface{}{}))
			if err := g.getUserResources(svc, user); err != nil {
				if iamResourceMissing(err) {
					g.Resources = g.Resources[:start]
					continue
				}
				return fmt.Errorf("IAM user %q: %w", resourceName, err)
			}
		}
	}
	return nil
}

func (g *IamGenerator) getUserResources(svc *iamSDKReader, user types.User) error {
	if err := g.getUserPolicies(svc, user.UserName); err != nil {
		return err
	}
	if err := g.getUserPolicyAttachment(svc, user.UserName); err != nil {
		return err
	}
	if err := g.getUserGroup(svc, user.UserName); err != nil {
		return err
	}
	return g.getUserAccessKey(svc, user.UserName, StringValue(user.UserId))
}

func (g *IamGenerator) getUserGroup(svc *iamSDKReader, userName *string) error {
	seen := awsPageTokens{}
	p := iam.NewListGroupsForUserPaginator(svc, &iam.ListGroupsForUserInput{UserName: userName})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListGroupsForUser", page.Marker, page.IsTruncated); err != nil {
			return err
		}
		for _, group := range page.Groups {
			userGroupMembership := *userName + "/" + *group.GroupName
			g.Resources = append(g.Resources, terraformutils.NewResource(
				userGroupMembership,
				userGroupMembership,
				"aws_iam_user_group_membership",
				"aws",
				map[string]string{
					"user":     *userName,
					"groups.#": "1",
					"groups.0": *group.GroupName,
				},
				IamAllowEmptyValues,
				IamAdditionalFields,
			))
		}
	}
	return nil
}

func (g *IamGenerator) getUserPolicies(svc *iamSDKReader, userName *string) error {
	seen := awsPageTokens{}
	p := iam.NewListUserPoliciesPaginator(svc, &iam.ListUserPoliciesInput{UserName: userName})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListUserPolicies", page.Marker, page.IsTruncated); err != nil {
			return err
		}
		for _, policy := range page.PolicyNames {
			resourceName := StringValue(userName) + "_" + policy
			resourceName = strings.ReplaceAll(resourceName, "@", "")
			policyID := StringValue(userName) + ":" + policy
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				policyID,
				resourceName,
				"aws_iam_user_policy",
				"aws",
				IamAllowEmptyValues))
		}
	}
	return nil
}

func (g *IamGenerator) getUserPolicyAttachment(svc *iamSDKReader, userName *string) error {
	seen := awsPageTokens{}
	p := iam.NewListAttachedUserPoliciesPaginator(svc, &iam.ListAttachedUserPoliciesInput{
		UserName: userName,
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListAttachedUserPolicies", page.Marker, page.IsTruncated); err != nil {
			return err
		}
		for _, attachedPolicy := range page.AttachedPolicies {
			g.Resources = append(g.Resources, terraformutils.NewResource(
				*userName+"/"+*attachedPolicy.PolicyArn,
				*userName+"_"+*attachedPolicy.PolicyName,
				"aws_iam_user_policy_attachment",
				"aws",
				map[string]string{
					"user":       *userName,
					"policy_arn": *attachedPolicy.PolicyArn,
				},
				IamAllowEmptyValues,
				map[string]interface{}{}))
		}
	}
	return nil
}

func (g *IamGenerator) getPolicies(svc *iamSDKReader) error {
	seen := awsPageTokens{}
	p := iam.NewListPoliciesPaginator(svc, &iam.ListPoliciesInput{Scope: types.PolicyScopeTypeLocal})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListPolicies", page.Marker, page.IsTruncated); err != nil {
			return err
		}
		for _, policy := range page.Policies {
			resourceName := StringValue(policy.PolicyName)
			policyARN := StringValue(policy.Arn)

			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				policyARN,
				resourceName,
				"aws_iam_policy",
				"aws",
				IamAllowEmptyValues))
		}
	}
	return nil
}

func (g *IamGenerator) getGroups(svc *iamSDKReader) error {
	seen := awsPageTokens{}
	p := iam.NewListGroupsPaginator(svc, &iam.ListGroupsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListGroups", page.Marker, page.IsTruncated); err != nil {
			return err
		}
		for _, group := range page.Groups {
			resourceName := StringValue(group.GroupName)
			start := len(g.Resources)
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				resourceName,
				resourceName,
				"aws_iam_group",
				"aws",
				IamAllowEmptyValues))
			err := g.getGroupPolicies(svc, group)
			if err == nil {
				err = g.getAttachedGroupPolicies(svc, group)
			}
			if err != nil {
				if iamResourceMissing(err) {
					g.Resources = g.Resources[:start]
					continue
				}
				return fmt.Errorf("IAM group %q: %w", resourceName, err)
			}
		}
	}
	return nil
}

func (g *IamGenerator) getGroupPolicies(svc *iamSDKReader, group types.Group) error {
	seen := awsPageTokens{}
	groupPoliciesPage := iam.NewListGroupPoliciesPaginator(svc, &iam.ListGroupPoliciesInput{GroupName: group.GroupName})
	for groupPoliciesPage.HasMorePages() {
		groupPoliciesNextPage, err := groupPoliciesPage.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListGroupPolicies", groupPoliciesNextPage.Marker, groupPoliciesNextPage.IsTruncated); err != nil {
			return err
		}
		for _, policy := range groupPoliciesNextPage.PolicyNames {
			id := *group.GroupName + ":" + policy
			groupPolicyName := *group.GroupName + "_" + policy
			g.Resources = append(g.Resources, terraformutils.NewResource(
				id,
				groupPolicyName,
				"aws_iam_group_policy",
				"aws",
				map[string]string{},
				IamAllowEmptyValues,
				IamAdditionalFields))
		}
	}
	return nil
}

func (g *IamGenerator) getAttachedGroupPolicies(svc *iamSDKReader, group types.Group) error {
	seen := awsPageTokens{}
	groupAttachedPoliciesPage := iam.NewListAttachedGroupPoliciesPaginator(svc,
		&iam.ListAttachedGroupPoliciesInput{GroupName: group.GroupName})
	for groupAttachedPoliciesPage.HasMorePages() {
		groupAttachedPoliciesNextPage, err := groupAttachedPoliciesPage.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListAttachedGroupPolicies", groupAttachedPoliciesNextPage.Marker, groupAttachedPoliciesNextPage.IsTruncated); err != nil {
			return err
		}
		for _, attachedPolicy := range groupAttachedPoliciesNextPage.AttachedPolicies {
			if !strings.Contains(*attachedPolicy.PolicyArn, "arn:aws:iam::aws") {
				continue // map only AWS managed policies since others should be managed by
			}
			id := *group.GroupName + "/" + *attachedPolicy.PolicyArn
			g.Resources = append(g.Resources, terraformutils.NewResource(
				id,
				*group.GroupName+"_"+*attachedPolicy.PolicyName,
				"aws_iam_group_policy_attachment",
				"aws",
				map[string]string{
					"group":      *group.GroupName,
					"policy_arn": *attachedPolicy.PolicyArn,
				},
				IamAllowEmptyValues,
				IamAdditionalFields))
		}
	}
	return nil
}

func (g *IamGenerator) getInstanceProfiles(svc *iamSDKReader) error {
	seen := awsPageTokens{}
	p := iam.NewListInstanceProfilesPaginator(svc, &iam.ListInstanceProfilesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListInstanceProfiles", page.Marker, page.IsTruncated); err != nil {
			return err
		}
		for _, instanceProfile := range page.InstanceProfiles {
			resourceName := *instanceProfile.InstanceProfileName

			g.Resources = append(g.Resources, terraformutils.NewResource(
				resourceName,
				resourceName,
				"aws_iam_instance_profile",
				"aws",
				map[string]string{
					"name": resourceName,
				},
				IamAllowEmptyValues,
				IamAdditionalFields))
		}
	}
	return nil
}

func (g *IamGenerator) getUserAccessKey(svc *iamSDKReader, userName *string, userID string) error {
	seen := awsPageTokens{}
	p := iam.NewListAccessKeysPaginator(svc, &iam.ListAccessKeysInput{UserName: userName})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListAccessKeys", page.Marker, page.IsTruncated); err != nil {
			return err
		}
		for _, key := range page.AccessKeyMetadata {
			accessKeyID := StringValue(key.AccessKeyId)
			g.Resources = append(g.Resources, terraformutils.NewResource(
				accessKeyID,
				accessKeyID,
				"aws_iam_access_key",
				"aws",
				map[string]string{
					"user": *userName,
				},
				IamAllowEmptyValues,
				map[string]interface{}{
					"depends_on": []string{"aws_iam_user.tfer--" + userID},
				}))
		}
	}
	return nil
}

func (g *IamGenerator) getServiceLinkedRoles(svc *iamSDKReader) error {
	seen := awsPageTokens{}
	slrPathPrefix := "/aws-service-role/"
	p := iam.NewListRolesPaginator(svc, &iam.ListRolesInput{
		PathPrefix: &slrPathPrefix,
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListRoles", page.Marker, page.IsTruncated); err != nil {
			return err
		}
		for _, role := range page.Roles {
			roleARN := StringValue(role.Arn)
			if roleARN == "" {
				continue
			}
			roleName := StringValue(role.RoleName)
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				roleARN,
				iamResourceName("slr", roleName),
				"aws_iam_service_linked_role",
				"aws",
				IamAllowEmptyValues))
		}
	}
	return nil
}

// PostGenerateHook for add policy json as heredoc
func (g *IamGenerator) PostConvertHook() error {
	for i, resource := range g.Resources {
		switch resource.InstanceInfo.Type {
		case "aws_iam_policy", "aws_iam_user_policy", "aws_iam_group_policy", "aws_iam_role_policy":
			policy := g.escapeAwsInterpolation(resource.Item["policy"].(string))
			resource.Item["policy"] = fmt.Sprintf(`<<POLICY
%s
POLICY`, policy)
		case "aws_iam_role":
			policy := g.escapeAwsInterpolation(resource.Item["assume_role_policy"].(string))
			g.Resources[i].Item["assume_role_policy"] = fmt.Sprintf(`<<POLICY
%s
POLICY`, policy)
		case "aws_iam_instance_profile":
			delete(resource.Item, "roles")
		}
	}
	return nil
}
