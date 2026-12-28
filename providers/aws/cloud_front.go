// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
	"github.com/chenrui333/terraformer/internal/credentials"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

var cloudFrontAllowEmptyValues = []string{"tags."}

var cloudFrontAnycastName = lazyregexp.New(`^[a-zA-Z0-9_-]{1,64}$`)

type CloudFrontGenerator struct {
	AWSService
}

func (g *CloudFrontGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	return g.loadResources((*cloudfrontSDKReader)(cloudfront.NewFromConfig(config)))
}

func (g *CloudFrontGenerator) selected(resourceType string) bool {
	for _, filter := range g.Filter {
		if strings.HasPrefix(filter.ServiceName, "cloudfront_") {
			return awsHasApplicableFilter(g.Filter, resourceType)
		}
	}
	return true
}

func (g *CloudFrontGenerator) loadResources(svc *cloudfrontSDKReader) error {
	distributions := g.selected("cloudfront_distribution")
	subscriptions := g.selected("cloudfront_monitoring_subscription")
	if distributions || subscriptions {
		if err := g.loadDistributions(svc, distributions, subscriptions); err != nil {
			return err
		}
	}

	for _, loader := range []struct {
		resourceType string
		load         func(*cloudfrontSDKReader) error
	}{
		{"cloudfront_cache_policy", g.loadCachePolicy},
		{"cloudfront_origin_access_control", g.loadOriginAccessControls},
		{"cloudfront_origin_access_identity", g.loadOriginAccessIdentities},
		{"cloudfront_origin_request_policy", g.loadOriginRequestPolicies},
		{"cloudfront_response_headers_policy", g.loadResponseHeadersPolicies},
		{"cloudfront_realtime_log_config", g.loadRealtimeLogConfigs},
		{"cloudfront_function", g.loadFunctions},
		{"cloudfront_public_key", g.loadPublicKeys},
		{"cloudfront_key_group", g.loadKeyGroups},
		{"cloudfront_field_level_encryption_config", g.loadFieldLevelEncryptionConfigs},
		{"cloudfront_field_level_encryption_profile", g.loadFieldLevelEncryptionProfiles},
		{"cloudfront_continuous_deployment_policy", g.loadContinuousDeploymentPolicies},
		{"cloudfront_vpc_origin", g.loadVpcOrigins},
		{"cloudfront_key_value_store", g.loadKeyValueStores},
		{"cloudfront_anycast_ip_list", g.loadAnycastIPLists},
		{"cloudfront_connection_group", g.loadConnectionGroups},
	} {
		if !g.selected(loader.resourceType) {
			continue
		}
		before := len(g.Resources)
		if err := loader.load(svc); err != nil {
			// Never discard an explicitly requested family or accept a partial inventory.
			if loader.resourceType != "cloudfront_cache_policy" && len(g.Resources) == before &&
				g.optionalUnavailable(loader.resourceType, err) {
				continue
			}
			return fmt.Errorf("discovering %s: %w", loader.resourceType, err)
		}
	}
	return nil
}

func (g *CloudFrontGenerator) optionalUnavailable(resourceType string, err error) bool {
	if awsHasTypedFilter(g.Filter, resourceType) {
		return false
	}
	var unsupported *types.UnsupportedOperation
	var missing *types.EntityNotFound
	var denied *types.AccessDenied
	if errors.As(err, &unsupported) || errors.As(err, &missing) || errors.As(err, &denied) && !awsIAMDenied(err) {
		log.Printf("Skipping unavailable optional CloudFront resource type %s", resourceType)
		switch {
		case unsupported != nil:
			g.countUnread(importreport.ReasonUnavailable, resourceType)
		case denied != nil:
			g.countUnread(importreport.ReasonPermission, resourceType)
		}
		return true
	}
	return false
}

