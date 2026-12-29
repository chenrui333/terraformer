// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	cf "github.com/chenrui333/terraformer/providers/cloudflare/internal/cloudflarev7"
	"github.com/chenrui333/terraformer/terraformutils"
)

type ZeroTrustDeviceDLPGenerator struct {
	CloudflareService
}

type zeroTrustDeviceDLPRawResource map[string]interface{}

type zeroTrustDeviceDLPDiscovery struct {
	name          string
	account       string
	resourceTypes []string
	resources     *[]terraformutils.Resource
	discover      func() error
}

const zeroTrustDeviceDLPEnabledAllowEmptyPattern = "^enabled$"

var zeroTrustDeviceDLPAllowEmptyValues = []string{zeroTrustDeviceDLPEnabledAllowEmptyPattern}

func zeroTrustDeviceDLPString(resource zeroTrustDeviceDLPRawResource, keys ...string) string {
	for _, key := range keys {
		value, ok := resource[key].(string)
		if ok && value != "" {
			return value
		}
	}
	return ""
}

func zeroTrustDeviceDLPBool(resource zeroTrustDeviceDLPRawResource, key string) bool {
	value, ok := resource[key].(bool)
	return ok && value
}

func zeroTrustDeviceDLPHasListEntries(resource zeroTrustDeviceDLPRawResource, key string) bool {
	entries, ok := resource[key].([]interface{})
	return ok && len(entries) > 0
}

func zeroTrustDeviceDLPObject(resource zeroTrustDeviceDLPRawResource, key string) (map[string]interface{}, bool) {
	object, ok := resource[key].(map[string]interface{})
	return object, ok && len(object) > 0
}

func zeroTrustDeviceDLPTruthy(value interface{}) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		normalized := strings.TrimSpace(strings.ToLower(typed))
		return normalized != "" && normalized != "false"
	case []interface{}:
		return len(typed) > 0
	case map[string]interface{}:
		return len(typed) > 0
	}
	return value != nil
}

func zeroTrustDeviceDLPResourceType(resource zeroTrustDeviceDLPRawResource) string {
	return strings.ToLower(zeroTrustDeviceDLPString(resource, "type"))
}

func (s *CloudflareService) runZeroTrustDeviceDLPDiscoveries(discoveries []zeroTrustDeviceDLPDiscovery, filters []terraformutils.ResourceFilter) error {
	// Filters for other services do not restrict this one.
	filters = slices.DeleteFunc(slices.Clone(filters), func(filter terraformutils.ResourceFilter) bool {
		return filter.ServiceName != "" && !slices.ContainsFunc(discoveries, func(discovery zeroTrustDeviceDLPDiscovery) bool {
			return slices.Contains(discovery.resourceTypes, "cloudflare_"+strings.TrimPrefix(filter.ServiceName, "cloudflare_"))
		})
	})
	for _, discovery := range discoveries {
		if discovery.discover == nil {
			continue
		}
		if !zeroTrustDeviceDLPDiscoveryMatchesFilters(discovery, filters) {
			continue
		}
		resourceCount := 0
		if discovery.resources != nil {
			resourceCount = len(*discovery.resources)
		}
		if err := discovery.discover(); err != nil {
			partial := discovery.resources != nil && resourceCount < len(*discovery.resources)
			if partial {
				*discovery.resources = (*discovery.resources)[:resourceCount]
			}
			if !partial && zeroTrustDeviceDLPOptionalDiscoveryError(err) {
				s.skipFeature("Zero Trust device/DLP "+discovery.name, discovery.account)
				continue
			}
			return fmt.Errorf("discover Cloudflare Zero Trust device/DLP %s for %s: %w", discovery.name, discovery.account, err)
		}
		zeroTrustDeviceDLPFilterDiscoveryResources(discovery.resources, resourceCount, filters)
	}
	return nil
}

