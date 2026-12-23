// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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

// A filter for another AWS service must not restrict IAM. Global filters
// still need the full inventory for post-refresh matching.
func (g *IamGenerator) wantsIAM(kinds ...string) bool {
	typed := false
	for _, filter := range g.Filter {
		if filter.ServiceName == "" || slices.Contains(kinds, filter.ServiceName) {
			return true
		}
		typed = typed || strings.HasPrefix(filter.ServiceName, "iam_")
	}
	return !typed
}

// Restrict per-principal API calls independently: a filter on the principal
// itself must not exclude policies selected under a different principal.
func (g *IamGenerator) wantsIAMChild(kind, field, principal, separator string) bool {
	if !g.wantsIAM(kind) {
		return false
	}
	for _, filter := range g.Filter {
		if filter.ServiceName != kind {
			continue
		}
		switch {
		case filter.FieldPath == field:
			if !slices.Contains(filter.AcceptableValues, principal) {
				return false
			}
		case filter.FieldPath == "id" && separator != "":
			if !slices.ContainsFunc(filter.AcceptableValues, func(id string) bool {
				parent, _, ok := strings.Cut(id, separator)
				return ok && parent == principal
			}) {
				return false
			}
		}
	}
	return true
}

func (g *IamGenerator) InitResources() error {
	config, err := g.generateConfig()
	if err != nil {
		return err
	}
	svc := (*iamSDKReader)(iam.NewFromConfig(config))
	g.Resources = nil
	for _, loader := range []struct {
		selected bool
		load     func(*iamSDKReader) error
		optional bool
	}{
		{g.wantsIAM("iam_user", "iam_user_policy", "iam_user_policy_attachment", "iam_user_group_membership", "iam_access_key"), g.getUsers, false},
		{g.wantsIAM("iam_group", "iam_group_policy", "iam_group_policy_attachment"), g.getGroups, false},
		{g.wantsIAM("iam_policy"), g.getPolicies, false},
		{g.wantsIAM("iam_role", "iam_role_policy", "iam_role_policy_attachment"), g.getRoles, false},
		{g.wantsIAM("iam_instance_profile"), g.getInstanceProfiles, false},
		{g.wantsIAM("iam_account_alias"), g.getAccountAlias, true},
		{g.wantsIAM("iam_account_password_policy"), g.getAccountPasswordPolicy, true},
		{g.wantsIAM("iam_openid_connect_provider"), g.getOpenIDConnectProviders, true},
		{g.wantsIAM("iam_saml_provider"), g.getSAMLProviders, true},
		{g.wantsIAM("iam_service_linked_role"), g.getServiceLinkedRoles, true},
	} {
		if !loader.selected {
			continue
		}
		if err := loader.load(svc); err != nil && (!loader.optional || !iamResourceMissing(err)) {
			return err
		}
	}
	g.resolveAttachmentNames()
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
			if g.wantsIAM("iam_role") {
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
					roleName, roleName, "aws_iam_role", "aws", IamAllowEmptyValues))
			}
			var err error
			if g.wantsIAMChild("iam_role_policy", "role", roleName, ":") {
				err = g.getRolePolicies(svc, roleName)
			}
			if err == nil && g.wantsIAMChild("iam_role_policy_attachment", "role", roleName, "/") {
				err = g.getAttachedRolePolicies(svc, roleName)
			}
			if err != nil {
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
	return nil
}

func newIAMPolicyAttachment(resourceType, kind, principal string, policy types.AttachedPolicy) terraformutils.Resource {
	arn := *policy.PolicyArn
	id := principal + "/" + arn
	name := principal + "_" + *policy.PolicyName
	// Customer-managed group attachments already use the complete identity.
	// So do AWS-managed ones in other partitions; keep those addresses stable.
	if kind == "group" && !strings.HasPrefix(arn, "arn:aws:iam::aws:policy/") {
		name = iamAttachmentName(id)
	}
	return terraformutils.NewResource(id, name, resourceType, "aws",
		map[string]string{kind: principal, "policy_arn": arn}, IamAllowEmptyValues, IamAdditionalFields)
}

func iamAttachmentName(id string) string {
	return fmt.Sprintf("attachment-%x", sha256.Sum256([]byte(id)))
}

// AWS-managed policies have "aws" as their account in every partition.
func iamAWSManagedPolicy(arn string) bool {
	parts := strings.SplitN(arn, ":", 6)
	return len(parts) == 6 && parts[0] == "arn" && parts[2] == "iam" && parts[4] == "aws" && strings.HasPrefix(parts[5], "policy/")
}

// Resolve after collecting all pages, before filtering. The unique AWS-managed
// policy keeps the legacy address regardless of discovery order. Hash both
// identities if the legacy principal_policy join itself is ambiguous.
func (g *IamGenerator) resolveAttachmentNames() {
	type count struct{ total, managed int }
	counts := make(map[string]count)
	for _, r := range g.Resources {
		if !strings.HasSuffix(r.InstanceInfo.Type, "_policy_attachment") {
			continue
		}
		c := counts[r.InstanceInfo.Id]
		c.total++
		if iamAWSManagedPolicy(r.InstanceState.Attributes["policy_arn"]) {
			c.managed++
		}
		counts[r.InstanceInfo.Id] = c
	}
	for i := range g.Resources {
		r := &g.Resources[i]
		c := counts[r.InstanceInfo.Id]
		if c.total < 2 || (c.managed == 1 && iamAWSManagedPolicy(r.InstanceState.Attributes["policy_arn"])) {
			continue
		}
		r.ResourceName = terraformutils.TfSanitize(iamAttachmentName(r.InstanceState.ID))
		r.InstanceInfo.Id = r.InstanceInfo.Type + "." + r.ResourceName
	}
}

