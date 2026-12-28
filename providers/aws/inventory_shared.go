// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ram"
	ramtypes "github.com/aws/aws-sdk-go-v2/service/ram/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

const endpointPrincipalInventory = "aws_vpc_endpoint_service_allowed_principal"

func init() {
	registerInventory(endpointPrincipalInventory, "ec2:DescribeVpcEndpointServiceConfigurations", readEndpointPrincipals)
	registerInventory(ramPrincipal, "ram:GetResourceShares", readShareAssociations)
	registerInventory(ramResource, "ram:GetResourceShares", readShareAssociations)
	registerInventory(transitGatewayPeeringAttachmentResourceType, "ec2:DescribeTransitGatewayPeeringAttachments", readTransitPeerings)
}

// A denied child does not establish absence, or prevent scanning other parents.
func sharedChildError(c *inventory.Collection, err error) error {
	c.Status = inventory.Incomplete
	if awsDenied(err) && !awsCredentialRefreshFailed(err) {
		return nil
	}
	return err
}

func readEndpointPrincipals(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	parents := inventory.Collection{Type: "aws_vpc_endpoint_service", Status: inventory.Complete}
	err := readNetworkVpcEndpointServiceConfigurations(ctx, cfg, account, &parents)
	c.Status = parents.Status
	if err != nil && len(parents.Resources) == 0 {
		return err
	}
	if err != nil {
		c.Status = inventory.Incomplete
		if awsCredentialRefreshFailed(err) {
			return err
		}
	}
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	seen := map[string]bool{}
	for _, parent := range parents.Resources {
		id := parent.ID
		if seen[id] || parent.Config["state"] == "" {
			c.Status = inventory.Incomplete
			continue
		}
		seen[id] = true
		if parent.Config["state"] != string(types.ServiceStateAvailable) {
			continue
		}
		err := inventoryPages(ctx, c, func(token *string) (*string, error) {
			page, err := client.DescribeVpcEndpointServicePermissions(ctx, &ec2.DescribeVpcEndpointServicePermissionsInput{ServiceId: &id, NextToken: token})
			if err != nil {
				return nil, err
			}
			if page.AllowedPrincipals == nil {
				c.Status = inventory.Incomplete
			}
			for _, a := range page.AllowedPrincipals {
				principal := aws.ToString(a.Principal)
				if a.ServiceId != nil && *a.ServiceId != id || principal == "" || a.PrincipalType == "" {
					c.Status = inventory.Incomplete
					continue
				}
				fields := map[string]string{"principal_type": string(a.PrincipalType)}
				if a.PermissionType != "" {
					fields["permission_type"] = string(a.PermissionType)
				}
				if target, e := arn.Parse(principal); e == nil && target.Service == "iam" && networkAccount(target.AccountID) {
					fields["principal_account"] = target.AccountID
				}
				switch a.PrincipalType {
				case types.PrincipalTypeAll, types.PrincipalTypeService, types.PrincipalTypeOrganizationUnit:
					fields["principal_account"] = inventory.NotSet // No single account is named.
				}
				key := fmt.Sprintf("%s/%x", id, sha256.Sum256([]byte(string(a.PermissionType)+"/"+principal)))
				item := networkItem(c, account, key, account, false, fields)
				if item != nil {
					// State records this ID, so it can identify the permission.
					item.Name = aws.ToString(a.ServicePermissionId)
				}
				networkLink(item, "service", parents.Type, id, account)
			}
			return page.NextToken, nil
		})
		if err != nil {
			if err := sharedChildError(c, err); err != nil {
				return err
			}
		}
	}
	return nil
}

