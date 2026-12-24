// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/acm"
	acmtypes "github.com/aws/aws-sdk-go-v2/service/acm/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_iam_policy", "iam:ListPolicies", inventoryIAMPolicies)
	for _, entity := range []string{"role", "user", "group"} {
		registerInventory("aws_iam_"+entity+"_policy_attachment", "iam:ListPolicies", inventoryIAMPolicies)
	}
	registerInventory("aws_iam_instance_profile", "iam:ListInstanceProfiles", inventoryIAMProfiles)
	registerInventory("aws_iam_openid_connect_provider", "iam:ListOpenIDConnectProviders", inventoryIAMOIDC)
	registerInventory("aws_kms_key", "kms:ListKeys", inventoryKMSKeys)
	registerInventory("aws_kms_alias", "kms:ListAliases", inventoryKMSAliases)
	registerInventory("aws_secretsmanager_secret", "secretsmanager:ListSecrets", inventorySecrets)
	registerInventory("aws_ssm_parameter", "ssm:DescribeParameters", inventoryParameters)
	registerInventory("aws_acm_certificate", "acm:ListCertificates", inventoryCertificates)
}

var errIdentityMetadata = errors.New("invalid identity inventory metadata")

var inventoryKMSReference = regexp.MustCompile(`^arn:aws(?:-[a-z0-9]+)*:kms:[a-z0-9-]+:[0-9]{12}:(?:key|alias)/[a-zA-Z0-9_/-]+$`)
var inventoryPrincipalName = regexp.MustCompile(`^[a-zA-Z0-9_+=,.@-]{1,128}$`)

func identityID(kind, id string) bool {
	spec, _ := inventory.Lookup(kind)
	return spec.StateID.MatchString(id)
}

func identityMarker(marker *string, truncated bool) (*string, error) {
	if truncated != (aws.ToString(marker) != "") {
		return nil, errIdentityMetadata
	}
	return marker, nil
}

func inventoryIAMPolicies(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := iam.NewFromConfig(cfg)
	reader := (*iamSDKReader)(client)
	entity := map[string]iamtypes.EntityType{
		"aws_iam_role_policy_attachment":  iamtypes.EntityTypeRole,
		"aws_iam_user_policy_attachment":  iamtypes.EntityTypeUser,
		"aws_iam_group_policy_attachment": iamtypes.EntityTypeGroup,
	}[c.Type]
	input := iam.ListPoliciesInput{Scope: iamtypes.PolicyScopeTypeAll}
	if entity != "" {
		input.OnlyAttached = true
		input.PolicyUsageFilter = iamtypes.PolicyUsageTypePermissionsPolicy
	}
	seen := make(map[string]bool)
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		input.Marker = token
		p, err := reader.ListPolicies(ctx, &input)
		if err != nil {
			return nil, err
		}
		if p.Policies == nil {
			return nil, errIdentityMetadata
		}
		for _, policy := range p.Policies {
			id := aws.ToString(policy.Arn)
			ref, err := arn.Parse(id)
			if err != nil || !identityID("aws_iam_policy", id) || (ref.AccountID != account && ref.AccountID != "aws") || seen[id] {
				return nil, errIdentityMetadata
			}
			seen[id] = true
			if entity == "" {
				name, path := aws.ToString(policy.PolicyName), aws.ToString(policy.Path)
				if name == "" || ref.Resource != "policy"+path+name {
					return nil, errIdentityMetadata
				}
				addObservation(c, account, id, name, account, ref.AccountID == "aws", map[string]string{"path": path})
				continue
			}
			// Query just the requested principal kind, without fetching roles' trust documents.
			if err := inventoryPolicyEntities(ctx, client, c, id, entity); err != nil {
				c.Status = inventory.Incomplete
				return nil, err
			}
		}
		return identityMarker(p.Marker, p.IsTruncated)
	})
}

