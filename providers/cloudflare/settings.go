// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/internal/parallel"
	cf "github.com/chenrui333/terraformer/providers/cloudflare/internal/cloudflarev7"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

type SettingsGenerator struct {
	CloudflareService
}

type cloudflareAccountDNSInternalView struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Zones []string `json:"zones"`
}

type cloudflareDNSFirewall struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type cloudflareDNSZoneTransferACL struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type cloudflareDNSZoneTransferPeer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type cloudflareDNSZoneTransferConfig struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Peers []string `json:"peers"`
}

type cloudflareEnabledSetting struct {
	Enabled bool `json:"enabled"`
}

type cloudflareValueSetting struct {
	Value string `json:"value"`
}

type cloudflareManagedTransformsSetting struct {
	ManagedRequestHeaders  []cloudflareManagedTransformHeader `json:"managed_request_headers"`
	ManagedResponseHeaders []cloudflareManagedTransformHeader `json:"managed_response_headers"`
}

type cloudflareManagedTransformHeader struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

type cloudflareZoneDNSSECSetting struct {
	Status            string `json:"status"`
	DNSSECMultiSigner *bool  `json:"dnssec_multi_signer"`
	DNSSECPresigned   *bool  `json:"dnssec_presigned"`
	DNSSECUseNsec3    *bool  `json:"dnssec_use_nsec3"`
}

type cloudflareZoneSetting struct {
	ID         string          `json:"id"`
	Editable   bool            `json:"editable"`
	ModifiedOn string          `json:"modified_on"`
	Value      json.RawMessage `json:"value"`
}

var cloudflareZoneDNSSECComputedKeys = []string{
	"^algorithm$",
	"^digest$",
	"^digest_algorithm$",
	"^digest_type$",
	"^ds$",
	"^flags$",
	"^key_tag$",
	"^key_type$",
	"^modified_on$",
	"^public_key$",
}

var cloudflareZoneSettingImportAllowlist = map[string]struct{}{
	"always_online":       {},
	"always_use_https":    {},
	"brotli":              {},
	"browser_check":       {},
	"cache_level":         {},
	"email_obfuscation":   {},
	"hotlink_protection":  {},
	"ip_geolocation":      {},
	"min_tls_version":     {},
	"rocket_loader":       {},
	"security_level":      {},
	"server_side_exclude": {},
	"tls_1_3":             {},
	"websockets":          {},
}

var cloudflareZoneSettingIgnoredKeys = []string{
	"^id$",
	"^editable$",
	"^enabled$",
	"^modified_on$",
	"^time_remaining$",
	"^value$",
}

func (g *SettingsGenerator) InitResources() error {
	ctx := g.context()
	api, err := g.initializeAPI()
	if err != nil {
		return err
	}

	accountID := g.accountID()
	if accountID != "" {
		if err := g.appendAccountSettingsResources(ctx, api, accountID); err != nil {
			return err
		}
	}

	zones, err := scopedZones(ctx, api, accountID)
	if err != nil {
		return err
	}
	return g.appendZones(ctx, api, zones)
}

// parallelZones shortens an import that stays below Cloudflare's limit. Every
// zone needs 33 requests, so more than 36 zones take the time that the limit
// takes, whatever this number is.
const parallelZones = 4

// appendZones keeps the order of the zones.
func (g *SettingsGenerator) appendZones(ctx context.Context, api *cf.API, zones []cf.Zone) error {
	found, err := parallel.Each(ctx, parallelZones, zones, func(ctx context.Context, zone cf.Zone) ([]terraformutils.Resource, error) {
		one := *g
		one.Resources = nil
		err := one.appendZoneSettingsResources(ctx, api, zone)
		return one.Resources, err
	})
	if err != nil {
		return err
	}
	for _, resources := range found {
		g.Resources = append(g.Resources, resources...)
	}
	return nil
}

func (g *SettingsGenerator) appendAccountSettingsResources(ctx context.Context, api *cf.API, accountID string) error {
	for _, setting := range []struct {
		resourceType string
		load         func(context.Context, *cf.API, string) error
	}{
		{"cloudflare_account_dns_settings_internal_view", g.appendAccountDNSInternalViewResources},
		{"cloudflare_dns_firewall", g.appendDNSFirewallResources},
		{"cloudflare_dns_zone_transfers_acl", g.appendDNSZoneTransferACLResources},
		{"cloudflare_dns_zone_transfers_peer", g.appendDNSZoneTransferPeerResources},
	} {
		if err := g.skipSetting(setting.resourceType, setting.load(ctx, api, accountID)); err != nil {
			return err
		}
	}
	return nil
}

