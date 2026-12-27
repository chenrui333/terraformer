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
	registerInventory("aws_iam_user", "iam:ListUsers", inventoryIAMEntities)
	registerInventory("aws_iam_group", "iam:ListGroups", inventoryIAMEntities)
	registerInventory("aws_iam_user_policy", "iam:ListUsers", inventoryIAMEntities)
	registerInventory("aws_iam_group_policy", "iam:ListGroups", inventoryIAMEntities)
}

// inventoryIAMEntities lists users or groups, or the names of their inline
// policies. It reads neither policy documents nor credentials.
func inventoryIAMEntities(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*iamSDKReader)(iam.NewFromConfig(cfg))
	entity, policies := strings.CutSuffix(strings.TrimPrefix(c.Type, "aws_iam_"), "_policy")
	prefix := "arn:" + inventory.AWSPartition(cfg.Region) + ":iam::" + account + ":" + entity
	seen := identitySeen{}
	visit := func(name, path, arn *string) error {
		id := aws.ToString(name)
		if !validIAMPath(aws.ToString(path)) || !identityID("aws_iam_"+entity, id) || aws.ToString(arn) != prefix+*path+id {
			c.Status = inventory.Incomplete
			return nil
		}
		if seen.duplicate(c, id) {
			return nil
		}
		if !policies {
			addObservation(c, account, id, id, account, false, map[string]string{"path": *path})
			return nil
		}
		err := entityPolicies(ctx, client, c, account, entity, id)
		if err != nil {
			c.Status = inventory.Incomplete
			// One unreadable or deleted entity does not hide the others.
			if (awsDenied(err) || iamResourceMissing(err)) && !awsCredentialRefreshFailed(err) {
				return nil
			}
		}
		return err
	}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		if entity == "user" {
			p, err := client.ListUsers(ctx, &iam.ListUsersInput{Marker: token})
			if err != nil {
				return nil, err
			}
			if p.Users == nil {
				return nil, errIdentityMetadata
			}
			for i := range p.Users {
				if err := visit(p.Users[i].UserName, p.Users[i].Path, p.Users[i].Arn); err != nil {
					return nil, err
				}
			}
			return identityMarker(p.Marker, p.IsTruncated)
		}
		p, err := client.ListGroups(ctx, &iam.ListGroupsInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.Groups == nil {
			return nil, errIdentityMetadata
		}
		for i := range p.Groups {
			if err := visit(p.Groups[i].GroupName, p.Groups[i].Path, p.Groups[i].Arn); err != nil {
				return nil, err
			}
		}
		return identityMarker(p.Marker, p.IsTruncated)
	})
}

func entityPolicies(ctx context.Context, client *iamSDKReader, c *inventory.Collection, account, entity, parent string) error {
	seen := identitySeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		var names []string
		var marker *string
		var truncated bool
		if entity == "user" {
			p, err := client.ListUserPolicies(ctx, &iam.ListUserPoliciesInput{UserName: &parent, Marker: token})
			if err != nil {
				return nil, err
			}
			names, marker, truncated = p.PolicyNames, p.Marker, p.IsTruncated
		} else {
			p, err := client.ListGroupPolicies(ctx, &iam.ListGroupPoliciesInput{GroupName: &parent, Marker: token})
			if err != nil {
				return nil, err
			}
			names, marker, truncated = p.PolicyNames, p.Marker, p.IsTruncated
		}
		if names == nil {
			return nil, errIdentityMetadata
		}
		for _, name := range names {
			id := parent + ":" + name
			if !identityID(c.Type, id) {
				c.Status = inventory.Incomplete
				continue
			}
			if seen.duplicate(c, id) {
				continue
			}
			// As for roles, the list does not show which resource manages it.
			c.Resources = append(c.Resources, inventory.Resource{ID: id, Name: name, Ownership: "unknown", Config: map[string]string{entity: parent},
				Links: []inventory.Link{{Type: "aws_iam_" + entity, ID: parent, Region: "global", Relation: entity}}})
		}
		return identityMarker(marker, truncated)
	})
}
