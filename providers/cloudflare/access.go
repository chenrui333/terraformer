// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	cf "github.com/chenrui333/terraformer/providers/cloudflare/internal/cloudflarev7"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

type AccessGenerator struct {
	CloudflareService
}

type cloudflareAccessShortLivedCertificate struct {
	Aud       string `json:"aud"`
	PublicKey string `json:"public_key"`
}

func cloudflareAccessShortLivedCertificateOptionalError(err error) bool {
	var notFoundErr *cf.NotFoundError
	if errors.As(err, &notFoundErr) {
		return true
	}
	return cloudflareFeatureUnavailable(err)
}

type accessInfrastructureTarget struct {
	ID       string `json:"id,omitempty"`
	Hostname string `json:"hostname,omitempty"`
}

func accessScopeAttributes(scopeType, scopeID string) map[string]string {
	if scopeType == "accounts" {
		return map[string]string{"account_id": scopeID}
	}
	return map[string]string{"zone_id": scopeID}
}

func (g *AccessGenerator) appendAccessApplicationResources(
	applications []cf.AccessApplication,
	rc *cf.ResourceContainer,
	scopeType string,
) {
	for _, app := range applications {
		g.Resources = append(g.Resources, terraformutils.NewResource(
			app.ID,
			cloudflareResourceName(scopeType, rc.Identifier, app.Name, app.ID),
			"cloudflare_zero_trust_access_application",
			"cloudflare",
			accessScopeAttributes(scopeType, rc.Identifier),
			[]string{},
			map[string]interface{}{},
		))
	}
}

func listAccessApplications(ctx context.Context, api *cf.API, rc *cf.ResourceContainer) ([]cf.AccessApplication, error) {
	var allApplications []cf.AccessApplication
	params := cf.ListAccessApplicationsParams{ResultInfo: cf.ResultInfo{Page: 1, PerPage: cloudflarePageSize}}
	for {
		applications, info, err := api.ListAccessApplications(ctx, rc, params)
		if err != nil {
			return nil, err
		}
		allApplications = append(allApplications, applications...)
		if info == nil || !info.HasMorePages() {
			break
		}
		params.ResultInfo = info.Next()
	}
	return allApplications, nil
}

func (g *AccessGenerator) appendAccessGroupResources(
	ctx context.Context,
	api *cf.API,
	rc *cf.ResourceContainer,
	scopeType string,
) error {
	params := cf.ListAccessGroupsParams{ResultInfo: cf.ResultInfo{Page: 1, PerPage: cloudflarePageSize}}
	for {
		groups, info, err := api.ListAccessGroups(ctx, rc, params)
		if err != nil {
			return err
		}
		for _, group := range groups {
			g.Resources = append(g.Resources, terraformutils.NewResource(
				group.ID,
				cloudflareResourceName(scopeType, rc.Identifier, group.Name, group.ID),
				"cloudflare_zero_trust_access_group",
				"cloudflare",
				accessScopeAttributes(scopeType, rc.Identifier),
				[]string{},
				map[string]interface{}{},
			))
		}
		if info == nil || !info.HasMorePages() {
			break
		}
		params.ResultInfo = info.Next()
	}
	return nil
}

func (g *AccessGenerator) appendAccessIdentityProviderResources(
	ctx context.Context,
	api *cf.API,
	rc *cf.ResourceContainer,
	scopeType string,
) error {
	params := cf.ListAccessIdentityProvidersParams{ResultInfo: cf.ResultInfo{Page: 1, PerPage: cloudflarePageSize}}
	for {
		providers, info, err := api.ListAccessIdentityProviders(ctx, rc, params)
		if err != nil {
			return err
		}
		for _, provider := range providers {
			g.Resources = append(g.Resources, terraformutils.NewResource(
				provider.ID,
				cloudflareResourceName(scopeType, rc.Identifier, provider.Name, provider.ID),
				"cloudflare_zero_trust_access_identity_provider",
				"cloudflare",
				accessScopeAttributes(scopeType, rc.Identifier),
				[]string{},
				map[string]interface{}{},
			))
		}
		if info == nil || !info.HasMorePages() {
			break
		}
		params.ResultInfo = info.Next()
	}
	return nil
}