func (g *SettingsGenerator) appendZoneSettingsResources(ctx context.Context, api *cf.API, zone cf.Zone) error {
	for _, setting := range []struct {
		resourceType string
		load         func(context.Context, *cf.API, cf.Zone) error
	}{
		{"cloudflare_argo_smart_routing", g.appendArgoSmartRoutingResource},
		{"cloudflare_argo_tiered_caching", g.appendArgoTieredCachingResource},
		{"cloudflare_authenticated_origin_pulls_settings", g.appendAuthenticatedOriginPullsSettingsResource},
		{"cloudflare_custom_hostname_fallback_origin", g.appendCustomHostnameFallbackOriginResource},
		{"cloudflare_leaked_credential_check", g.appendLeakedCredentialCheckResource},
		{"cloudflare_logpull_retention", g.appendLogpullRetentionResource},
		{"cloudflare_managed_transforms", g.appendManagedTransformsResource},
		{"cloudflare_regional_tiered_cache", g.appendRegionalTieredCacheResource},
		{"cloudflare_tiered_cache", g.appendTieredCacheResource},
		{"cloudflare_total_tls", g.appendTotalTLSResource},
		{"cloudflare_universal_ssl_setting", g.appendUniversalSSLSettingResource},
		{"cloudflare_url_normalization_settings", g.appendURLNormalizationSettingsResource},
		{"cloudflare_waiting_room_settings", g.appendWaitingRoomSettingsResource},
		{"cloudflare_zone_cache_reserve", g.appendZoneCacheReserveResource},
		{"cloudflare_zone_cache_variants", g.appendZoneCacheVariantsResource},
		{"cloudflare_zone_dnssec", g.appendZoneDNSSECResource},
		{"cloudflare_zone_setting", g.appendZoneSettingResources},
		{"cloudflare_zone_hold", g.appendZoneHoldResource},
		{"cloudflare_dns_zone_transfers_incoming", g.appendDNSZoneTransfersIncomingResource},
		{"cloudflare_dns_zone_transfers_outgoing", g.appendDNSZoneTransfersOutgoingResource},
	} {
		if err := g.skipSetting(setting.resourceType, setting.load(ctx, api, zone)); err != nil {
			return err
		}
	}
	return nil
}

// skipSetting accepts a setting that does not exist, and reports one that the
// plan does not include. Any other failure says nothing about the setting.
func (g *SettingsGenerator) skipSetting(resourceType string, err error) error {
	if err == nil || !cloudflareOptionalSettingsMissing(err) {
		return err
	}
	if !cloudflareNotFoundError(err) {
		g.CountUnread(importreport.ReasonUnavailable, resourceType)
	}
	return nil
}

func (g *SettingsGenerator) appendAccountDNSInternalViewResources(ctx context.Context, api *cf.API, accountID string) error {
	views, err := cloudflareListPaginated[cloudflareAccountDNSInternalView](ctx, api, fmt.Sprintf("/accounts/%s/dns_settings/views", accountID))
	if err != nil {
		return fmt.Errorf("list account DNS internal views for account %q: %w", accountID, err)
	}
	for _, view := range views {
		if view.ID == "" {
			continue
		}
		resource := terraformutils.NewResource(
			view.ID,
			cloudflareResourceName(accountID, "internal_view", view.Name, view.ID),
			"cloudflare_account_dns_settings_internal_view",
			"cloudflare",
			map[string]string{"account_id": accountID},
			[]string{},
			map[string]interface{}{},
		)
		setCloudflareImportID(&resource, accountID+"/"+view.ID)
		g.Resources = append(g.Resources, resource)
	}
	return nil
}

func (g *SettingsGenerator) appendDNSFirewallResources(ctx context.Context, api *cf.API, accountID string) error {
	clusters, err := cloudflareListPaginated[cloudflareDNSFirewall](ctx, api, fmt.Sprintf("/accounts/%s/dns_firewall", accountID))
	if err != nil {
		return fmt.Errorf("list DNS firewall clusters for account %q: %w", accountID, err)
	}
	for _, cluster := range clusters {
		if cluster.ID == "" {
			continue
		}
		resource := terraformutils.NewResource(
			cluster.ID,
			cloudflareResourceName(accountID, "dns_firewall", cluster.Name, cluster.ID),
			"cloudflare_dns_firewall",
			"cloudflare",
			map[string]string{"account_id": accountID},
			[]string{},
			map[string]interface{}{},
		)
		setCloudflareImportID(&resource, accountID+"/"+cluster.ID)
		g.Resources = append(g.Resources, resource)
	}
	return nil
}