func (g *CloudFrontGenerator) loadDistributions(svc *cloudfrontSDKReader, distributions, subscriptions bool) error {
	subscriptionIDs := awsLookupValues(g.Filter, "cloudfront_monitoring_subscription", "id", "distribution_id")
	if subscriptions && subscriptionIDs != nil {
		for id := range subscriptionIDs {
			if err := g.loadMonitoringSubscription(svc, id); err != nil {
				return err
			}
		}
		subscriptions = false
		if !distributions {
			return nil
		}
	}
	seen := awsPageTokens{}
	p := cloudfront.NewListDistributionsPaginator(svc, &cloudfront.ListDistributionsInput{})
	for p.HasMorePages() {
		page, e := p.NextPage(context.TODO())
		if e != nil {
			return e
		}
		if page.DistributionList == nil {
			return errors.New("ListDistributions returned no distribution list")
		}
		if err := seen.check("ListDistributions", page.DistributionList.NextMarker, aws.ToBool(page.DistributionList.IsTruncated)); err != nil {
			return err
		}
		for _, distribution := range page.DistributionList.Items {
			distributionID := StringValue(distribution.Id)
			if distributionID == "" {
				continue
			}
			if distribution.ConnectionMode == types.ConnectionModeTenantOnly {
				g.CountSkipped(importreport.ReasonUnsupported, "aws_cloudfront_distribution", distributionID)
				continue
			}
			if status := StringValue(distribution.Status); status != "Deployed" {
				if subscriptions || awsIDFilterAllows(awsTypedIDFilterValues(g.Filter, "cloudfront_distribution"), distributionID) {
					log.Printf("Skipping CloudFront distribution %s and its monitoring subscription: its status is %s, not Deployed. Rerun after the deployment completes", distributionID, status)
					g.CountSkipped(importreport.ReasonNotReady, "aws_cloudfront_distribution", distributionID)
				}
				continue
			}
			if subscriptions {
				if err := g.loadMonitoringSubscription(svc, distributionID); err != nil {
					return err
				}
			}
			if !distributions {
				continue
			}
			if cloudFrontSendsHeaders(distribution.Origins) {
				if err := g.skipResource(importreport.ReasonCredential, "cloudfront_distribution", distributionID, credentials.For("aws_cloudfront_distribution").Reason()); err != nil {
					return err
				}
				continue
			}
			r := terraformutils.NewResource(
				distributionID,
				distributionID,
				"aws_cloudfront_distribution",
				"aws",
				map[string]string{
					"retain_on_delete":    "false",
					"wait_for_deployment": "true",
				},
				cloudFrontAllowEmptyValues,
				map[string]interface{}{},
			)
			r.IgnoreKeys = append(r.IgnoreKeys, "^active_trusted_signers.(.*)")
			g.Resources = append(g.Resources, r)
		}
	}
	return nil
}

// Origins often authenticate CloudFront by the value of a custom header. AWS
// returns it in plain text, the provider does not mark it sensitive, and a
// configuration without it would remove the header from the origin.
func cloudFrontSendsHeaders(origins *types.Origins) bool {
	return origins != nil && slices.ContainsFunc(origins.Items, func(origin types.Origin) bool {
		return origin.CustomHeaders != nil && slices.ContainsFunc(origin.CustomHeaders.Items, func(header types.OriginCustomHeader) bool {
			return StringValue(header.HeaderValue) != ""
		})
	})
}

func (g *CloudFrontGenerator) loadMonitoringSubscription(svc *cloudfrontSDKReader, distributionID string) error {
	out, err := svc.GetMonitoringSubscription(context.TODO(), &cloudfront.GetMonitoringSubscriptionInput{
		DistributionId: aws.String(distributionID),
	})
	if err != nil {
		var missing *types.NoSuchMonitoringSubscription
		var deleted *types.NoSuchDistribution
		if errors.As(err, &missing) || errors.As(err, &deleted) ||
			g.optionalUnavailable("cloudfront_monitoring_subscription", err) {
			return nil
		}
		return fmt.Errorf("reading CloudFront monitoring subscription for %s: %w", distributionID, err)
	}
	if out.MonitoringSubscription == nil || out.MonitoringSubscription.RealtimeMetricsSubscriptionConfig == nil {
		return nil
	}
	status := string(out.MonitoringSubscription.RealtimeMetricsSubscriptionConfig.RealtimeMetricsSubscriptionStatus)
	if status == "" {
		return nil
	}
	g.Resources = append(g.Resources, terraformutils.NewResource(
		distributionID,
		distributionID,
		"aws_cloudfront_monitoring_subscription",
		"aws",
		map[string]string{
			"distribution_id": distributionID,
		},
		cloudFrontAllowEmptyValues,
		map[string]interface{}{},
	))
	return nil
}