func (g *AccessGenerator) appendAccessMTLSCertificateResources(
	ctx context.Context,
	api *cf.API,
	rc *cf.ResourceContainer,
	scopeType string,
) error {
	params := cf.ListAccessMutualTLSCertificatesParams{ResultInfo: cf.ResultInfo{Page: 1, PerPage: cloudflarePageSize}}
	for {
		certificates, info, err := api.ListAccessMutualTLSCertificates(ctx, rc, params)
		if err != nil {
			return err
		}
		for _, certificate := range certificates {
			if certificate.Certificate == "" {
				certificate, err = api.GetAccessMutualTLSCertificate(ctx, rc, certificate.ID)
				if err != nil {
					return err
				}
			}
			if certificate.Certificate == "" {
				continue
			}
			attributes := accessScopeAttributes(scopeType, rc.Identifier)
			attributes["certificate"] = certificate.Certificate
			g.Resources = append(g.Resources, terraformutils.NewResource(
				certificate.ID,
				cloudflareResourceName(scopeType, rc.Identifier, certificate.Name, certificate.ID),
				"cloudflare_zero_trust_access_mtls_certificate",
				"cloudflare",
				attributes,
				[]string{},
				map[string]interface{}{},
			))
		}
		if info == nil || !info.HasMorePages() {
			break
		}
		params.ResultInfo = info.Next()
	}
	return nil
}

func (g *AccessGenerator) appendAccessServiceTokenResources(ctx context.Context, api *cf.API, rc *cf.ResourceContainer, scopeType string) error {
	serviceTokens, err := listAccessServiceTokens(ctx, api, rc)
	if err != nil {
		return err
	}
	for _, token := range serviceTokens {
		g.Resources = append(g.Resources, terraformutils.NewResource(
			token.ID,
			cloudflareResourceName(scopeType, rc.Identifier, token.Name, token.ID),
			"cloudflare_zero_trust_access_service_token",
			"cloudflare",
			accessScopeAttributes(scopeType, rc.Identifier),
			[]string{},
			map[string]interface{}{},
		))
	}
	return nil
}

func cloudflareAccessShortLivedCertificateResource(
	scopeType string,
	scopeID string,
	appID string,
) (terraformutils.Resource, bool) {
	if scopeID == "" || appID == "" {
		return terraformutils.Resource{}, false
	}
	attributes := accessScopeAttributes(scopeType, scopeID)
	attributes["app_id"] = appID
	resource := terraformutils.NewResource(
		appID,
		cloudflareResourceName(scopeType, scopeID, "short_lived_certificate", appID),
		"cloudflare_zero_trust_access_short_lived_certificate",
		"cloudflare",
		attributes,
		[]string{},
		map[string]interface{}{},
	)
	setCloudflareImportID(&resource, fmt.Sprintf("%s/%s/%s", scopeType, scopeID, appID))
	return resource, true
}

func (g *AccessGenerator) appendAccessShortLivedCertificateResources(
	ctx context.Context,
	api *cf.API,
	rc *cf.ResourceContainer,
	scopeType string,
	applications []cf.AccessApplication,
) error {
	for _, app := range applications {
		// An application has one certificate, whichever scopes list it.
		if app.ID == "" || slices.ContainsFunc(g.Resources, func(r terraformutils.Resource) bool {
			return r.InstanceInfo.Type == "cloudflare_zero_trust_access_short_lived_certificate" && r.InstanceState.ID == app.ID
		}) {
			continue
		}
		if _, err := getAccessShortLivedCertificate(ctx, api, rc, app.ID); err != nil {
			if cloudflareAccessShortLivedCertificateOptionalError(err) {
				log.Printf("Skipping Cloudflare Access short-lived certificate for %s/%s app %s: none configured", scopeType, rc.Identifier, app.ID)
				continue
			}
			return err
		}
		resource, ok := cloudflareAccessShortLivedCertificateResource(scopeType, rc.Identifier, app.ID)
		if ok {
			g.Resources = append(g.Resources, resource)
		}
	}
	return nil
}