func (g *SettingsGenerator) appendDNSZoneTransferACLResources(ctx context.Context, api *cf.API, accountID string) error {
	acls, err := cloudflareListPaginated[cloudflareDNSZoneTransferACL](ctx, api, fmt.Sprintf("/accounts/%s/secondary_dns/acls", accountID))
	if err != nil {
		return fmt.Errorf("list secondary DNS ACLs for account %q: %w", accountID, err)
	}
	for _, acl := range acls {
		if acl.ID == "" {
			continue
		}
		resource := terraformutils.NewResource(
			acl.ID,
			cloudflareResourceName(accountID, "dns_zone_transfers_acl", acl.Name, acl.ID),
			"cloudflare_dns_zone_transfers_acl",
			"cloudflare",
			map[string]string{"account_id": accountID},
			[]string{},
			map[string]interface{}{},
		)
		setCloudflareImportID(&resource, accountID+"/"+acl.ID)
		g.Resources = append(g.Resources, resource)
	}
	return nil
}

func (g *SettingsGenerator) appendDNSZoneTransferPeerResources(ctx context.Context, api *cf.API, accountID string) error {
	peers, err := cloudflareListPaginated[cloudflareDNSZoneTransferPeer](ctx, api, fmt.Sprintf("/accounts/%s/secondary_dns/peers", accountID))
	if err != nil {
		return fmt.Errorf("list secondary DNS peers for account %q: %w", accountID, err)
	}
	for _, peer := range peers {
		if peer.ID == "" {
			continue
		}
		resource := terraformutils.NewResource(
			peer.ID,
			cloudflareResourceName(accountID, "dns_zone_transfers_peer", peer.Name, peer.ID),
			"cloudflare_dns_zone_transfers_peer",
			"cloudflare",
			map[string]string{"account_id": accountID},
			[]string{},
			map[string]interface{}{},
		)
		setCloudflareImportID(&resource, accountID+"/"+peer.ID)
		g.Resources = append(g.Resources, resource)
	}
	return nil
}

func (g *SettingsGenerator) appendArgoSmartRoutingResource(ctx context.Context, api *cf.API, zone cf.Zone) error {
	setting, err := api.ArgoSmartRouting(ctx, zone.ID)
	if err != nil {
		return fmt.Errorf("get Argo Smart Routing setting for zone %q: %w", zone.ID, err)
	}
	if !cloudflareSettingIsOn(setting.Value) {
		return nil
	}
	g.appendZoneSingletonSettingResource(zone, "cloudflare_argo_smart_routing", "argo_smart_routing")
	return nil
}

func (g *SettingsGenerator) appendArgoTieredCachingResource(ctx context.Context, api *cf.API, zone cf.Zone) error {
	setting, err := api.ArgoTieredCaching(ctx, zone.ID)
	if err != nil {
		return fmt.Errorf("get Argo Tiered Caching setting for zone %q: %w", zone.ID, err)
	}
	if !cloudflareSettingIsOn(setting.Value) {
		return nil
	}
	g.appendZoneSingletonSettingResource(zone, "cloudflare_argo_tiered_caching", "argo_tiered_caching")
	return nil
}

func (g *SettingsGenerator) appendAuthenticatedOriginPullsSettingsResource(ctx context.Context, api *cf.API, zone cf.Zone) error {
	setting, err := api.GetPerZoneAuthenticatedOriginPullsStatus(ctx, zone.ID)
	if err != nil {
		return fmt.Errorf("get Authenticated Origin Pulls setting for zone %q: %w", zone.ID, err)
	}
	if !setting.Enabled {
		return nil
	}
	g.appendZoneSingletonSettingResource(zone, "cloudflare_authenticated_origin_pulls_settings", "authenticated_origin_pulls_settings")
	return nil
}

func (g *SettingsGenerator) appendCustomHostnameFallbackOriginResource(ctx context.Context, api *cf.API, zone cf.Zone) error {
	setting, err := api.CustomHostnameFallbackOrigin(ctx, zone.ID)
	if err != nil {
		return fmt.Errorf("get custom hostname fallback origin for zone %q: %w", zone.ID, err)
	}
	if setting.Origin == "" {
		return nil
	}
	g.appendZoneSingletonSettingResource(zone, "cloudflare_custom_hostname_fallback_origin", "custom_hostname_fallback_origin")
	return nil
}

func (g *SettingsGenerator) appendLeakedCredentialCheckResource(ctx context.Context, api *cf.API, zone cf.Zone) error {
	setting := cloudflareEnabledSetting{}
	if err := cloudflareReadRawSetting(ctx, api, fmt.Sprintf("/zones/%s/leaked-credential-checks", zone.ID), &setting); err != nil {
		return fmt.Errorf("get leaked credential check setting for zone %q: %w", zone.ID, err)
	}
	if !setting.Enabled {
		return nil
	}
	g.appendLeakedCredentialCheckZoneResource(zone)
	return nil
}

