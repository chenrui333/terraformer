// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/ram"
	"github.com/aws/aws-sdk-go-v2/service/ram/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

const (
	ramShare     = "aws_ram_resource_share"
	ramResource  = "aws_ram_resource_association"
	ramPrincipal = "aws_ram_principal_association"
)

type ramGenerator struct{ AWSService }

func (g *ramGenerator) InitResources() error {
	cfg, err := g.generateConfig()
	if err != nil {
		return err
	}
	account, err := g.getAccountNumber(cfg)
	if err != nil {
		return err
	}
	if aws.ToString(account) == "" {
		return errors.New("missing account ID for RAM discovery")
	}
	return g.discover((*ramSDKReader)(ram.NewFromConfig(cfg)), *account)
}

// A nil scope requires all owned shares. Otherwise use the union of selected
// parents and parents implied by the association keys, without emitting siblings.
func (g *ramGenerator) scope(kind string) map[string]bool {
	filterName := normalizeAWSFilterServiceName(kind)
	if !awsWantsTypes(g.Filter, "ram_", filterName) {
		return map[string]bool{}
	}
	ids := awsLookupValues(g.Filter, filterName, "id")
	if kind == ramShare {
		return ids
	}
	parents := awsLookupValues(g.Filter, filterName, "resource_share_arn")
	if ids == nil {
		return parents
	}
	shares := map[string]bool{}
	for id := range ids {
		share, _, ok := strings.Cut(id, ",")
		if ok && (parents == nil || parents[share]) {
			shares[share] = true
		}
	}
	return shares
}

func (g *ramGenerator) discover(svc *ramSDKReader, account string) error {
	parents := g.scope(ramShare)
	children := []struct {
		kind   string
		typ    types.ResourceShareAssociationType
		shares map[string]bool
	}{
		{ramResource, types.ResourceShareAssociationTypeResource, g.scope(ramResource)},
		{ramPrincipal, types.ResourceShareAssociationTypePrincipal, g.scope(ramPrincipal)},
	}
	selected := maps.Clone(parents)
	for _, child := range children {
		if child.shares == nil {
			selected = nil
			break
		}
		if selected != nil {
			maps.Copy(selected, child.shares)
		}
	}
	if selected != nil && len(selected) == 0 {
		return nil
	}
	input := &ram.GetResourceSharesInput{ResourceOwner: types.ResourceOwnerSelf, ResourceShareStatus: types.ResourceShareStatusActive, ResourceShareArns: slices.Sorted(maps.Keys(selected))}
	p := ram.NewGetResourceSharesPaginator(svc, input)
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("GetResourceShares", page.NextToken, false); err != nil {
			return err
		}
		for _, share := range page.ResourceShares {
			id := aws.ToString(share.ResourceShareArn)
			owner, err := arn.Parse(id)
			if err != nil || owner.AccountID != account || owner.Service != "ram" || aws.ToString(share.OwningAccountId) != account || aws.ToString(share.Name) == "" || share.Status != types.ResourceShareStatusActive || share.FeatureSet != types.ResourceShareFeatureSetStandard {
				continue
			}
			if parents == nil || parents[id] {
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource(id, id, ramShare, "aws", []string{"tags.", "allow_external_principals"}))
			}
			for _, child := range children {
				if child.shares != nil && !child.shares[id] {
					continue
				}
				if err := g.associations(svc, id, account, child.kind, child.typ); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (g *ramGenerator) associations(svc *ramSDKReader, share, account, kind string, typ types.ResourceShareAssociationType) error {
	input := &ram.GetResourceShareAssociationsInput{ResourceShareArns: []string{share}, AssociationType: typ, AssociationStatus: types.ResourceShareAssociationStatusAssociated}
	ids := awsLookupValues(g.Filter, normalizeAWSFilterServiceName(kind), "id")
	if len(ids) == 1 {
		for id := range ids {
			_, entity, _ := strings.Cut(id, ",")
			if typ == types.ResourceShareAssociationTypeResource {
				input.ResourceArn = &entity
			} else {
				input.Principal = &entity
			}
		}
	}
	p := ram.NewGetResourceShareAssociationsPaginator(svc, input)
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("GetResourceShareAssociations", page.NextToken, false); err != nil {
			return err
		}
		for _, a := range page.ResourceShareAssociations {
			entity := aws.ToString(a.AssociatedEntity)
			if aws.ToString(a.ResourceShareArn) != share || a.AssociationType != typ || a.Status != types.ResourceShareAssociationStatusAssociated || !safeRAMEntity(typ, entity, account) {
				continue
			}
			id := share + "," + entity
			if ids == nil || ids[id] {
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource(id, id, kind, "aws", nil))
			}
		}
	}
	return nil
}

func safeRAMEntity(typ types.ResourceShareAssociationType, entity, account string) bool {
	// The importer splits on a literal comma. Service principals with source
	// constraints cannot be represented by a principal association alone.
	if entity == account || strings.Contains(entity, ",") {
		return false
	}
	if typ == types.ResourceShareAssociationTypePrincipal && len(entity) == 12 && strings.Trim(entity, "0123456789") == "" {
		return true
	}
	parsed, err := arn.Parse(entity)
	if err != nil {
		return false
	}
	switch typ {
	case types.ResourceShareAssociationTypeResource:
		return parsed.AccountID == account
	case types.ResourceShareAssociationTypePrincipal:
		return parsed.Service == "organizations" && (strings.HasPrefix(parsed.Resource, "organization/") || strings.HasPrefix(parsed.Resource, "ou/")) ||
			parsed.Service == "iam" && (strings.HasPrefix(parsed.Resource, "role/") || strings.HasPrefix(parsed.Resource, "user/"))
	}
	return false
}