func zeroTrustDeviceDLPDiscoveryMatchesFilters(discovery zeroTrustDeviceDLPDiscovery, filters []terraformutils.ResourceFilter) bool {
	if len(filters) == 0 || zeroTrustDeviceDLPHasGlobalFilter(filters) {
		return true
	}
	for _, resourceType := range discovery.resourceTypes {
		if zeroTrustDeviceDLPResourceTypeMatchesFilters(resourceType, filters) {
			return true
		}
	}
	return false
}

func zeroTrustDeviceDLPFilterDiscoveryResources(resources *[]terraformutils.Resource, start int, filters []terraformutils.ResourceFilter) {
	if resources == nil || len(filters) == 0 || zeroTrustDeviceDLPHasGlobalFilter(filters) {
		return
	}
	filtered := (*resources)[:start]
	for _, resource := range (*resources)[start:] {
		if resource.InstanceInfo != nil && zeroTrustDeviceDLPResourceTypeMatchesFilters(resource.InstanceInfo.Type, filters) {
			filtered = append(filtered, resource)
		}
	}
	*resources = filtered
}

func zeroTrustDeviceDLPHasGlobalFilter(filters []terraformutils.ResourceFilter) bool {
	for _, filter := range filters {
		if filter.ServiceName == "" {
			return true
		}
	}
	return false
}

func zeroTrustDeviceDLPResourceTypeMatchesFilters(resourceType string, filters []terraformutils.ResourceFilter) bool {
	for _, filter := range filters {
		if filter.IsApplicable(resourceType) || filter.IsApplicable(strings.TrimPrefix(resourceType, "cloudflare_")) {
			return true
		}
	}
	return false
}

func zeroTrustDeviceDLPOptionalDiscoveryError(err error) bool {
	return zeroTrustGatewayOptionalUnavailableError(err) || cloudflareFeatureUnavailable(err)
}

func zeroTrustDeviceDLPPagedPath(path string, page int, cursor string) string {
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	return fmt.Sprintf("%s%s%s", path, separator, cloudflarePaginationQuery(page, cursor))
}

func listZeroTrustDeviceDLPResources(ctx context.Context, api *cf.API, path string) ([]zeroTrustDeviceDLPRawResource, error) {
	var resources []zeroTrustDeviceDLPRawResource
	page, cursor := 1, ""
	for {
		response, err := api.Raw(ctx, http.MethodGet, zeroTrustDeviceDLPPagedPath(path, page, cursor), nil, nil)
		if err != nil {
			return nil, cloudflareLaterPage(page, cursor, err)
		}
		if len(response.Result) == 0 || string(response.Result) == "null" {
			return resources, nil
		}

		pageResources, err := zeroTrustDeviceDLPPagedResources(response.Result)
		if err != nil {
			return nil, err
		}
		resources = append(resources, pageResources...)
		if !cloudflareAdvanceMediaPlatformPagination(response.ResultInfo, &page, &cursor, len(pageResources)) {
			break
		}
	}
	return resources, nil
}

func zeroTrustDeviceDLPPagedResources(result json.RawMessage) ([]zeroTrustDeviceDLPRawResource, error) {
	var pageResources []zeroTrustDeviceDLPRawResource
	if err := json.Unmarshal(result, &pageResources); err == nil {
		return pageResources, nil
	}

	var objectResult zeroTrustDeviceDLPRawResource
	if err := json.Unmarshal(result, &objectResult); err != nil {
		return nil, err
	}
	if resources, ok := zeroTrustDeviceDLPResourcesFromObject(objectResult, "dex_tests", "tests", "rules", "result"); ok {
		return resources, nil
	}
	if items, ok := zeroTrustDeviceDLPResourcesFromValue(objectResult["items"]); ok {
		var resources []zeroTrustDeviceDLPRawResource
		for _, item := range items {
			itemResources, ok := zeroTrustDeviceDLPResourcesFromObject(item, "rules", "dex_tests", "tests")
			if !ok {
				return nil, fmt.Errorf("unsupported Zero Trust device/DLP list response shape")
			}
			resources = append(resources, itemResources...)
		}
		return resources, nil
	}
	return nil, fmt.Errorf("unsupported Zero Trust device/DLP list response shape")
}