func (g *CloudFrontGenerator) loadCachePolicy(svc *cloudfrontSDKReader) error {
	seen := awsPageTokens{}
	var marker *string
	for {
		out, err := svc.ListCachePolicies(context.TODO(), &cloudfront.ListCachePoliciesInput{
			Marker: marker,
			Type:   types.CachePolicyTypeCustom,
		})
		if err != nil {
			return err
		}
		if out.CachePolicyList == nil {
			return nil
		}
		for _, cachePolicy := range out.CachePolicyList.Items {
			if cachePolicy.Type != types.CachePolicyTypeCustom || cachePolicy.CachePolicy == nil {
				continue
			}
			id := StringValue(cachePolicy.CachePolicy.Id)
			if id == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				id,
				id,
				"aws_cloudfront_cache_policy",
				"aws",
				cloudFrontAllowEmptyValues,
			))
		}
		marker = out.CachePolicyList.NextMarker
		if err := seen.check("ListCachePolicies", marker, false); err != nil {
			return err
		}
		if StringValue(marker) == "" {
			break
		}
	}
	return nil
}

func (g *CloudFrontGenerator) loadOriginAccessControls(svc *cloudfrontSDKReader) error {
	seen := awsPageTokens{}
	var marker *string
	for {
		out, err := svc.ListOriginAccessControls(context.TODO(), &cloudfront.ListOriginAccessControlsInput{Marker: marker})
		if err != nil {
			return err
		}
		if out.OriginAccessControlList == nil {
			return nil
		}
		for _, control := range out.OriginAccessControlList.Items {
			id := StringValue(control.Id)
			if id == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				id,
				id,
				"aws_cloudfront_origin_access_control",
				"aws",
				cloudFrontAllowEmptyValues,
			))
		}
		marker = out.OriginAccessControlList.NextMarker
		if err := seen.check("ListOriginAccessControls", marker, aws.ToBool(out.OriginAccessControlList.IsTruncated)); err != nil {
			return err
		}
		if StringValue(marker) == "" {
			break
		}
	}
	return nil
}

func (g *CloudFrontGenerator) loadOriginAccessIdentities(svc *cloudfrontSDKReader) error {
	seen := awsPageTokens{}
	p := cloudfront.NewListCloudFrontOriginAccessIdentitiesPaginator(svc, &cloudfront.ListCloudFrontOriginAccessIdentitiesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if page.CloudFrontOriginAccessIdentityList == nil {
			continue
		}
		if err := seen.check("ListCloudFrontOriginAccessIdentities", page.CloudFrontOriginAccessIdentityList.NextMarker, aws.ToBool(page.CloudFrontOriginAccessIdentityList.IsTruncated)); err != nil {
			return err
		}
		for _, identity := range page.CloudFrontOriginAccessIdentityList.Items {
			id := StringValue(identity.Id)
			if id == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				id,
				id,
				"aws_cloudfront_origin_access_identity",
				"aws",
				cloudFrontAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *CloudFrontGenerator) loadOriginRequestPolicies(svc *cloudfrontSDKReader) error {
	seen := awsPageTokens{}
	var marker *string
	for {
		out, err := svc.ListOriginRequestPolicies(context.TODO(), &cloudfront.ListOriginRequestPoliciesInput{
			Marker: marker,
			Type:   types.OriginRequestPolicyTypeCustom,
		})
		if err != nil {
			return err
		}
		if out.OriginRequestPolicyList == nil {
			return nil
		}
		for _, policy := range out.OriginRequestPolicyList.Items {
			if policy.Type != types.OriginRequestPolicyTypeCustom || policy.OriginRequestPolicy == nil {
				continue
			}
			id := StringValue(policy.OriginRequestPolicy.Id)
			if id == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				id,
				id,
				"aws_cloudfront_origin_request_policy",
				"aws",
				cloudFrontAllowEmptyValues,
			))
		}
		marker = out.OriginRequestPolicyList.NextMarker
		if err := seen.check("ListOriginRequestPolicies", marker, false); err != nil {
			return err
		}
		if StringValue(marker) == "" {
			break
		}
	}
	return nil
}

