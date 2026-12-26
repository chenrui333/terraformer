// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
)

func init() {
	registerInventory("aws_cloudfront_distribution", "cloudfront:ListDistributions", inventoryDistributions)
	registerInventory("aws_cloudfront_origin_access_control", "cloudfront:ListOriginAccessControls", inventoryOriginAccess)
	registerInventory("aws_cloudfront_cache_policy", "cloudfront:ListCachePolicies", inventoryCachePolicies)
}

var errEdgeMetadata = errors.New("missing or inconsistent CloudFront inventory metadata")

// AWS WAF Classic identifies a web ACL by UUID, and AWS WAF by ARN.
var (
	classicWebACL = lazyregexp.New(`^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	webACLPath    = lazyregexp.New(`^global/webacl/([A-Za-z0-9_-]{1,128})/[A-Za-z0-9-]+$`)
)

// CloudFront omits Items from an empty list, so only the count tells that
// list from an incomplete response.
func edgeItems(items int, quantity *int32) bool {
	return quantity != nil && int(*quantity) == items
}

func edgeFields(config map[string]string, field, value string) {
	inventory.SetOptional(config, field, value, false)
}

// The listing also returns origin custom header values, comments, aliases and
// trusted signers. Copy named settings only, never a nested object.
func inventoryDistributions(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*cloudfrontSDKReader)(cloudfront.NewFromConfig(cfg))
	partition := inventory.AWSPartition(cfg.Region)
	seen := identitySeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		out, err := client.ListDistributions(ctx, &cloudfront.ListDistributionsInput{Marker: token})
		if err != nil {
			return nil, err
		}
		list := out.DistributionList
		// This count describes the account, so it need not match one page.
		if list == nil || list.IsTruncated == nil || len(list.Items) == 0 && !edgeItems(0, list.Quantity) {
			return nil, errEdgeMetadata
		}
		for i := range list.Items {
			d := &list.Items[i]
			if d.ConnectionMode == types.ConnectionModeTenantOnly {
				continue // The provider has a separate type for these.
			}
			id := aws.ToString(d.Id)
			ref, err := arn.Parse(aws.ToString(d.ARN))
			if err != nil || ref.Partition != partition || ref.Service != "cloudfront" || ref.Region != "" || ref.Resource != "distribution/"+id || !identityID(c.Type, id) {
				c.Status = inventory.Incomplete
				continue
			}
			if seen.duplicate(c, id) {
				continue
			}
			config := map[string]string{}
			r := addObservation(c, account, id, "", ref.AccountID, false, config)
			if r == nil {
				continue
			}
			edgeFields(config, "status", aws.ToString(d.Status))
			edgeFields(config, "price_class", string(d.PriceClass))
			edgeFields(config, "http_version", string(d.HttpVersion))
			dataBool(config, "enabled", d.Enabled)
			dataBool(config, "is_ipv6_enabled", d.IsIPV6Enabled)
			dataBool(config, "staging", d.Staging)
			if acl := aws.ToString(d.WebACLId); !classicWebACL.MatchString(acl) {
				name, ok := webACLName(acl, partition)
				if !ok {
					c.Status = inventory.Incomplete
				}
				// CloudFront returns an empty ID if there is no web ACL.
				inventory.SetOptional(config, "web_acl_name", name, d.WebACLId != nil && acl == "")
			}
			if !distributionLinks(r, d, partition) {
				c.Status = inventory.Incomplete
			}
		}
		return identityMarker(list.NextMarker, *list.IsTruncated)
	})
}

// webACLName returns the part of a web ACL ARN that can agree across accounts.
// Inventory does not observe web ACLs, so a link could never be resolved.
func webACLName(id, partition string) (string, bool) {
	if id == "" {
		return "", true
	}
	ref, err := arn.Parse(id)
	match := webACLPath.FindStringSubmatch(ref.Resource)
	if err != nil || ref.Partition != partition || ref.Service != "wafv2" || inventory.AWSPartition(ref.Region) != partition ||
		!accountNumber.MatchString(ref.AccountID) || match == nil {
		return "", false
	}
	return match[1], true
}

// distributionLinks reports whether the response accounts for every reference.
func distributionLinks(r *inventory.Resource, d *types.DistributionSummary, partition string) bool {
	complete := true
	link := func(relation, kind string, id *string) {
		switch {
		case aws.ToString(id) == "":
		case identityID(kind, *id):
			r.Links = append(r.Links, inventory.Link{Relation: relation, Type: kind, ID: *id, Region: "global"})
		default:
			complete = false
		}
	}
	if d.Origins == nil || len(d.Origins.Items) == 0 || !edgeItems(len(d.Origins.Items), d.Origins.Quantity) {
		complete = false
	} else {
		for i := range d.Origins.Items {
			link("origin_access_control", "aws_cloudfront_origin_access_control", d.Origins.Items[i].OriginAccessControlId)
		}
	}
	if d.DefaultCacheBehavior == nil || d.CacheBehaviors == nil || !edgeItems(len(d.CacheBehaviors.Items), d.CacheBehaviors.Quantity) {
		complete = false
	} else {
		link("cache_policy", "aws_cloudfront_cache_policy", d.DefaultCacheBehavior.CachePolicyId)
		for i := range d.CacheBehaviors.Items {
			link("cache_policy", "aws_cloudfront_cache_policy", d.CacheBehaviors.Items[i].CachePolicyId)
		}
	}
	if d.ViewerCertificate == nil {
		return false
	}
	if id := aws.ToString(d.ViewerCertificate.ACMCertificateArn); id != "" {
		ref, err := arn.Parse(id)
		if err != nil || !identityID("aws_acm_certificate", id) || ref.Partition != partition || inventory.AWSPartition(ref.Region) != partition {
			return false
		}
		r.Links = append(r.Links, inventory.Link{Relation: "viewer_certificate", Type: "aws_acm_certificate", ID: id, Account: ref.AccountID, Region: ref.Region})
	}
	return complete
}

func inventoryOriginAccess(ctx context.Context, cfg aws.Config, _ string, c *inventory.Collection) error {
	client := (*cloudfrontSDKReader)(cloudfront.NewFromConfig(cfg))
	seen := identitySeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		out, err := client.ListOriginAccessControls(ctx, &cloudfront.ListOriginAccessControlsInput{Marker: token})
		if err != nil {
			return nil, err
		}
		list := out.OriginAccessControlList
		if list == nil || list.IsTruncated == nil {
			return nil, errEdgeMetadata
		}
		if !edgeItems(len(list.Items), list.Quantity) {
			c.Status = inventory.Incomplete
		}
		for i := range list.Items {
			control := &list.Items[i]
			id := aws.ToString(control.Id)
			if !identityID(c.Type, id) {
				c.Status = inventory.Incomplete
				continue
			}
			if seen.duplicate(c, id) {
				continue
			}
			config := map[string]string{}
			edgeFields(config, "origin_access_control_origin_type", string(control.OriginAccessControlOriginType))
			edgeFields(config, "signing_behavior", string(control.SigningBehavior))
			edgeFields(config, "signing_protocol", string(control.SigningProtocol))
			// The response has no ARN or owner.
			c.Resources = append(c.Resources, inventory.Resource{ID: id, Name: aws.ToString(control.Name), Ownership: "unknown", Evidence: []string{"owner-unverified"}, Config: config})
		}
		return identityMarker(list.NextMarker, *list.IsTruncated)
	})
}

// Include AWS-managed policies as external: distributions commonly use them,
// and their links could not be resolved from custom policies alone.
func inventoryCachePolicies(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*cloudfrontSDKReader)(cloudfront.NewFromConfig(cfg))
	seen := identitySeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		out, err := client.ListCachePolicies(ctx, &cloudfront.ListCachePoliciesInput{Marker: token})
		if err != nil {
			return nil, err
		}
		list := out.CachePolicyList
		if list == nil {
			return nil, errEdgeMetadata
		}
		if !edgeItems(len(list.Items), list.Quantity) {
			c.Status = inventory.Incomplete
		}
		for i := range list.Items {
			policy, kind := list.Items[i].CachePolicy, list.Items[i].Type
			if policy == nil || policy.CachePolicyConfig == nil || !identityID(c.Type, aws.ToString(policy.Id)) || kind != types.CachePolicyTypeManaged && kind != types.CachePolicyTypeCustom {
				c.Status = inventory.Incomplete
				continue
			}
			if seen.duplicate(c, *policy.Id) {
				continue
			}
			// CloudFront defines a custom policy as created in this account.
			config := map[string]string{}
			addObservation(c, account, *policy.Id, aws.ToString(policy.CachePolicyConfig.Name), account, kind == types.CachePolicyTypeManaged, config)
			cachePolicyFields(config, policy.CachePolicyConfig)
		}
		return list.NextMarker, nil
	})
}

// Record how the cache key is chosen, not the header, cookie or query names.
func cachePolicyFields(config map[string]string, policy *types.CachePolicyConfig) {
	// An omitted TTL has a default that depends on the other TTLs.
	dataInt(config, "min_ttl", policy.MinTTL, false)
	dataInt(config, "default_ttl", policy.DefaultTTL, false)
	dataInt(config, "max_ttl", policy.MaxTTL, false)
	key := policy.ParametersInCacheKeyAndForwardedToOrigin
	if key == nil {
		return
	}
	dataBool(config, "enable_accept_encoding_gzip", key.EnableAcceptEncodingGzip)
	dataBool(config, "enable_accept_encoding_brotli", key.EnableAcceptEncodingBrotli)
	if key.CookiesConfig != nil {
		edgeFields(config, "cookie_behavior", string(key.CookiesConfig.CookieBehavior))
	}
	if key.HeadersConfig != nil {
		edgeFields(config, "header_behavior", string(key.HeadersConfig.HeaderBehavior))
	}
	if key.QueryStringsConfig != nil {
		edgeFields(config, "query_string_behavior", string(key.QueryStringsConfig.QueryStringBehavior))
	}
}