func inventoryPolicyEntities(ctx context.Context, client *iam.Client, c *inventory.Collection, id string, entity iamtypes.EntityType) error {
	principal := strings.ToLower(string(entity))
	add := func(name *string) {
		if !inventoryPrincipalName.MatchString(aws.ToString(name)) || entity != iamtypes.EntityTypeGroup && len(*name) > 64 {
			c.Status = inventory.Incomplete
			return
		}
		// The list proves the relationship, not who manages the principal.
		c.Resources = append(c.Resources, inventory.Resource{ID: *name + "/" + id, Ownership: "unknown", Config: map[string]string{principal: *name, "policy_arn": id}, Links: []inventory.Link{
			{Type: "aws_iam_" + principal, ID: *name, Region: "global", Relation: "principal"},
			{Type: "aws_iam_policy", ID: id, Region: "global", Relation: "policy"},
		}})
	}
	return inventoryPages(ctx, c, func(marker *string) (*string, error) {
		page, err := client.ListEntitiesForPolicy(ctx, &iam.ListEntitiesForPolicyInput{Marker: marker, PolicyArn: &id, EntityFilter: entity, PolicyUsageFilter: iamtypes.PolicyUsageTypePermissionsPolicy})
		if err != nil {
			return nil, err
		}
		switch entity {
		case iamtypes.EntityTypeRole:
			if page.PolicyRoles == nil {
				return nil, errIdentityMetadata
			}
			for _, role := range page.PolicyRoles {
				add(role.RoleName)
			}
		case iamtypes.EntityTypeGroup:
			if page.PolicyGroups == nil {
				return nil, errIdentityMetadata
			}
			for _, group := range page.PolicyGroups {
				add(group.GroupName)
			}
		case iamtypes.EntityTypeUser:
			if page.PolicyUsers == nil {
				return nil, errIdentityMetadata
			}
			for _, user := range page.PolicyUsers {
				add(user.UserName)
			}
		}
		return identityMarker(page.Marker, page.IsTruncated)
	})
}

func inventoryIAMProfiles(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*iamSDKReader)(iam.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListInstanceProfiles(ctx, &iam.ListInstanceProfilesInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.InstanceProfiles == nil {
			return nil, errIdentityMetadata
		}
		for _, profile := range p.InstanceProfiles {
			name, path := aws.ToString(profile.InstanceProfileName), aws.ToString(profile.Path)
			ref, err := arn.Parse(aws.ToString(profile.Arn))
			if err != nil || ref.Service != "iam" || ref.Region != "" || ref.AccountID != account || ref.Resource != "instance-profile"+path+name || !identityID(c.Type, name) || profile.Roles == nil || len(profile.Roles) > 1 {
				return nil, errIdentityMetadata
			}
			r := addObservation(c, account, name, name, account, false, map[string]string{"path": path})
			if len(profile.Roles) == 1 {
				role := aws.ToString(profile.Roles[0].RoleName)
				if !identityID("aws_iam_role", role) {
					return nil, errIdentityMetadata
				}
				r.Config["role"] = role
				r.Links = []inventory.Link{{Type: "aws_iam_role", ID: role, Region: "global", Relation: "role"}}
			}
		}
		return identityMarker(p.Marker, p.IsTruncated)
	})
}

func inventoryIAMOIDC(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*iamSDKReader)(iam.NewFromConfig(cfg))
	p, err := client.ListOpenIDConnectProviders(ctx, &iam.ListOpenIDConnectProvidersInput{})
	if err != nil {
		return err
	}
	if p.OpenIDConnectProviderList == nil {
		return errIdentityMetadata
	}
	for _, provider := range p.OpenIDConnectProviderList {
		id := aws.ToString(provider.Arn)
		ref, err := arn.Parse(id)
		if err != nil || !identityID(c.Type, id) || ref.AccountID != account {
			return errIdentityMetadata
		}
		addObservation(c, account, id, "", account, false, nil)
	}
	return nil
}