func zeroTrustDeviceDLPResourcesFromObject(
	object zeroTrustDeviceDLPRawResource,
	keys ...string,
) ([]zeroTrustDeviceDLPRawResource, bool) {
	for _, key := range keys {
		if resources, ok := zeroTrustDeviceDLPResourcesFromValue(object[key]); ok {
			return resources, true
		}
	}
	return nil, false
}

func zeroTrustDeviceDLPResourcesFromValue(value interface{}) ([]zeroTrustDeviceDLPRawResource, bool) {
	switch resources := value.(type) {
	case []zeroTrustDeviceDLPRawResource:
		return resources, true
	case []interface{}:
		converted := make([]zeroTrustDeviceDLPRawResource, 0, len(resources))
		for _, resource := range resources {
			resourceMap, ok := resource.(map[string]interface{})
			if !ok {
				return nil, false
			}
			converted = append(converted, zeroTrustDeviceDLPRawResource(resourceMap))
		}
		return converted, true
	}
	return nil, false
}

func readZeroTrustDeviceDLPResource(ctx context.Context, api *cf.API, path string) (zeroTrustDeviceDLPRawResource, bool, error) {
	//listcheck:allow ResultInfo decodes one object; a list fails to decode
	response, err := api.Raw(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, false, err
	}
	if len(response.Result) == 0 || string(response.Result) == "null" {
		return nil, false, nil
	}

	var resource zeroTrustDeviceDLPRawResource
	if err := json.Unmarshal(response.Result, &resource); err != nil {
		return nil, false, err
	}
	return resource, true, nil
}

func zeroTrustDeviceDLPAccountResource(
	accountID string,
	id string,
	resourceType string,
	resourceNamePrefix string,
	nameParts ...string,
) (terraformutils.Resource, bool) {
	if accountID == "" || id == "" {
		return terraformutils.Resource{}, false
	}
	parts := append([]string{accountID, resourceNamePrefix}, nameParts...)
	parts = append(parts, id)
	resource := terraformutils.NewResource(
		id,
		cloudflareResourceName(parts...),
		resourceType,
		"cloudflare",
		map[string]string{"account_id": accountID},
		zeroTrustDeviceDLPAllowEmptyValues,
		map[string]interface{}{},
	)
	setCloudflareImportID(&resource, accountID+"/"+id)
	return resource, true
}

func zeroTrustDeviceDLPSingletonResource(accountID string, resourceType string, resourceNamePrefix string) (terraformutils.Resource, bool) {
	if accountID == "" {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		accountID,
		cloudflareResourceName(accountID, resourceNamePrefix),
		resourceType,
		"cloudflare",
		map[string]string{"account_id": accountID},
		[]string{},
		map[string]interface{}{},
	)
	setCloudflareImportID(&resource, accountID)
	return resource, true
}

func zeroTrustDeviceDLPName(resource zeroTrustDeviceDLPRawResource, fallbackKeys ...string) []string {
	keys := append([]string{"name", "description"}, fallbackKeys...)
	for _, key := range keys {
		value := zeroTrustDeviceDLPString(resource, key)
		if value != "" {
			return []string{value}
		}
	}
	return nil
}

func zeroTrustDeviceDLPAppendAccountResource(
	resources *[]terraformutils.Resource,
	accountID string,
	resource zeroTrustDeviceDLPRawResource,
	idKeys []string,
	resourceType string,
	resourceNamePrefix string,
	nameFallbackKeys ...string,
) {
	id := zeroTrustDeviceDLPString(resource, idKeys...)
	item, ok := zeroTrustDeviceDLPAccountResource(
		accountID,
		id,
		resourceType,
		resourceNamePrefix,
		zeroTrustDeviceDLPName(resource, nameFallbackKeys...)...,
	)
	if !ok {
		return
	}
	*resources = append(*resources, item)
}