func readShareAssociations(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ramSDKReader)(ram.NewFromConfig(cfg))
	typ := ramtypes.ResourceShareAssociationTypeResource
	if c.Type == ramPrincipal {
		typ = ramtypes.ResourceShareAssociationTypePrincipal
	}
	spec, _ := inventory.Lookup(ramShare)
	seen := map[string]bool{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		page, err := client.GetResourceShares(ctx, &ram.GetResourceSharesInput{ResourceOwner: ramtypes.ResourceOwnerSelf, ResourceShareStatus: ramtypes.ResourceShareStatusActive, NextToken: token})
		if err != nil {
			return nil, err
		}
		if page.ResourceShares == nil {
			c.Status = inventory.Incomplete
		}
		for _, share := range page.ResourceShares {
			id := aws.ToString(share.ResourceShareArn)
			scope, err := arn.Parse(id)
			if err != nil || !spec.StateID.MatchString(id) || scope.Partition != inventory.AWSPartition(cfg.Region) ||
				scope.AccountID != account || scope.Region != cfg.Region || aws.ToString(share.OwningAccountId) != account ||
				share.Status != ramtypes.ResourceShareStatusActive || share.FeatureSet == "" || seen[id] {
				c.Status = inventory.Incomplete
				continue
			}
			seen[id] = true
			if share.FeatureSet != ramtypes.ResourceShareFeatureSetStandard {
				continue
			}
			err = inventoryPages(ctx, c, func(next *string) (*string, error) {
				children, err := client.GetResourceShareAssociations(ctx, &ram.GetResourceShareAssociationsInput{ResourceShareArns: []string{id}, AssociationType: typ, AssociationStatus: ramtypes.ResourceShareAssociationStatusAssociated, NextToken: next})
				if err != nil {
					return nil, err
				}
				if children.ResourceShareAssociations == nil {
					c.Status = inventory.Incomplete
				}
				for _, a := range children.ResourceShareAssociations {
					entity := aws.ToString(a.AssociatedEntity)
					if aws.ToString(a.ResourceShareArn) != id || a.AssociationType != typ || a.Status != ramtypes.ResourceShareAssociationStatusAssociated || !safeRAMEntity(typ, entity, account) {
						c.Status = inventory.Incomplete
						continue
					}
					fields := map[string]string{"state": string(a.Status)}
					var link inventory.Link
					if networkAccount(entity) {
						fields["principal_type"] = "account"
						fields["principal_account"] = entity
					} else {
						target, err := arn.Parse(entity)
						if err != nil || target.Partition != scope.Partition || !networkAccount(target.AccountID) || target.Service == "" || target.Resource == "" {
							c.Status = inventory.Incomplete
							continue
						}
						if typ == ramtypes.ResourceShareAssociationTypePrincipal {
							fields["principal_type"], _, _ = strings.Cut(target.Resource, "/")
							fields["principal_account"] = target.AccountID
						} else {
							fields["resource_service"] = target.Service
							if target.Service == "ec2" && target.Region == cfg.Region {
								prefix, key, _ := strings.Cut(target.Resource, "/")
								kind := map[string]string{"subnet": "aws_subnet", "transit-gateway": "aws_ec2_transit_gateway", "prefix-list": "aws_ec2_managed_prefix_list"}[prefix]
								if kind != "" {
									spec, _ := inventory.Lookup(kind)
									if !spec.StateID.MatchString(key) {
										c.Status = inventory.Incomplete
										continue
									}
									link = inventory.Link{Relation: "resource", Type: kind, ID: key, Account: account, Region: cfg.Region}
								}
							}
						}
					}
					item := networkItem(c, account, fmt.Sprintf("%s/%x", id, sha256.Sum256([]byte(entity))), account, false, fields)
					networkLink(item, "share", ramShare, id, account)
					if link.ID != "" {
						item.Links = append(item.Links, link)
					}
				}
				return children.NextToken, nil
			})
			if err != nil {
				if err := sharedChildError(c, err); err != nil {
					return nil, err
				}
			}
		}
		return page.NextToken, nil
	})
}

func readTransitPeerings(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	spec, _ := inventory.Lookup("aws_ec2_transit_gateway")
	valid := func(side *types.PeeringTgwInfo) bool {
		return side != nil && aws.ToString(side.CoreNetworkId) == "" && networkAccount(aws.ToString(side.OwnerId)) &&
			inventory.AWSPartition(aws.ToString(side.Region)) == inventory.AWSPartition(cfg.Region) &&
			spec.StateID.MatchString(aws.ToString(side.TransitGatewayId))
	}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		page, err := client.DescribeTransitGatewayPeeringAttachments(ctx, &ec2.DescribeTransitGatewayPeeringAttachmentsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if page.TransitGatewayPeeringAttachments == nil {
			c.Status = inventory.Incomplete
		}
		for _, a := range page.TransitGatewayPeeringAttachments {
			req, acc := a.RequesterTgwInfo, a.AccepterTgwInfo
			if !valid(req) || !valid(acc) || a.State == "" {
				c.Status = inventory.Incomplete
				continue
			}
			local := *req.OwnerId == account && *req.Region == cfg.Region
			if !local && (*acc.OwnerId != account || *acc.Region != cfg.Region) {
				c.Status = inventory.Incomplete
				continue
			}
			item := networkItem(c, account, aws.ToString(a.TransitGatewayAttachmentId), *req.OwnerId, false, map[string]string{"state": string(a.State)})
			if item == nil {
				continue
			}
			item.VetControllers(ec2TagMap(a.Tags))
			networkActive(item, a.State == types.TransitGatewayAttachmentStateAvailable)
			if !local && item.Ownership == "account" {
				item.Ownership = "unknown"
				item.Evidence = []string{"accepter-side"}
			}
			item.Links = []inventory.Link{{Relation: "requester", Type: "aws_ec2_transit_gateway", ID: *req.TransitGatewayId, Account: *req.OwnerId, Region: *req.Region}, {Relation: "accepter", Type: "aws_ec2_transit_gateway", ID: *acc.TransitGatewayId, Account: *acc.OwnerId, Region: *acc.Region}}
		}
		return page.NextToken, nil
	})
}
