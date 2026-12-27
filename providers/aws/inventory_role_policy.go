// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_iam_role_policy", "iam:ListRoles", inventoryRolePolicies)
}

func inventoryRolePolicies(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*iamSDKReader)(iam.NewFromConfig(cfg))
	prefix := "arn:" + inventory.AWSPartition(cfg.Region) + ":iam::" + account + ":role"
	seen := identitySeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListRoles(ctx, &iam.ListRolesInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.Roles == nil {
			return nil, errIdentityMetadata
		}
		for i := range p.Roles {
			role, path := aws.ToString(p.Roles[i].RoleName), aws.ToString(p.Roles[i].Path)
			if !validIAMPath(path) || !identityID("aws_iam_role", role) || aws.ToString(p.Roles[i].Arn) != prefix+path+role {
				c.Status = inventory.Incomplete
				continue
			}
			if seen.duplicate(c, role) {
				continue
			}
			managed := strings.HasPrefix(path, "/aws-service-role/") || strings.HasPrefix(path, "/aws-reserved/")
			if err := inventoryInlinePolicies(ctx, client, c, role, managed); err != nil {
				c.Status = inventory.Incomplete
				// One unreadable or deleted role does not hide the others.
				if !awsDenied(err) && !iamResourceMissing(err) || awsCredentialRefreshFailed(err) {
					return nil, err
				}
			}
		}
		return identityMarker(p.Marker, p.IsTruncated)
	})
}

// List names only. GetRolePolicy would return the document.
func inventoryInlinePolicies(ctx context.Context, client *iamSDKReader, c *inventory.Collection, role string, managed bool) error {
	seen := identitySeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListRolePolicies(ctx, &iam.ListRolePoliciesInput{RoleName: &role, Marker: token})
		if err != nil {
			return nil, err
		}
		if p.PolicyNames == nil {
			return nil, errIdentityMetadata
		}
		for _, name := range p.PolicyNames {
			id := role + ":" + name
			if !identityID(c.Type, id) {
				c.Status = inventory.Incomplete
				continue
			}
			if seen.duplicate(c, id) {
				continue
			}
			// The list proves the policy exists, not whether the role resource
			// or a separate policy resource manages it.
			r := inventory.Resource{ID: id, Name: name, Ownership: "unknown", Config: map[string]string{"role": role},
				Links: []inventory.Link{{Type: "aws_iam_role", ID: role, Region: "global", Relation: "role"}}}
			if managed {
				r.Ownership, r.Evidence = "external", []string{"provider-managed"}
			}
			c.Resources = append(c.Resources, r)
		}
		return identityMarker(p.Marker, p.IsTruncated)
	})
}