func (g *CloudFrontGenerator) loadResponseHeadersPolicies(svc *cloudfrontSDKReader) error {
	seen := awsPageTokens{}
	var marker *string
	for {
		out, err := svc.ListResponseHeadersPolicies(context.TODO(), &cloudfront.ListResponseHeadersPoliciesInput{
			Marker: marker,
			Type:   types.ResponseHeadersPolicyTypeCustom,
		})
		if err != nil {
			return err
		}
		if out.ResponseHeadersPolicyList == nil {
			return nil
		}
		for _, policy := range out.ResponseHeadersPolicyList.Items {
			if policy.Type != types.ResponseHeadersPolicyTypeCustom || policy.ResponseHeadersPolicy == nil {
				continue
			}
			id := StringValue(policy.ResponseHeadersPolicy.Id)
			if id == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				id,
				id,
				"aws_cloudfront_response_headers_policy",
				"aws",
				cloudFrontAllowEmptyValues,
			))
		}
		marker = out.ResponseHeadersPolicyList.NextMarker
		if err := seen.check("ListResponseHeadersPolicies", marker, false); err != nil {
			return err
		}
		if StringValue(marker) == "" {
			break
		}
	}
	return nil
}

func (g *CloudFrontGenerator) loadRealtimeLogConfigs(svc *cloudfrontSDKReader) error {
	seen := awsPageTokens{}
	var marker *string
	for {
		out, err := svc.ListRealtimeLogConfigs(context.TODO(), &cloudfront.ListRealtimeLogConfigsInput{Marker: marker})
		if err != nil {
			return err
		}
		if out.RealtimeLogConfigs == nil {
			return nil
		}
		for _, config := range out.RealtimeLogConfigs.Items {
			arn := StringValue(config.ARN)
			if arn == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				arn,
				cloudFrontResourceName(arn, StringValue(config.Name)),
				"aws_cloudfront_realtime_log_config",
				"aws",
				cloudFrontAllowEmptyValues,
			))
		}
		marker = out.RealtimeLogConfigs.NextMarker
		if err := seen.check("ListRealtimeLogConfigs", marker, aws.ToBool(out.RealtimeLogConfigs.IsTruncated)); err != nil {
			return err
		}
		if StringValue(marker) == "" {
			break
		}
	}
	return nil
}

func (g *CloudFrontGenerator) loadFunctions(svc *cloudfrontSDKReader) error {
	tokens := awsPageTokens{}
	var marker *string
	// Function names are the Terraform import ID, and list results can include multiple
	// stages of the same function. Emit one resource per function name.
	seen := map[string]struct{}{}
	for {
		out, err := svc.ListFunctions(context.TODO(), &cloudfront.ListFunctionsInput{Marker: marker})
		if err != nil {
			return err
		}
		if out.FunctionList == nil {
			return nil
		}
		for _, function := range out.FunctionList.Items {
			name := StringValue(function.Name)
			if name == "" {
				continue
			}
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
			// The provider never reads publish. Without its default in state, the
			// first apply would publish the development stage.
			g.Resources = append(g.Resources, terraformutils.NewResource(
				name,
				name,
				"aws_cloudfront_function",
				"aws",
				map[string]string{"publish": "true"},
				cloudFrontAllowEmptyValues,
				map[string]interface{}{},
			))
		}
		marker = out.FunctionList.NextMarker
		if err := tokens.check("ListFunctions", marker, false); err != nil {
			return err
		}
		if StringValue(marker) == "" {
			break
		}
	}
	return nil
}