func (g *SettingsGenerator) appendLeakedCredentialCheckZoneResource(zone cf.Zone) {
	resource := cloudflareZoneSingletonSettingResourceWithAttributes(
		zone,
		"cloudflare_leaked_credential_check",
		"leaked_credential_check",
		map[string]string{"enabled": "true"},
	)
	resource.InstanceState.Meta[tfcompat.MetaKeyPreserveIDAfterRefresh] = true
	g.Resources = append(g.Resources, resource)
}

func (g *SettingsGenerator) appendLogpullRetentionResource(ctx context.Context, api *cf.API, zone cf.Zone) error {
	setting, err := api.GetLogpullRetentionFlag(ctx, zone.ID)
	if err != nil {
		return fmt.Errorf("get Logpull retention setting for zone %q: %w", zone.ID, err)
	}
	if setting == nil || !setting.Flag {
		return nil
	}
	g.appendZoneSingletonSettingResource(zone, "cloudflare_logpull_retention", "logpull_retention")
	return nil
}

func (g *SettingsGenerator) appendManagedTransformsResource(ctx context.Context, api *cf.API, zone cf.Zone) error {
	setting := cloudflareManagedTransformsSetting{}
	if err := cloudflareReadRawSetting(ctx, api, fmt.Sprintf("/zones/%s/managed_headers", zone.ID), &setting); err != nil {
		return fmt.Errorf("get Managed Transforms setting for zone %q: %w", zone.ID, err)
	}
	if !cloudflareManagedTransformsConfigured(setting) {
		return nil
	}
	attributes, additionalFields := cloudflareManagedTransformsState(setting)
	g.appendZoneSingletonSettingResourceWithAttributesAndAdditionalFields(
		zone,
		"cloudflare_managed_transforms",
		"managed_transforms",
		attributes,
		additionalFields,
	)
	return nil
}

func (g *SettingsGenerator) appendRegionalTieredCacheResource(ctx context.Context, api *cf.API, zone cf.Zone) error {
	setting, err := api.GetRegionalTieredCache(ctx, cf.ZoneIdentifier(zone.ID), cf.GetRegionalTieredCacheParams{})
	if err != nil {
		return fmt.Errorf("get Regional Tiered Cache setting for zone %q: %w", zone.ID, err)
	}
	if !cloudflareSettingIsOn(setting.Value) {
		return nil
	}
	g.appendZoneSingletonSettingResource(zone, "cloudflare_regional_tiered_cache", "regional_tiered_cache")
	return nil
}

func (g *SettingsGenerator) appendTieredCacheResource(ctx context.Context, api *cf.API, zone cf.Zone) error {
	setting := cloudflareValueSetting{}
	if err := cloudflareReadRawSetting(ctx, api, fmt.Sprintf("/zones/%s/cache/tiered_cache_smart_topology_enable", zone.ID), &setting); err != nil {
		return fmt.Errorf("get Smart Tiered Cache setting for zone %q: %w", zone.ID, err)
	}
	if !cloudflareSettingIsOn(setting.Value) {
		return nil
	}
	g.appendZoneSingletonSettingResource(zone, "cloudflare_tiered_cache", "tiered_cache")
	return nil
}

func (g *SettingsGenerator) appendTotalTLSResource(ctx context.Context, api *cf.API, zone cf.Zone) error {
	setting := cloudflareEnabledSetting{}
	if err := cloudflareReadRawSetting(ctx, api, fmt.Sprintf("/zones/%s/acm/total_tls", zone.ID), &setting); err != nil {
		return fmt.Errorf("get Total TLS setting for zone %q: %w", zone.ID, err)
	}
	if !setting.Enabled {
		return nil
	}
	g.appendZoneSingletonSettingResource(zone, "cloudflare_total_tls", "total_tls")
	return nil
}

func (g *SettingsGenerator) appendUniversalSSLSettingResource(ctx context.Context, api *cf.API, zone cf.Zone) error {
	setting, err := api.UniversalSSLSettingDetails(ctx, zone.ID)
	if err != nil {
		return fmt.Errorf("get Universal SSL setting for zone %q: %w", zone.ID, err)
	}
	if !cloudflareUniversalSSLSettingShouldImport(setting) {
		return nil
	}
	g.appendZoneSingletonSettingResource(zone, "cloudflare_universal_ssl_setting", "universal_ssl_setting")
	return nil
}

func (g *SettingsGenerator) appendURLNormalizationSettingsResource(ctx context.Context, api *cf.API, zone cf.Zone) error {
	setting, err := api.URLNormalizationSettings(ctx, cf.ZoneIdentifier(zone.ID))
	if err != nil {
		return fmt.Errorf("get URL Normalization setting for zone %q: %w", zone.ID, err)
	}
	if !cloudflareURLNormalizationSettingsShouldImport(setting) {
		return nil
	}
	g.appendZoneSingletonSettingResource(zone, "cloudflare_url_normalization_settings", "url_normalization_settings")
	return nil
}