func getAccessShortLivedCertificate(ctx context.Context, api *cf.API, rc *cf.ResourceContainer, appID string) (cloudflareAccessShortLivedCertificate, error) {
	//listcheck:allow ResultInfo an application has one certificate
	response, err := api.Raw(
		ctx,
		http.MethodGet,
		fmt.Sprintf("/%s/%s/access/apps/%s/ca", rc.Level, rc.Identifier, appID),
		nil,
		nil,
	)
	if err != nil {
		return cloudflareAccessShortLivedCertificate{}, err
	}
	var certificate cloudflareAccessShortLivedCertificate
	if err := json.Unmarshal(response.Result, &certificate); err != nil {
		return cloudflareAccessShortLivedCertificate{}, err
	}
	return certificate, nil
}

func listAccessServiceTokens(ctx context.Context, api *cf.API, rc *cf.ResourceContainer) ([]cf.AccessServiceToken, error) {
	var serviceTokens []cf.AccessServiceToken
	for page := 1; ; page++ {
		values := url.Values{}
		values.Set("page", strconv.Itoa(page))
		values.Set("per_page", strconv.Itoa(cloudflarePageSize))
		response, err := api.Raw(
			ctx,
			http.MethodGet,
			fmt.Sprintf("/%s/%s/access/service_tokens?%s", rc.Level, rc.Identifier, values.Encode()),
			nil,
			nil,
		)
		if err != nil {
			return nil, err
		}
		var pageTokens []cf.AccessServiceToken
		if err := json.Unmarshal(response.Result, &pageTokens); err != nil {
			return nil, err
		}
		serviceTokens = append(serviceTokens, pageTokens...)
		if response.ResultInfo == nil || !response.ResultInfo.HasMorePages() {
			break
		}
	}
	return serviceTokens, nil
}

func (g *AccessGenerator) appendAccountAccessPolicyResources(ctx context.Context, api *cf.API, accountID string) error {
	params := cf.ListAccessPoliciesParams{ResultInfo: cf.ResultInfo{Page: 1, PerPage: cloudflarePageSize}}
	for {
		policies, info, err := api.ListAccessPolicies(ctx, cf.AccountIdentifier(accountID), params)
		if err != nil {
			return err
		}
		for _, policy := range policies {
			resource := terraformutils.NewResource(
				policy.ID,
				cloudflareResourceName("accounts", accountID, policy.Name, policy.ID),
				"cloudflare_zero_trust_access_policy",
				"cloudflare",
				map[string]string{"account_id": accountID},
				[]string{},
				map[string]interface{}{},
			)
			// A read from a discovery seed turns every unset nested object
			// into an empty one, which then plans an update.
			resource.InstanceState.Meta = map[string]interface{}{
				tfcompat.MetaKeyImportBeforeRead: true,
				"import_id":                      accountID + "/" + policy.ID,
			}
			g.Resources = append(g.Resources, resource)
		}
		if info == nil || !info.HasMorePages() {
			break
		}
		params.ResultInfo = info.Next()
	}
	return nil
}

func (g *AccessGenerator) appendAccountAccessCustomPageResources(ctx context.Context, api *cf.API, accountID string) error {
	pages, err := listAccessCustomPages(ctx, api, cf.AccountIdentifier(accountID))
	if err != nil {
		return err
	}
	for _, page := range pages {
		g.Resources = append(g.Resources, terraformutils.NewResource(
			page.UID,
			cloudflareResourceName("accounts", accountID, page.Name, page.UID),
			"cloudflare_zero_trust_access_custom_page",
			"cloudflare",
			map[string]string{"account_id": accountID, "uid": page.UID},
			[]string{},
			map[string]interface{}{},
		))
	}
	return nil
}

func listAccessCustomPages(ctx context.Context, api *cf.API, rc *cf.ResourceContainer) ([]cf.AccessCustomPage, error) {
	var pages []cf.AccessCustomPage
	page, cursor := 1, ""
	for {
		response, err := api.Raw(
			ctx,
			http.MethodGet,
			fmt.Sprintf("/%s/%s/access/custom_pages?%s", rc.Level, rc.Identifier, cloudflarePaginationQuery(page, cursor)),
			nil,
			nil,
		)
		if err != nil {
			return nil, cloudflareLaterPage(page, cursor, err)
		}
		var pageCustomPages []cf.AccessCustomPage
		if err := json.Unmarshal(response.Result, &pageCustomPages); err != nil {
			return nil, err
		}
		pages = append(pages, pageCustomPages...)
		if !cloudflareAdvancePagination(response.ResultInfo, &page, &cursor) {
			break
		}
	}
	return pages, nil
}