func (g *CloudFrontGenerator) loadPublicKeys(svc *cloudfrontSDKReader) error {
	seen := awsPageTokens{}
	p := cloudfront.NewListPublicKeysPaginator(svc, &cloudfront.ListPublicKeysInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if page.PublicKeyList == nil {
			continue
		}
		if err := seen.check("ListPublicKeys", page.PublicKeyList.NextMarker, false); err != nil {
			return err
		}
		for _, publicKey := range page.PublicKeyList.Items {
			id := StringValue(publicKey.Id)
			if id == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				id,
				id,
				"aws_cloudfront_public_key",
				"aws",
				cloudFrontAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *CloudFrontGenerator) loadKeyGroups(svc *cloudfrontSDKReader) error {
	seen := awsPageTokens{}
	var marker *string
	for {
		out, err := svc.ListKeyGroups(context.TODO(), &cloudfront.ListKeyGroupsInput{Marker: marker})
		if err != nil {
			return err
		}
		if out.KeyGroupList == nil {
			return nil
		}
		for _, keyGroup := range out.KeyGroupList.Items {
			if keyGroup.KeyGroup == nil {
				continue
			}
			id := StringValue(keyGroup.KeyGroup.Id)
			if id == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				id,
				id,
				"aws_cloudfront_key_group",
				"aws",
				cloudFrontAllowEmptyValues,
			))
		}
		marker = out.KeyGroupList.NextMarker
		if err := seen.check("ListKeyGroups", marker, false); err != nil {
			return err
		}
		if StringValue(marker) == "" {
			break
		}
	}
	return nil
}

func (g *CloudFrontGenerator) loadFieldLevelEncryptionConfigs(svc *cloudfrontSDKReader) error {
	seen := awsPageTokens{}
	var marker *string
	for {
		out, err := svc.ListFieldLevelEncryptionConfigs(context.TODO(), &cloudfront.ListFieldLevelEncryptionConfigsInput{Marker: marker})
		if err != nil {
			return err
		}
		if out.FieldLevelEncryptionList == nil {
			return nil
		}
		for _, config := range out.FieldLevelEncryptionList.Items {
			id := StringValue(config.Id)
			if id == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				id,
				id,
				"aws_cloudfront_field_level_encryption_config",
				"aws",
				cloudFrontAllowEmptyValues,
			))
		}
		marker = out.FieldLevelEncryptionList.NextMarker
		if err := seen.check("ListFieldLevelEncryptionConfigs", marker, false); err != nil {
			return err
		}
		if StringValue(marker) == "" {
			break
		}
	}
	return nil
}

func (g *CloudFrontGenerator) loadFieldLevelEncryptionProfiles(svc *cloudfrontSDKReader) error {
	seen := awsPageTokens{}
	var marker *string
	for {
		out, err := svc.ListFieldLevelEncryptionProfiles(context.TODO(), &cloudfront.ListFieldLevelEncryptionProfilesInput{Marker: marker})
		if err != nil {
			return err
		}
		if out.FieldLevelEncryptionProfileList == nil {
			return nil
		}
		for _, profile := range out.FieldLevelEncryptionProfileList.Items {
			id := StringValue(profile.Id)
			if id == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				id,
				cloudFrontResourceName(id, StringValue(profile.Name)),
				"aws_cloudfront_field_level_encryption_profile",
				"aws",
				cloudFrontAllowEmptyValues,
			))
		}
		marker = out.FieldLevelEncryptionProfileList.NextMarker
		if err := seen.check("ListFieldLevelEncryptionProfiles", marker, false); err != nil {
			return err
		}
		if StringValue(marker) == "" {
			break
		}
	}
	return nil
}

func (g *CloudFrontGenerator) loadContinuousDeploymentPolicies(svc *cloudfrontSDKReader) error {
	seen := awsPageTokens{}
	var marker *string
	for {
		out, err := svc.ListContinuousDeploymentPolicies(context.TODO(), &cloudfront.ListContinuousDeploymentPoliciesInput{Marker: marker})
		if err != nil {
			return err
		}
		if out.ContinuousDeploymentPolicyList == nil {
			return nil
		}
		for _, policy := range out.ContinuousDeploymentPolicyList.Items {
			if policy.ContinuousDeploymentPolicy == nil {
				continue
			}
			id := StringValue(policy.ContinuousDeploymentPolicy.Id)
			if id == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				id,
				id,
				"aws_cloudfront_continuous_deployment_policy",
				"aws",
				cloudFrontAllowEmptyValues,
			))
		}
		marker = out.ContinuousDeploymentPolicyList.NextMarker
		if err := seen.check("ListContinuousDeploymentPolicies", marker, false); err != nil {
			return err
		}
		if StringValue(marker) == "" {
			break
		}
	}
	return nil
}