func (g *SettingsGenerator) appendWaitingRoomSettingsResource(ctx context.Context, api *cf.API, zone cf.Zone) error {
	setting, err := api.GetWaitingRoomSettings(ctx, cf.ZoneIdentifier(zone.ID))
	if err != nil {
		return fmt.Errorf("get Waiting Room setting for zone %q: %w", zone.ID, err)
	}
	if !setting.SearchEngineCrawlerBypass {
		return nil
	}
	g.appendZoneSingletonSettingResource(zone, "cloudflare_waiting_room_settings", "waiting_room_settings")
	return nil
}

func (g *SettingsGenerator) appendZoneCacheReserveResource(ctx context.Context, api *cf.API, zone cf.Zone) error {
	setting, err := api.GetCacheReserve(ctx, cf.ZoneIdentifier(zone.ID), cf.GetCacheReserveParams{})
	if err != nil {
		return fmt.Errorf("get Cache Reserve setting for zone %q: %w", zone.ID, err)
	}
	if !cloudflareSettingIsOn(setting.Value) {
		return nil
	}
	g.appendZoneSingletonSettingResource(zone, "cloudflare_zone_cache_reserve", "zone_cache_reserve")
	return nil
}

func (g *SettingsGenerator) appendZoneCacheVariantsResource(ctx context.Context, api *cf.API, zone cf.Zone) error {
	setting, err := api.ZoneCacheVariants(ctx, zone.ID)
	if err != nil {
		return fmt.Errorf("get Cache Variants setting for zone %q: %w", zone.ID, err)
	}
	if !cloudflareZoneCacheVariantsConfigured(setting.Value) {
		return nil
	}
	g.appendZoneSingletonSettingResource(zone, "cloudflare_zone_cache_variants", "zone_cache_variants")
	return nil
}

func (g *SettingsGenerator) appendZoneDNSSECResource(ctx context.Context, api *cf.API, zone cf.Zone) error {
	setting := cloudflareZoneDNSSECSetting{}
	if err := cloudflareReadRawSetting(ctx, api, fmt.Sprintf("/zones/%s/dnssec", zone.ID), &setting); err != nil {
		return fmt.Errorf("get Zone DNSSEC setting for zone %q: %w", zone.ID, err)
	}
	if !cloudflareZoneDNSSECShouldImport(setting) {
		return nil
	}
	g.Resources = append(g.Resources, cloudflareZoneDNSSECResource(zone, setting))
	return nil
}

func (g *SettingsGenerator) appendZoneSettingResources(ctx context.Context, api *cf.API, zone cf.Zone) error {
	// Cloudflare ends the endpoint that lists all settings on March 31, 2027.
	ids := slices.Sorted(maps.Keys(cloudflareZoneSettingImportAllowlist))
	for _, filter := range g.Filter { // An ID filter names the settings to read.
		if filter.FieldPath == "id" && filter.AcceptableValues != nil && filter.IsApplicable("zone_setting") {
			ids = slices.DeleteFunc(ids, func(id string) bool {
				return !slices.Contains(filter.AcceptableValues, id) && !slices.Contains(filter.AcceptableValues, zone.ID+"/"+id)
			})
		}
	}
	for _, id := range ids {
		setting := cloudflareZoneSetting{}
		err := cloudflareReadRawSetting(ctx, api, fmt.Sprintf("/zones/%s/settings/%s", zone.ID, id), &setting)
		if cloudflareOptionalSettingsMissing(err) {
			// Only these two are deprecated, so any other must have an answer.
			reason := importreport.ReasonUnavailable
			if cloudflareNotFoundError(err) && id != "brotli" && id != "server_side_exclude" {
				reason = importreport.ReasonIncompleteDiscovery
			}
			g.CountUnread(reason, "cloudflare_zone_setting")
			continue
		}
		if err != nil {
			return fmt.Errorf("get setting %s for zone %q: %w", id, zone.ID, err)
		}
		if setting.ID != id {
			return fmt.Errorf("get setting %s for zone %q: Cloudflare returned another setting", id, zone.ID)
		}
		if cloudflareZoneSettingShouldImport(setting) {
			g.Resources = append(g.Resources, cloudflareZoneSettingResource(zone, setting))
		}
	}
	return nil
}