func inventoryKMSKeys(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := kms.NewFromConfig(cfg)
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListKeys(ctx, &kms.ListKeysInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.Keys == nil {
			return nil, errIdentityMetadata
		}
		for _, key := range p.Keys {
			id := aws.ToString(key.KeyId)
			ref, err := arn.Parse(aws.ToString(key.KeyArn))
			if err != nil || ref.Service != "kms" || ref.Region != cfg.Region || ref.AccountID != account || ref.Resource != "key/"+id || !identityID(c.Type, id) {
				return nil, errIdentityMetadata
			}
			out, err := client.DescribeKey(ctx, &kms.DescribeKeyInput{KeyId: key.KeyId})
			if err != nil {
				c.Status = inventory.Incomplete
				c.Resources = append(c.Resources, inventory.Resource{ID: id, Ownership: "unknown"})
				continue
			}
			m := out.KeyMetadata
			if m == nil || aws.ToString(m.KeyId) != id || aws.ToString(m.Arn) != *key.KeyArn || aws.ToString(m.AWSAccountId) != account || m.KeyManager == "" {
				return nil, errIdentityMetadata
			}
			config := map[string]string{"key_manager": string(m.KeyManager), "key_state": string(m.KeyState), "key_spec": string(m.KeySpec), "key_usage": string(m.KeyUsage), "origin": string(m.Origin)}
			if m.MultiRegion != nil {
				config["multi_region"] = strconv.FormatBool(*m.MultiRegion)
			}
			var regionalType kmstypes.MultiRegionKeyType
			if m.MultiRegionConfiguration != nil {
				regionalType = m.MultiRegionConfiguration.MultiRegionKeyType
				config["multi_region_key_type"] = string(regionalType)
			}
			r := addObservation(c, account, id, "", account, m.KeyManager != kmstypes.KeyManagerTypeCustomer, config)
			if r.Ownership == "account" {
				// A customer manager alone does not establish aws_kms_key ownership.
				switch {
				case m.KeyState == kmstypes.KeyStatePendingDeletion || m.KeyState == kmstypes.KeyStatePendingReplicaDeletion:
					r.Ownership, r.Evidence = "unknown", []string{"pending-deletion"}
				case regionalType == kmstypes.MultiRegionKeyTypeReplica:
					r.Ownership, r.Evidence = "unknown", []string{"multi-region-replica"}
				case aws.ToBool(m.MultiRegion) && regionalType != kmstypes.MultiRegionKeyTypePrimary:
					r.Ownership, r.Evidence = "unknown", []string{"multi-region-type-unknown"}
				}
			}
		}
		return identityMarker(p.NextMarker, p.Truncated)
	})
}

func inventoryKMSAliases(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := kms.NewFromConfig(cfg)
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListAliases(ctx, &kms.ListAliasesInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.Aliases == nil {
			return nil, errIdentityMetadata
		}
		for _, alias := range p.Aliases {
			name := aws.ToString(alias.AliasName)
			ref, err := arn.Parse(aws.ToString(alias.AliasArn))
			if err != nil || ref.Service != "kms" || ref.Region != cfg.Region || ref.AccountID != account || ref.Resource != name || !identityID(c.Type, name) {
				return nil, errIdentityMetadata
			}
			// KMS reserves alias/aws/ and returns predefined aliases with no target.
			reserved := strings.HasPrefix(ref.Resource, "alias/aws/")
			r := addObservation(c, account, name, name, account, reserved, nil)
			if target := aws.ToString(alias.TargetKeyId); identityID("aws_kms_key", target) {
				r.Config = map[string]string{"target_key_id": target}
				r.Links = []inventory.Link{{Type: "aws_kms_key", ID: target, Relation: "target_key"}}
			} else if !reserved || target != "" {
				return nil, errIdentityMetadata
			}
		}
		return identityMarker(p.NextMarker, p.Truncated)
	})
}

func identityEncryption(r *inventory.Resource, field, value string) error {
	if value == "" {
		return nil
	}
	link := inventory.Link{ID: value, Relation: "encryption_key"}
	if ref, err := arn.Parse(value); err == nil {
		if !inventoryKMSReference.MatchString(value) || strings.HasPrefix(ref.Resource, "key/alias/") {
			return errIdentityMetadata
		}
		link.Account, link.Region, link.ID = ref.AccountID, ref.Region, strings.TrimPrefix(ref.Resource, "key/")
	}
	switch {
	case identityID("aws_kms_key", link.ID):
		link.Type = "aws_kms_key"
	case identityID("aws_kms_alias", link.ID):
		link.Type = "aws_kms_alias"
	default:
		return errIdentityMetadata
	}
	r.Config[field] = value
	r.Links = []inventory.Link{link}
	return nil
}