func (g *CloudFrontGenerator) loadVpcOrigins(svc *cloudfrontSDKReader) error {
	seen := awsPageTokens{}
	var marker *string
	for {
		out, err := svc.ListVpcOrigins(context.TODO(), &cloudfront.ListVpcOriginsInput{Marker: marker})
		if err != nil {
			return err
		}
		if out.VpcOriginList == nil {
			return nil
		}
		for _, origin := range out.VpcOriginList.Items {
			id := StringValue(origin.Id)
			g.countUnready(StringValue(origin.Status) == "Deployed", "aws_cloudfront_vpc_origin", id, awsStateReason(StringValue(origin.Status)))
			if id == "" || StringValue(origin.Status) != "Deployed" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				id,
				cloudFrontResourceName(id, StringValue(origin.Name)),
				"aws_cloudfront_vpc_origin",
				"aws",
				cloudFrontAllowEmptyValues,
			))
		}
		marker = out.VpcOriginList.NextMarker
		if err := seen.check("ListVpcOrigins", marker, aws.ToBool(out.VpcOriginList.IsTruncated)); err != nil {
			return err
		}
		if StringValue(marker) == "" {
			break
		}
	}
	return nil
}

func (g *CloudFrontGenerator) loadKeyValueStores(svc *cloudfrontSDKReader) error {
	if names := awsLookupValues(g.Filter, "cloudfront_key_value_store", "id", "name"); names != nil {
		for name := range names {
			out, err := svc.DescribeKeyValueStore(context.TODO(), &cloudfront.DescribeKeyValueStoreInput{Name: aws.String(name)})
			if err != nil {
				var missing *types.EntityNotFound
				if errors.As(err, &missing) {
					continue
				}
				return err
			}
			if out.KeyValueStore != nil {
				g.addKeyValueStore(*out.KeyValueStore)
			}
		}
		return nil
	}
	seen := awsPageTokens{}
	p := cloudfront.NewListKeyValueStoresPaginator(svc, &cloudfront.ListKeyValueStoresInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if page.KeyValueStoreList == nil {
			continue
		}
		if err := seen.check("ListKeyValueStores", page.KeyValueStoreList.NextMarker, false); err != nil {
			return err
		}
		for _, store := range page.KeyValueStoreList.Items {
			g.addKeyValueStore(store)
		}
	}
	return nil
}

func (g *CloudFrontGenerator) addKeyValueStore(store types.KeyValueStore) {
	name := StringValue(store.Name)
	g.countUnready(StringValue(store.Status) == "READY", "aws_cloudfront_key_value_store", name, awsStateReason(StringValue(store.Status)))
	if name == "" || StringValue(store.Status) != "READY" {
		return
	}
	// Import seeds the name used by Read, which then returns the store UUID.
	g.addFrameworkResource(name, "aws_cloudfront_key_value_store")
}

func (g *CloudFrontGenerator) loadAnycastIPLists(svc *cloudfrontSDKReader) error {
	ids := awsTypedIDFilterValues(g.Filter, "cloudfront_anycast_ip_list")
	if len(ids) > 0 {
		for id := range ids {
			out, err := svc.GetAnycastIpList(context.TODO(), &cloudfront.GetAnycastIpListInput{Id: aws.String(id)})
			if err != nil {
				var missing *types.EntityNotFound
				if errors.As(err, &missing) {
					continue
				}
				return err
			}
			if list := out.AnycastIpList; list != nil {
				g.addAnycastIPList(types.AnycastIpListSummary{
					Id: list.Id, Name: list.Name, Status: list.Status, IpCount: list.IpCount,
					IpAddressType: list.IpAddressType, IpamConfig: list.IpamConfig,
				})
			}
		}
		return nil
	}

	seen := awsPageTokens{}
	var marker *string
	for {
		out, err := svc.ListAnycastIpLists(context.TODO(), &cloudfront.ListAnycastIpListsInput{Marker: marker})
		if err != nil {
			return err
		}
		page := out.AnycastIpLists
		if page == nil {
			return nil
		}
		for _, list := range page.Items {
			g.addAnycastIPList(list)
		}
		marker = page.NextMarker
		if err := seen.check("ListAnycastIpLists", marker, aws.ToBool(page.IsTruncated)); err != nil {
			return err
		}
		if !awsHasMorePages(marker) {
			return nil
		}
	}
}