func (g *SettingsGenerator) appendZoneHoldResource(ctx context.Context, api *cf.API, zone cf.Zone) error {
	setting, err := api.GetZoneHold(ctx, cf.ZoneIdentifier(zone.ID), cf.GetZoneHoldParams{})
	if err != nil {
		return fmt.Errorf("get Zone Hold setting for zone %q: %w", zone.ID, err)
	}
	if !cloudflareZoneHoldConfigured(setting) {
		return nil
	}
	g.appendZoneSingletonSettingResourceWithAttributes(
		zone,
		"cloudflare_zone_hold",
		"zone_hold",
		cloudflareZoneHoldAttributes(setting),
	)
	return nil
}

func (g *SettingsGenerator) appendDNSZoneTransfersIncomingResource(ctx context.Context, api *cf.API, zone cf.Zone) error {
	setting := cloudflareDNSZoneTransferConfig{}
	if err := cloudflareReadRawSetting(ctx, api, fmt.Sprintf("/zones/%s/secondary_dns/incoming", zone.ID), &setting); err != nil {
		return fmt.Errorf("get secondary DNS incoming transfer for zone %q: %w", zone.ID, err)
	}
	if !cloudflareDNSZoneTransferConfigured(setting) {
		return nil
	}
	g.appendZoneSingletonSettingResource(zone, "cloudflare_dns_zone_transfers_incoming", "dns_zone_transfers_incoming")
	return nil
}

func (g *SettingsGenerator) appendDNSZoneTransfersOutgoingResource(ctx context.Context, api *cf.API, zone cf.Zone) error {
	setting := cloudflareDNSZoneTransferConfig{}
	if err := cloudflareReadRawSetting(ctx, api, fmt.Sprintf("/zones/%s/secondary_dns/outgoing", zone.ID), &setting); err != nil {
		return fmt.Errorf("get secondary DNS outgoing transfer for zone %q: %w", zone.ID, err)
	}
	if !cloudflareDNSZoneTransferConfigured(setting) {
		return nil
	}
	g.appendZoneSingletonSettingResource(zone, "cloudflare_dns_zone_transfers_outgoing", "dns_zone_transfers_outgoing")
	return nil
}

func (g *SettingsGenerator) appendZoneSingletonSettingResource(zone cf.Zone, resourceType, resourceNameSuffix string) {
	g.appendZoneSingletonSettingResourceWithAttributes(zone, resourceType, resourceNameSuffix, map[string]string{})
}

func (g *SettingsGenerator) appendZoneSingletonSettingResourceWithAttributes(zone cf.Zone, resourceType, resourceNameSuffix string, attributes map[string]string) {
	resource := cloudflareZoneSingletonSettingResourceWithAttributesAndAdditionalFields(zone, resourceType, resourceNameSuffix, attributes, map[string]interface{}{})
	g.Resources = append(g.Resources, resource)
}

func (g *SettingsGenerator) appendZoneSingletonSettingResourceWithAttributesAndAdditionalFields(
	zone cf.Zone,
	resourceType string,
	resourceNameSuffix string,
	attributes map[string]string,
	additionalFields map[string]interface{},
) {
	resource := cloudflareZoneSingletonSettingResourceWithAttributesAndAdditionalFields(zone, resourceType, resourceNameSuffix, attributes, additionalFields)
	g.Resources = append(g.Resources, resource)
}

func cloudflareZoneSingletonSettingResourceWithAttributes(zone cf.Zone, resourceType, resourceNameSuffix string, attributes map[string]string) terraformutils.Resource {
	return cloudflareZoneSingletonSettingResourceWithAttributesAndAdditionalFields(zone, resourceType, resourceNameSuffix, attributes, map[string]interface{}{})
}

func cloudflareZoneSingletonSettingResourceWithAttributesAndAdditionalFields(
	zone cf.Zone,
	resourceType string,
	resourceNameSuffix string,
	attributes map[string]string,
	additionalFields map[string]interface{},
) terraformutils.Resource {
	if attributes == nil {
		attributes = map[string]string{}
	}
	if additionalFields == nil {
		additionalFields = map[string]interface{}{}
	}
	attributes["zone_id"] = zone.ID

	resource := terraformutils.NewResource(
		zone.ID,
		cloudflareResourceName(zone.Name, resourceNameSuffix),
		resourceType,
		"cloudflare",
		attributes,
		[]string{},
		additionalFields,
	)
	setCloudflareImportID(&resource, zone.ID)
	return resource
}

func cloudflareListPaginated[T any](ctx context.Context, api *cf.API, endpoint string) ([]T, error) {
	resources := []T{}
	page, cursor := 1, ""
	for {
		response, err := api.Raw(
			ctx,
			http.MethodGet,
			fmt.Sprintf("%s?%s", endpoint, cloudflarePaginationQuery(page, cursor)),
			nil,
			nil,
		)
		if err != nil {
			return nil, cloudflareLaterPage(page, cursor, err)
		}
		var pageResources []T
		if err := json.Unmarshal(response.Result, &pageResources); err != nil {
			return nil, err
		}
		resources = append(resources, pageResources...)
		if !cloudflareAdvancePagination(response.ResultInfo, &page, &cursor) {
			break
		}
	}
	return resources, nil
}