func (g *ZeroTrustDeviceDLPGenerator) appendDeviceDefaultProfileResources(ctx context.Context, api *cf.API, accountID string) error {
	profile, exists, err := readZeroTrustDeviceDLPResource(ctx, api, fmt.Sprintf("/accounts/%s/devices/policy", accountID))
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}

	profileResource, ok := zeroTrustDeviceDLPSingletonResource(
		accountID,
		"cloudflare_zero_trust_device_default_profile",
		"device_default_profile",
	)
	if ok {
		g.Resources = append(g.Resources, profileResource)
	}
	if zeroTrustDeviceDLPHasListEntries(profile, "fallback_domains") {
		fallbackResource, ok := zeroTrustDeviceDLPSingletonResource(
			accountID,
			"cloudflare_zero_trust_device_default_profile_local_domain_fallback",
			"device_default_profile_local_domain_fallback",
		)
		if ok {
			g.Resources = append(g.Resources, fallbackResource)
		}
	}
	return nil
}

func (g *ZeroTrustDeviceDLPGenerator) appendDeviceCustomProfileResources(ctx context.Context, api *cf.API, accountID string) error {
	profiles, err := listZeroTrustDeviceDLPResources(ctx, api, fmt.Sprintf("/accounts/%s/devices/policies", accountID))
	if err != nil {
		return err
	}
	for _, profile := range profiles {
		if zeroTrustDeviceDLPBool(profile, "default") {
			continue
		}
		id := zeroTrustDeviceDLPString(profile, "policy_id", "id")
		if id == "" {
			continue
		}
		zeroTrustDeviceDLPAppendAccountResource(
			&g.Resources,
			accountID,
			profile,
			[]string{"policy_id", "id"},
			"cloudflare_zero_trust_device_custom_profile",
			"device_custom_profile",
			"policy_id",
		)
		if zeroTrustDeviceDLPHasListEntries(profile, "fallback_domains") {
			resource, ok := zeroTrustDeviceDLPAccountResource(
				accountID,
				id,
				"cloudflare_zero_trust_device_custom_profile_local_domain_fallback",
				"device_custom_profile_local_domain_fallback",
				zeroTrustDeviceDLPName(profile, "policy_id")...,
			)
			if ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *ZeroTrustDeviceDLPGenerator) appendDeviceManagedNetworkResources(ctx context.Context, api *cf.API, accountID string) error {
	networks, err := listZeroTrustDeviceDLPResources(ctx, api, fmt.Sprintf("/accounts/%s/devices/networks", accountID))
	if err != nil {
		return err
	}
	for _, network := range networks {
		zeroTrustDeviceDLPAppendAccountResource(
			&g.Resources,
			accountID,
			network,
			[]string{"network_id", "id"},
			"cloudflare_zero_trust_device_managed_networks",
			"device_managed_network",
			"network_id",
		)
	}
	return nil
}

func (g *ZeroTrustDeviceDLPGenerator) appendDeviceIPProfileResources(ctx context.Context, api *cf.API, accountID string) error {
	profiles, err := listZeroTrustDeviceDLPResources(ctx, api, fmt.Sprintf("/accounts/%s/devices/ip-profiles", accountID))
	if err != nil {
		return err
	}
	for _, profile := range profiles {
		zeroTrustDeviceDLPAppendAccountResource(
			&g.Resources,
			accountID,
			profile,
			[]string{"id"},
			"cloudflare_zero_trust_device_ip_profile",
			"device_ip_profile",
		)
	}
	return nil
}

func (g *ZeroTrustDeviceDLPGenerator) appendDEXRuleResources(ctx context.Context, api *cf.API, accountID string) error {
	rules, err := listZeroTrustDeviceDLPResources(ctx, api, fmt.Sprintf("/accounts/%s/dex/rules", accountID))
	if err != nil {
		return err
	}
	for _, rule := range rules {
		zeroTrustDeviceDLPAppendAccountResource(
			&g.Resources,
			accountID,
			rule,
			[]string{"id"},
			"cloudflare_zero_trust_dex_rule",
			"dex_rule",
		)
	}
	return nil
}

func (g *ZeroTrustDeviceDLPGenerator) appendDEXTestResources(ctx context.Context, api *cf.API, accountID string) error {
	tests, err := listZeroTrustDeviceDLPResources(ctx, api, fmt.Sprintf("/accounts/%s/dex/devices/dex_tests", accountID))
	if err != nil {
		return err
	}
	for _, test := range tests {
		zeroTrustDeviceDLPAppendAccountResource(
			&g.Resources,
			accountID,
			test,
			[]string{"test_id", "id"},
			"cloudflare_zero_trust_dex_test",
			"dex_test",
			"test_id",
		)
	}
	return nil
}

func (g *ZeroTrustDeviceDLPGenerator) appendDLPCustomProfileResources(ctx context.Context, api *cf.API, accountID string) error {
	profiles, err := listZeroTrustDeviceDLPResources(ctx, api, fmt.Sprintf("/accounts/%s/dlp/profiles", accountID))
	if err != nil {
		return err
	}
	for _, profile := range profiles {
		if !zeroTrustDLPCustomProfileImportable(profile) {
			continue
		}
		zeroTrustDeviceDLPAppendAccountResource(
			&g.Resources,
			accountID,
			profile,
			[]string{"id"},
			"cloudflare_zero_trust_dlp_custom_profile",
			"dlp_custom_profile",
		)
	}
	return nil
}

func zeroTrustDLPCustomProfileImportable(profile zeroTrustDeviceDLPRawResource) bool {
	if zeroTrustDeviceDLPResourceType(profile) != "custom" {
		return false
	}
	if zeroTrustDeviceDLPString(profile, "id") == "" {
		return false
	}
	if zeroTrustDeviceDLPHasListEntries(profile, "entries") {
		return false
	}
	if zeroTrustDeviceDLPHasListEntries(profile, "shared_entries") {
		return false
	}
	return !zeroTrustDLPContextAwarenessConfigured(profile)
}

func zeroTrustDLPContextAwarenessConfigured(profile zeroTrustDeviceDLPRawResource) bool {
	contextAwareness, ok := zeroTrustDeviceDLPObject(profile, "context_awareness")
	if !ok {
		return false
	}
	if zeroTrustDeviceDLPTruthy(contextAwareness["enabled"]) {
		return true
	}
	if skip, ok := contextAwareness["skip"].(map[string]interface{}); ok {
		for _, value := range skip {
			if zeroTrustDeviceDLPTruthy(value) {
				return true
			}
		}
	}
	for key, value := range contextAwareness {
		if key == "enabled" || key == "skip" {
			continue
		}
		if zeroTrustDeviceDLPTruthy(value) {
			return true
		}
	}
	return false
}

func (g *ZeroTrustDeviceDLPGenerator) appendDLPCustomEntryResources(ctx context.Context, api *cf.API, accountID string) error {
	entries, err := listZeroTrustDeviceDLPResources(ctx, api, fmt.Sprintf("/accounts/%s/dlp/entries", accountID))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if zeroTrustDeviceDLPResourceType(entry) != "custom" {
			continue
		}
		zeroTrustDeviceDLPAppendAccountResource(
			&g.Resources,
			accountID,
			entry,
			[]string{"id"},
			"cloudflare_zero_trust_dlp_custom_entry",
			"dlp_custom_entry",
		)
	}
	return nil
}

func (g *ZeroTrustDeviceDLPGenerator) appendDLPSettingsResource(ctx context.Context, api *cf.API, accountID string) error {
	_, exists, err := readZeroTrustDeviceDLPResource(ctx, api, fmt.Sprintf("/accounts/%s/dlp/settings", accountID))
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}

	resource, ok := zeroTrustDeviceDLPSingletonResource(
		accountID,
		"cloudflare_zero_trust_dlp_settings",
		"dlp_settings",
	)
	if ok {
		g.Resources = append(g.Resources, resource)
	}
	return nil
}