func (g *AccessGenerator) appendAccountAccessTagResources(ctx context.Context, api *cf.API, accountID string) error {
	tags, err := listAccessTags(ctx, api, cf.AccountIdentifier(accountID))
	if err != nil {
		return err
	}
	for _, tag := range tags {
		g.Resources = append(g.Resources, terraformutils.NewResource(
			tag.Name,
			cloudflareResourceName("accounts", accountID, tag.Name),
			"cloudflare_zero_trust_access_tag",
			"cloudflare",
			map[string]string{"account_id": accountID, "name": tag.Name},
			[]string{},
			map[string]interface{}{},
		))
	}
	return nil
}

func listAccessTags(ctx context.Context, api *cf.API, rc *cf.ResourceContainer) ([]cf.AccessTag, error) {
	var tags []cf.AccessTag
	page, cursor := 1, ""
	for {
		response, err := api.Raw(
			ctx,
			http.MethodGet,
			fmt.Sprintf("/%s/%s/access/tags?%s", rc.Level, rc.Identifier, cloudflarePaginationQuery(page, cursor)),
			nil,
			nil,
		)
		if err != nil {
			return nil, cloudflareLaterPage(page, cursor, err)
		}
		var pageTags []cf.AccessTag
		if err := json.Unmarshal(response.Result, &pageTags); err != nil {
			return nil, err
		}
		tags = append(tags, pageTags...)
		if !cloudflareAdvancePagination(response.ResultInfo, &page, &cursor) {
			break
		}
	}
	return tags, nil
}

func (g *AccessGenerator) appendAccountAccessInfrastructureTargetResources(ctx context.Context, api *cf.API, accountID string) error {
	targets, err := listAccessInfrastructureTargets(ctx, api, accountID)
	if err != nil {
		if cloudflareNotFoundError(err) || cloudflareFeatureUnavailable(err) {
			g.skipFeature("Access infrastructure targets", "account "+accountID)
			return nil
		}
		return err
	}
	for _, target := range targets {
		if target.ID == "" {
			continue
		}
		resource := terraformutils.NewResource(
			target.ID,
			cloudflareResourceName("accounts", accountID, target.Hostname, target.ID),
			"cloudflare_zero_trust_access_infrastructure_target",
			"cloudflare",
			map[string]string{"account_id": accountID},
			[]string{},
			map[string]interface{}{},
		)
		setCloudflareImportID(&resource, fmt.Sprintf("%s/%s", accountID, target.ID))
		// A seeded read retains an empty object for the absent IP family.
		// Import keeps it null on IPv4-only and IPv6-only targets.
		resource.InstanceState.Meta[tfcompat.MetaKeyImportBeforeRead] = true
		g.Resources = append(g.Resources, resource)
	}
	return nil
}

func listAccessInfrastructureTargets(ctx context.Context, api *cf.API, accountID string) ([]accessInfrastructureTarget, error) {
	var targets []accessInfrastructureTarget
	page, cursor := 1, ""
	for {
		response, err := api.Raw(
			ctx,
			http.MethodGet,
			fmt.Sprintf("/accounts/%s/infrastructure/targets?%s", accountID, cloudflarePaginationQuery(page, cursor)),
			nil,
			nil,
		)
		if err != nil {
			return nil, cloudflareLaterPage(page, cursor, err)
		}
		var pageTargets []accessInfrastructureTarget
		if err := json.Unmarshal(response.Result, &pageTargets); err != nil {
			return nil, err
		}
		targets = append(targets, pageTargets...)
		if !cloudflareAdvancePagination(response.ResultInfo, &page, &cursor) {
			break
		}
	}
	return targets, nil
}