func cloudflareReadRawSetting(ctx context.Context, api *cf.API, path string, target interface{}) error {
	result, err := api.Get(ctx, path, nil)
	if err != nil {
		return err
	}
	return json.Unmarshal(result, target)
}

func cloudflareOptionalSettingsMissing(err error) bool {
	return cloudflareNotFoundError(err) || cloudflareFeatureUnavailable(err)
}

func cloudflareSettingIsOn(value string) bool {
	return strings.EqualFold(value, "on")
}

func cloudflareManagedTransformsConfigured(setting cloudflareManagedTransformsSetting) bool {
	for _, header := range setting.ManagedRequestHeaders {
		if header.Enabled && header.ID != "" {
			return true
		}
	}
	for _, header := range setting.ManagedResponseHeaders {
		if header.Enabled && header.ID != "" {
			return true
		}
	}
	return false
}

func cloudflareManagedTransformsAttributes(setting cloudflareManagedTransformsSetting) map[string]string {
	attributes, _ := cloudflareManagedTransformsState(setting)
	return attributes
}

func cloudflareManagedTransformsState(setting cloudflareManagedTransformsSetting) (map[string]string, map[string]interface{}) {
	attributes := map[string]string{}
	additionalFields := map[string]interface{}{}
	if cloudflareAddEnabledManagedTransformAttributes(attributes, "managed_request_headers", setting.ManagedRequestHeaders) == 0 {
		additionalFields["managed_request_headers"] = []interface{}{}
	}
	if cloudflareAddEnabledManagedTransformAttributes(attributes, "managed_response_headers", setting.ManagedResponseHeaders) == 0 {
		additionalFields["managed_response_headers"] = []interface{}{}
	}
	return attributes, additionalFields
}

func cloudflareAddEnabledManagedTransformAttributes(attributes map[string]string, prefix string, headers []cloudflareManagedTransformHeader) int {
	index := 0
	for _, header := range headers {
		if !header.Enabled || header.ID == "" {
			continue
		}
		key := fmt.Sprintf("%s.%d", prefix, index)
		attributes[key+".id"] = header.ID
		attributes[key+".enabled"] = strconv.FormatBool(header.Enabled)
		index++
	}
	attributes[prefix+".#"] = strconv.Itoa(index)
	return index
}

func cloudflareUniversalSSLSettingShouldImport(setting cf.UniversalSSLSetting) bool {
	return !setting.Enabled
}

func cloudflareURLNormalizationSettingsShouldImport(setting cf.URLNormalizationSettings) bool {
	if setting.Scope == "" && setting.Type == "" {
		return false
	}
	return setting.Scope != "incoming" || setting.Type != "rfc3986"
}

func cloudflareZoneCacheVariantsConfigured(value cf.ZoneCacheVariantsValues) bool {
	return len(value.Avif) > 0 ||
		len(value.Bmp) > 0 ||
		len(value.Gif) > 0 ||
		len(value.Jpeg) > 0 ||
		len(value.Jpg) > 0 ||
		len(value.Jp2) > 0 ||
		len(value.Jpg2) > 0 ||
		len(value.Png) > 0 ||
		len(value.Tif) > 0 ||
		len(value.Tiff) > 0 ||
		len(value.Webp) > 0
}

func cloudflareZoneDNSSECShouldImport(setting cloudflareZoneDNSSECSetting) bool {
	desiredStatus := cloudflareZoneDNSSECDesiredStatus(setting.Status)
	if desiredStatus == "active" || strings.EqualFold(setting.Status, "pending-disabled") {
		return true
	}
	if setting.Status != "" && desiredStatus == "" {
		return false
	}
	if cloudflareBoolPointerValue(setting.DNSSECMultiSigner) ||
		cloudflareBoolPointerValue(setting.DNSSECPresigned) ||
		cloudflareBoolPointerValue(setting.DNSSECUseNsec3) {
		return true
	}
	return false
}

func cloudflareZoneDNSSECAttributes(setting cloudflareZoneDNSSECSetting) map[string]string {
	attributes := map[string]string{}
	if status := cloudflareZoneDNSSECDesiredStatus(setting.Status); status != "" {
		attributes["status"] = status
	}
	cloudflareSetBoolPointerAttribute(attributes, "dnssec_multi_signer", setting.DNSSECMultiSigner)
	cloudflareSetBoolPointerAttribute(attributes, "dnssec_presigned", setting.DNSSECPresigned)
	cloudflareSetBoolPointerAttribute(attributes, "dnssec_use_nsec3", setting.DNSSECUseNsec3)
	return attributes
}