func (g *CloudFrontGenerator) addAnycastIPList(list types.AnycastIpListSummary) {
	id, count := StringValue(list.Id), aws.ToInt32(list.IpCount)
	g.countUnready(StringValue(list.Status) == "Deployed", "aws_cloudfront_anycast_ip_list", id, awsStateReason(StringValue(list.Status)))
	// The Terraform resource models only standard IPv4 allocations of 3 or 21 IPs.
	if id == "" || StringValue(list.Status) != "Deployed" || !cloudFrontAnycastName.MatchString(StringValue(list.Name)) ||
		(count != 3 && count != 21) || list.IpamConfig != nil ||
		(list.IpAddressType != "" && list.IpAddressType != types.IpAddressTypeIpv4) {
		return
	}
	g.addFrameworkResource(id, "aws_cloudfront_anycast_ip_list")
}

func (g *CloudFrontGenerator) loadConnectionGroups(svc *cloudfrontSDKReader) error {
	ids := awsTypedIDFilterValues(g.Filter, "cloudfront_connection_group")
	if len(ids) > 0 {
		for id := range ids {
			out, err := svc.GetConnectionGroup(context.TODO(), &cloudfront.GetConnectionGroupInput{Identifier: aws.String(id)})
			if err != nil {
				var missing *types.EntityNotFound
				if errors.As(err, &missing) {
					continue
				}
				return err
			}
			if group := out.ConnectionGroup; group != nil {
				g.addConnectionGroup(types.ConnectionGroupSummary{
					Id: group.Id, Name: group.Name, Status: group.Status, IsDefault: group.IsDefault, ViewerFallback: group.ViewerFallback,
				})
			}
		}
		return nil
	}

	seen := awsPageTokens{}
	p := cloudfront.NewListConnectionGroupsPaginator(svc, &cloudfront.ListConnectionGroupsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListConnectionGroups", page.NextMarker, false); err != nil {
			return err
		}
		for _, group := range page.ConnectionGroups {
			g.addConnectionGroup(group)
		}
	}
	return nil
}

func (g *CloudFrontGenerator) addConnectionGroup(group types.ConnectionGroupSummary) {
	id := StringValue(group.Id)
	g.countUnready(aws.ToBool(group.IsDefault) || StringValue(group.Status) == "Deployed", "aws_cloudfront_connection_group", id, awsStateReason(StringValue(group.Status)))
	// CloudFront owns the default group. Terraform cannot model viewer fallback.
	if id == "" || StringValue(group.Name) == "" || StringValue(group.Status) != "Deployed" ||
		group.IsDefault == nil || *group.IsDefault || group.ViewerFallback != nil {
		return
	}
	g.addFrameworkResource(id, "aws_cloudfront_connection_group")
}

func (g *CloudFrontGenerator) addFrameworkResource(id, resourceType string) {
	r := terraformutils.NewSimpleResource(id, id, resourceType, "aws", cloudFrontAllowEmptyValues)
	// Read preserves prior timeouts. Import seeds null instead of a synthetic
	// empty flatmap object, which would otherwise cause an in-place update.
	r.InstanceState.Meta = map[string]any{tfcompat.MetaKeyImportBeforeRead: true}
	g.Resources = append(g.Resources, r)
}

// AWS provider 6.75 imports wait_for_deployment as null but plans true even
// when omitted. This is a provider-only wait preference, not remote state.
func cloudFrontConnectionGroupDefaults(r *terraformutils.Resource) error {
	state := r.InstanceState
	if r.Item == nil || len(state.TypedAttributes) == 0 {
		return nil
	}
	var attrs map[string]json.RawMessage
	if err := json.Unmarshal(state.TypedAttributes, &attrs); err != nil {
		return err
	}
	const wait = "wait_for_deployment"
	if string(attrs[wait]) != "null" {
		return nil
	}
	attrs[wait] = json.RawMessage("true")
	raw, err := json.Marshal(attrs)
	if err != nil {
		return err
	}
	state.Attributes[wait] = "true"
	state.SetTypedAttributes(raw)
	r.Item[wait] = true
	return nil
}