func (g *AccessGenerator) appendScopedAccessResources(ctx context.Context, api *cf.API, rc *cf.ResourceContainer, scopeType string) error {
	applications, err := listAccessApplications(ctx, api, rc)
	if err != nil {
		return fmt.Errorf("%s/%s: %w", scopeType, rc.Identifier, err)
	}
	g.appendAccessApplicationResources(applications, rc, scopeType)

	for _, f := range []func(context.Context, *cf.API, *cf.ResourceContainer, string) error{
		g.appendAccessGroupResources,
		g.appendAccessIdentityProviderResources,
		g.appendAccessMTLSCertificateResources,
		g.appendAccessServiceTokenResources,
	} {
		if err := f(ctx, api, rc, scopeType); err != nil {
			return fmt.Errorf("%s/%s: %w", scopeType, rc.Identifier, err)
		}
	}
	if err := g.appendAccessShortLivedCertificateResources(ctx, api, rc, scopeType, applications); err != nil {
		return fmt.Errorf("%s/%s: %w", scopeType, rc.Identifier, err)
	}
	return nil
}

func (g *AccessGenerator) InitResources() error {
	ctx := context.Background()
	api, err := g.initializeAPI()
	if err != nil {
		return err
	}

	accountID := g.accountID()
	if accountID != "" {
		account := cf.AccountIdentifier(accountID)
		if err := g.appendScopedAccessResources(ctx, api, account, "accounts"); err != nil {
			return err
		}
		for _, f := range []func(context.Context, *cf.API, string) error{
			g.appendAccountAccessPolicyResources,
			g.appendAccountAccessCustomPageResources,
			g.appendAccountAccessTagResources,
			g.appendAccountAccessInfrastructureTargetResources,
		} {
			if err := f(ctx, api, accountID); err != nil {
				return err
			}
		}
	}

	zones, err := scopedZones(ctx, api, accountID)
	if err != nil {
		return err
	}
	for _, zone := range zones {
		if err := g.appendScopedAccessResources(ctx, api, cf.ZoneIdentifier(zone.ID), "zones"); err != nil {
			return err
		}
	}
	return nil
}

// PostConvertHook restores selectors without arguments. Rules such as
// everyone = {} have no values, so the flatmap conversion drops them and
// leaves a rule that matches nobody.
//
// It first skips applications that provision users over SCIM. Every scheme needs
// a credential, and an update replaces the whole application, so Cloudflare
// would lose it.
func (g *AccessGenerator) PostConvertHook() error {
	if err := g.SkipRefreshed(importreport.ReasonCredential, "cloudflare_zero_trust_access_application",
		"its SCIM credential would be written to configuration and state, or lost in an update",
		terraformutils.HoldsAny("scim_config.authentication.scheme")); err != nil {
		return err
	}
	for _, r := range g.Resources {
		switch r.InstanceInfo.Type {
		case "cloudflare_zero_trust_access_group", "cloudflare_zero_trust_access_policy":
		default:
			continue
		}
		if len(r.InstanceState.TypedAttributes) == 0 {
			continue
		}
		var typed map[string]json.RawMessage
		if err := json.Unmarshal(r.InstanceState.TypedAttributes, &typed); err != nil {
			return fmt.Errorf("decode %s: %w", r.InstanceInfo.Type, err)
		}
		for _, key := range []string{"include", "exclude", "require"} {
			var rules []map[string]interface{}
			if len(typed[key]) == 0 {
				continue
			}
			if err := json.Unmarshal(typed[key], &rules); err != nil {
				return fmt.Errorf("decode %s %s: %w", r.InstanceInfo.Type, key, err)
			}
			if len(rules) == 0 {
				continue
			}
			list := make([]interface{}, len(rules))
			for i, rule := range rules {
				omitNulls(rule)
				list[i] = rule
			}
			r.Item[key] = list
		}
	}
	terraformutils.EscapeResourceLiterals(g.Resources)
	return nil
}

func omitNulls(fields map[string]interface{}) {
	for key, value := range fields {
		if value == nil {
			delete(fields, key)
		} else if nested, ok := value.(map[string]interface{}); ok {
			omitNulls(nested)
		}
	}
}