func inventorySecrets(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := secretsmanager.NewFromConfig(cfg)
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListSecrets(ctx, &secretsmanager.ListSecretsInput{NextToken: token, IncludePlannedDeletion: aws.Bool(true)})
		if err != nil {
			return nil, err
		}
		if p.SecretList == nil {
			return nil, errIdentityMetadata
		}
		for _, secret := range p.SecretList {
			id, name := aws.ToString(secret.ARN), aws.ToString(secret.Name)
			ref, err := arn.Parse(id)
			if err != nil || !identityID(c.Type, id) || ref.Region != cfg.Region || ref.AccountID != account || name == "" || !strings.HasPrefix(ref.Resource, "secret:"+name+"-") || len(ref.Resource) != len("secret:")+len(name)+7 {
				return nil, errIdentityMetadata
			}
			external := aws.ToString(secret.OwningService) != "" || (aws.ToString(secret.PrimaryRegion) != "" && *secret.PrimaryRegion != cfg.Region)
			r := addObservation(c, account, id, name, account, external, map[string]string{})
			if secret.DeletedDate != nil && !external {
				r.Ownership, r.Evidence = "unknown", nil
			}
			if secret.RotationEnabled != nil {
				r.Config["rotation_enabled"] = strconv.FormatBool(*secret.RotationEnabled)
			}
			if err := identityEncryption(r, "kms_key_id", aws.ToString(secret.KmsKeyId)); err != nil {
				return nil, err
			}
		}
		return p.NextToken, nil
	})
}

func inventoryParameters(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ssmSDKReader)(ssm.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeParameters(ctx, &ssm.DescribeParametersInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.Parameters == nil {
			return nil, errIdentityMetadata
		}
		for _, parameter := range p.Parameters {
			name := aws.ToString(parameter.Name)
			if !identityID(c.Type, name) || parameter.Type == "" {
				return nil, errIdentityMetadata
			}
			r := inventory.Resource{ID: name, Name: name, Ownership: "unknown", Config: map[string]string{"type": string(parameter.Type), "tier": string(parameter.Tier)}}
			if parameter.ARN != nil {
				ref, err := arn.Parse(*parameter.ARN)
				if err != nil || ref.Service != "ssm" || ref.Region != cfg.Region || ref.AccountID != account || ref.Resource != "parameter/"+strings.TrimPrefix(name, "/") {
					return nil, errIdentityMetadata
				}
				r.Ownership, r.Evidence = "account", []string{"caller-account"}
			}
			if err := identityEncryption(&r, "key_id", aws.ToString(parameter.KeyId)); err != nil {
				return nil, err
			}
			c.Resources = append(c.Resources, r)
		}
		return p.NextToken, nil
	})
}

func inventoryCertificates(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*acmSDKReader)(acm.NewFromConfig(cfg))
	input := acm.ListCertificatesInput{
		Includes:                  &acmtypes.Filters{KeyTypes: acmtypes.KeyAlgorithm("").Values()},
		CertificateKeyPairOrigins: acmtypes.CertificateKeyPairOrigin("").Values(),
	}
	// The default query excludes N2, and setting RootHierarchyTypes selects
	// only N2. Keep independent cursors and deduplicate overlap across queries.
	seen := make(map[string]bool)
	readPage := func(token *string) (*string, error) {
		input.NextToken = token
		p, err := client.ListCertificates(ctx, &input)
		if err != nil {
			return nil, err
		}
		if p.CertificateSummaryList == nil {
			return nil, errIdentityMetadata
		}
		for _, cert := range p.CertificateSummaryList {
			id := aws.ToString(cert.CertificateArn)
			ref, err := arn.Parse(id)
			if err != nil || !identityID(c.Type, id) || ref.Region != cfg.Region || ref.AccountID != account {
				return nil, errIdentityMetadata
			}
			n2 := len(input.RootHierarchyTypes) != 0
			previous, exists := seen[id]
			if exists && previous == n2 {
				return nil, errIdentityMetadata
			}
			seen[id] = n2
			if !exists {
				addObservation(c, account, id, "", account, cert.ManagedBy != "", map[string]string{"status": string(cert.Status), "type": string(cert.Type), "key_algorithm": string(cert.KeyAlgorithm)})
			}
		}
		return p.NextToken, nil
	}
	if err := inventoryPages(ctx, c, readPage); err != nil {
		return err
	}
	input.RootHierarchyTypes = acmtypes.RootHierarchyType("").Values()
	if err := inventoryPages(ctx, c, readPage); err != nil {
		c.Status = inventory.Incomplete
		return err
	}
	return nil
}