func (g *CloudFrontGenerator) PostConvertHook() error {
	terraformutils.EscapeResourceLiterals(g.Resources)
	anycast := make(map[string]string)
	for _, r := range g.Resources {
		if r.InstanceInfo.Type == "aws_cloudfront_anycast_ip_list" {
			anycast[cloudFrontResourceID(r)] = cloudFrontReference(r, "id")
		}
	}
	for i, r := range g.Resources {
		switch r.InstanceInfo.Type {
		case "aws_cloudfront_distribution":
			g.linkDistributionReferences(i)
		case "aws_cloudfront_connection_group":
			if err := cloudFrontConnectionGroupDefaults(&g.Resources[i]); err != nil {
				return fmt.Errorf("normalizing CloudFront connection group: %w", err)
			}
		default:
			continue
		}
		if id, ok := r.Item["anycast_ip_list_id"].(string); ok && anycast[id] != "" {
			r.Item["anycast_ip_list_id"] = anycast[id]
		}
	}
	return nil
}

func (g *CloudFrontGenerator) linkDistributionReferences(distributionIndex int) {
	for _, referencedResource := range g.Resources {
		switch referencedResource.InstanceInfo.Type {
		case "aws_cloudfront_cache_policy":
			g.replaceCacheBehaviorID(distributionIndex, "cache_policy_id", referencedResource, "id")
		case "aws_cloudfront_origin_request_policy":
			g.replaceCacheBehaviorID(distributionIndex, "origin_request_policy_id", referencedResource, "id")
		case "aws_cloudfront_response_headers_policy":
			g.replaceCacheBehaviorID(distributionIndex, "response_headers_policy_id", referencedResource, "id")
		case "aws_cloudfront_origin_access_control":
			g.replaceOriginID(distributionIndex, "origin_access_control_id", referencedResource, "id")
		}
	}
}

func (g *CloudFrontGenerator) replaceCacheBehaviorID(distributionIndex int, field string, referencedResource terraformutils.Resource, referencedAttribute string) {
	distribution := g.Resources[distributionIndex]
	refID := cloudFrontResourceID(referencedResource)
	if refID == "" {
		return
	}
	ref := cloudFrontReference(referencedResource, referencedAttribute)

	if defaultCacheBehaviors, ok := distribution.Item["default_cache_behavior"].([]interface{}); ok && len(defaultCacheBehaviors) > 0 {
		if behavior, ok := defaultCacheBehaviors[0].(map[string]interface{}); ok {
			cloudFrontReplaceFieldValue(behavior, field, refID, ref)
		}
	}

	if orderedCacheBehaviors, ok := distribution.Item["ordered_cache_behavior"].([]interface{}); ok {
		for _, orderedCacheBehavior := range orderedCacheBehaviors {
			if behavior, ok := orderedCacheBehavior.(map[string]interface{}); ok {
				cloudFrontReplaceFieldValue(behavior, field, refID, ref)
			}
		}
	}
}

func (g *CloudFrontGenerator) replaceOriginID(distributionIndex int, field string, referencedResource terraformutils.Resource, referencedAttribute string) {
	distribution := g.Resources[distributionIndex]
	refID := cloudFrontResourceID(referencedResource)
	if refID == "" {
		return
	}
	ref := cloudFrontReference(referencedResource, referencedAttribute)

	if origins, ok := distribution.Item["origin"].([]interface{}); ok {
		for _, origin := range origins {
			if originMap, ok := origin.(map[string]interface{}); ok {
				cloudFrontReplaceFieldValue(originMap, field, refID, ref)
			}
		}
	}
}

func cloudFrontReplaceFieldValue(item map[string]interface{}, field string, oldValue string, newValue string) {
	value, ok := item[field].(string)
	if ok && value == oldValue {
		item[field] = newValue
	}
}

func cloudFrontResourceID(resource terraformutils.Resource) string {
	if id := resource.InstanceState.Attributes["id"]; id != "" {
		return id
	}
	return resource.InstanceState.ID
}

func cloudFrontReference(resource terraformutils.Resource, attribute string) string {
	return "$" + "{" + resource.InstanceInfo.Type + "." + resource.ResourceName + "." + attribute + "}"
}

func cloudFrontResourceName(id string, name string) string {
	if name != "" {
		return name
	}
	return id
}