func (g *ZeroTrustDeviceDLPGenerator) appendZeroTrustDeviceDLPResources(ctx context.Context, api *cf.API, accountID string) error {
	return g.runZeroTrustDeviceDLPDiscoveries([]zeroTrustDeviceDLPDiscovery{
		{
			name:    "device default profile",
			account: accountID,
			resourceTypes: []string{
				"cloudflare_zero_trust_device_default_profile",
				"cloudflare_zero_trust_device_default_profile_local_domain_fallback",
			},
			resources: &g.Resources,
			discover: func() error {
				return g.appendDeviceDefaultProfileResources(ctx, api, accountID)
			},
		},
		{
			name:    "device custom profiles",
			account: accountID,
			resourceTypes: []string{
				"cloudflare_zero_trust_device_custom_profile",
				"cloudflare_zero_trust_device_custom_profile_local_domain_fallback",
			},
			resources: &g.Resources,
			discover: func() error {
				return g.appendDeviceCustomProfileResources(ctx, api, accountID)
			},
		},
		{
			name:          "device managed networks",
			account:       accountID,
			resourceTypes: []string{"cloudflare_zero_trust_device_managed_networks"},
			resources:     &g.Resources,
			discover: func() error {
				return g.appendDeviceManagedNetworkResources(ctx, api, accountID)
			},
		},
		{
			name:          "device IP profiles",
			account:       accountID,
			resourceTypes: []string{"cloudflare_zero_trust_device_ip_profile"},
			resources:     &g.Resources,
			discover: func() error {
				return g.appendDeviceIPProfileResources(ctx, api, accountID)
			},
		},
		{
			name:          "DEX rules",
			account:       accountID,
			resourceTypes: []string{"cloudflare_zero_trust_dex_rule"},
			resources:     &g.Resources,
			discover: func() error {
				return g.appendDEXRuleResources(ctx, api, accountID)
			},
		},
		{
			name:          "DEX tests",
			account:       accountID,
			resourceTypes: []string{"cloudflare_zero_trust_dex_test"},
			resources:     &g.Resources,
			discover: func() error {
				return g.appendDEXTestResources(ctx, api, accountID)
			},
		},
		{
			name:          "DLP custom profiles",
			account:       accountID,
			resourceTypes: []string{"cloudflare_zero_trust_dlp_custom_profile"},
			resources:     &g.Resources,
			discover: func() error {
				return g.appendDLPCustomProfileResources(ctx, api, accountID)
			},
		},
		{
			name:          "DLP custom entries",
			account:       accountID,
			resourceTypes: []string{"cloudflare_zero_trust_dlp_custom_entry"},
			resources:     &g.Resources,
			discover: func() error {
				return g.appendDLPCustomEntryResources(ctx, api, accountID)
			},
		},
		{
			name:          "DLP settings",
			account:       accountID,
			resourceTypes: []string{"cloudflare_zero_trust_dlp_settings"},
			resources:     &g.Resources,
			discover: func() error {
				return g.appendDLPSettingsResource(ctx, api, accountID)
			},
		},
	}, g.Filter)
}

func (g *ZeroTrustDeviceDLPGenerator) InitResources() error {
	api, err := g.initializeAPI()
	if err != nil {
		return err
	}
	accountID := g.accountID()
	if accountID == "" {
		return errors.New("set CLOUDFLARE_ACCOUNT_ID env var")
	}
	return g.appendZeroTrustDeviceDLPResources(context.Background(), api, accountID)
}