func cloudflareZoneDNSSECResource(zone cf.Zone, setting cloudflareZoneDNSSECSetting) terraformutils.Resource {
	resource := cloudflareZoneSingletonSettingResourceWithAttributesAndAdditionalFields(
		zone,
		"cloudflare_zone_dnssec",
		"zone_dnssec",
		cloudflareZoneDNSSECAttributes(setting),
		cloudflareZoneDNSSECAdditionalFields(setting),
	)
	resource.IgnoreKeys = append(resource.IgnoreKeys, cloudflareZoneDNSSECComputedKeys...)
	return resource
}

func cloudflareZoneDNSSECAdditionalFields(setting cloudflareZoneDNSSECSetting) map[string]interface{} {
	additionalFields := map[string]interface{}{}
	if status := cloudflareZoneDNSSECDesiredStatus(setting.Status); status != "" {
		additionalFields["status"] = status
	}
	return additionalFields
}

func cloudflareZoneDNSSECDesiredStatus(status string) string {
	switch strings.ToLower(status) {
	case "active", "pending":
		return "active"
	case "disabled", "pending-disabled":
		return "disabled"
	default:
		return ""
	}
}

func cloudflareZoneSettingShouldImport(setting cloudflareZoneSetting) bool {
	if _, ok := cloudflareZoneSettingImportAllowlist[setting.ID]; !ok {
		return false
	}
	if !setting.Editable {
		return false
	}
	if setting.ModifiedOn == "" {
		return false
	}
	_, ok := cloudflareZoneSettingStringValue(setting)
	return ok
}

func cloudflareZoneSettingStringValue(setting cloudflareZoneSetting) (string, bool) {
	if len(setting.Value) == 0 || string(setting.Value) == "null" {
		return "", false
	}
	var value string
	if err := json.Unmarshal(setting.Value, &value); err != nil {
		return "", false
	}
	return value, true
}

func cloudflareZoneSettingResource(zone cf.Zone, setting cloudflareZoneSetting) terraformutils.Resource {
	value, _ := cloudflareZoneSettingStringValue(setting)
	resource := terraformutils.NewResource(
		setting.ID,
		cloudflareResourceName(zone.Name, zone.ID, "zone_setting", setting.ID),
		"cloudflare_zone_setting",
		"cloudflare",
		map[string]string{
			"setting_id": setting.ID,
			"value":      value,
			"zone_id":    zone.ID,
		},
		[]string{},
		map[string]interface{}{"value": value},
	)
	setCloudflareImportID(&resource, zone.ID+"/"+setting.ID)
	resource.IgnoreKeys = append(resource.IgnoreKeys, cloudflareZoneSettingIgnoredKeys...)
	return resource
}

func cloudflareSetBoolPointerAttribute(attributes map[string]string, key string, value *bool) {
	if value == nil {
		return
	}
	attributes[key] = strconv.FormatBool(*value)
}

func cloudflareBoolPointerValue(value *bool) bool {
	return value != nil && *value
}

func cloudflareZoneHoldConfigured(setting cf.ZoneHold) bool {
	return cloudflareZoneHoldConfiguredAt(setting, time.Now())
}

func cloudflareZoneHoldConfiguredAt(setting cf.ZoneHold, now time.Time) bool {
	if setting.Hold != nil {
		return *setting.Hold || cloudflareZoneHoldAfterIsFuture(setting, now)
	}
	return (setting.IncludeSubdomains != nil && *setting.IncludeSubdomains) ||
		cloudflareZoneHoldAfterIsFuture(setting, now)
}

func cloudflareZoneHoldAfterIsFuture(setting cf.ZoneHold, now time.Time) bool {
	return setting.HoldAfter != nil && setting.HoldAfter.After(now)
}

func cloudflareZoneHoldAttributes(setting cf.ZoneHold) map[string]string {
	return cloudflareZoneHoldAttributesAt(setting, time.Now())
}

func cloudflareZoneHoldAttributesAt(setting cf.ZoneHold, now time.Time) map[string]string {
	attributes := map[string]string{}
	if setting.IncludeSubdomains != nil {
		attributes["include_subdomains"] = strconv.FormatBool(*setting.IncludeSubdomains)
	}
	if cloudflareZoneHoldAfterIsFuture(setting, now) {
		attributes["hold_after"] = setting.HoldAfter.Format(time.RFC3339Nano)
	}
	return attributes
}

func cloudflareDNSZoneTransferConfigured(setting cloudflareDNSZoneTransferConfig) bool {
	return len(setting.Peers) > 0
}