func (g *IamGenerator) getAttachedRolePolicies(svc *iamSDKReader, roleName string) error {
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
			g.Resources = append(g.Resources, newIAMPolicyAttachment("aws_iam_role_policy_attachment", "role", roleName, attachedPolicy))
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
			if g.wantsIAM("iam_user") {
				g.Resources = append(g.Resources, terraformutils.NewResource(
					resourceName, StringValue(user.UserId), "aws_iam_user", "aws",
					map[string]string{"force_destroy": "false"}, IamAllowEmptyValues, IamAdditionalFields))
			}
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
	for _, child := range []struct {
		kind, separator string
		load            func(*iamSDKReader, *string) error
	}{
		{"iam_user_policy", ":", g.getUserPolicies},
		{"iam_user_policy_attachment", "/", g.getUserPolicyAttachment},
		{"iam_user_group_membership", "/", g.getUserGroup},
		{"iam_access_key", "", g.getUserAccessKey},
	} {
		if g.wantsIAMChild(child.kind, "user", StringValue(user.UserName), child.separator) {
			if err := child.load(svc, user.UserName); err != nil {
				return err
			}
		}
	}
	return nil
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
			g.Resources = append(g.Resources, newIAMPolicyAttachment("aws_iam_user_policy_attachment", "user", *userName, attachedPolicy))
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
			if g.wantsIAM("iam_group") {
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
					resourceName, resourceName, "aws_iam_group", "aws", IamAllowEmptyValues))
			}
			var err error
			if g.wantsIAMChild("iam_group_policy", "group", resourceName, ":") {
				err = g.getGroupPolicies(svc, group)
			}
			if err == nil && g.wantsIAMChild("iam_group_policy_attachment", "group", resourceName, "/") {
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
			g.Resources = append(g.Resources, newIAMPolicyAttachment("aws_iam_group_policy_attachment", "group", *group.GroupName, attachedPolicy))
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

func (g *IamGenerator) getUserAccessKey(svc *iamSDKReader, userName *string) error {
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
				IamAdditionalFields))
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

func wrapIAMPolicy(item map[string]any, field string) {
	policy, _ := item[field].(string)
	if policy == "" {
		return
	}
	item[field] = "<<POLICY\n" + escapeHCLTemplate(policy) + "\nPOLICY"
}

func (g *IamGenerator) PostRefreshCleanup() {
	g.Service.PostRefreshCleanup()
	resolveAWSAddressCollisions(g.Resources)
}

// Keep the trust document literal, including IRSA subject and audience
// conditions. Only an exact Federated principal creates a local dependency.
func iamTrustDependencies(policy string, issuers map[string]string) []string {
	var doc struct{ Statement any }
	if len(issuers) == 0 || json.Unmarshal([]byte(policy), &doc) != nil {
		return nil
	}
	list := func(v any) []any {
		if values, ok := v.([]any); ok {
			return values
		}
		return []any{v}
	}
	var deps []string
	for _, value := range list(doc.Statement) {
		statement, _ := value.(map[string]any)
		principal, _ := statement["Principal"].(map[string]any)
		for _, value := range list(principal["Federated"]) {
			if arn, ok := value.(string); ok && issuers[arn] != "" {
				deps = append(deps, issuers[arn])
			}
		}
	}
	slices.Sort(deps)
	return slices.Compact(deps)
}

func (g *IamGenerator) PostConvertHook() error {
	// Only reference users that survived filtering and refresh.
	users := make(map[string]string)
	issuers := make(map[string]string)
	for _, resource := range g.Resources {
		switch resource.InstanceInfo.Type {
		case "aws_iam_user":
			users[resource.InstanceState.ID] = resource.InstanceInfo.Id
		case "aws_iam_openid_connect_provider":
			issuers[resource.InstanceState.ID] = resource.InstanceInfo.Id
		}
	}
	for _, resource := range g.Resources {
		switch resource.InstanceInfo.Type {
		case "aws_iam_openid_connect_provider":
			// IAM returns the issuer without a scheme, but configuration requires HTTPS.
			if issuer, _ := resource.Item["url"].(string); issuer != "" && !strings.Contains(issuer, "://") {
				resource.Item["url"] = "https://" + issuer
			}
		case "aws_iam_access_key":
			if address := users[resource.InstanceState.Attributes["user"]]; address != "" {
				resource.Item["depends_on"] = []string{address}
			}
		case "aws_iam_policy", "aws_iam_user_policy", "aws_iam_group_policy", "aws_iam_role_policy":
			wrapIAMPolicy(resource.Item, "policy")
		case "aws_iam_role":
			// The provider also reads these deprecated fields on the role.
			// Policy ownership belongs to the standalone resources.
			delete(resource.Item, "inline_policy")
			delete(resource.Item, "managed_policy_arns")
			policy, _ := resource.Item["assume_role_policy"].(string)
			if deps := iamTrustDependencies(policy, issuers); len(deps) != 0 {
				resource.Item["depends_on"] = deps
			}
			wrapIAMPolicy(resource.Item, "assume_role_policy")
		case "aws_iam_instance_profile":
			delete(resource.Item, "roles")
		}
	}
	return nil
}
