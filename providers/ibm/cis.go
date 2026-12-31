// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"

	bluemix "github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/models"
	"github.com/IBM-Cloud/bluemix-go/session"
	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/networking-go-sdk/custompagesv1"
	"github.com/IBM/networking-go-sdk/dnsrecordsv1"
	"github.com/IBM/networking-go-sdk/edgefunctionsapiv1"
	"github.com/IBM/networking-go-sdk/filtersv1"
	"github.com/IBM/networking-go-sdk/globalloadbalancermonitorv1"
	"github.com/IBM/networking-go-sdk/globalloadbalancerpoolsv0"
	"github.com/IBM/networking-go-sdk/globalloadbalancerv1"
	"github.com/IBM/networking-go-sdk/pageruleapiv1"
	"github.com/IBM/networking-go-sdk/rangeapplicationsv1"
	"github.com/IBM/networking-go-sdk/routingv1"
	"github.com/IBM/networking-go-sdk/sslcertificateapiv1"
	"github.com/IBM/networking-go-sdk/useragentblockingrulesv1"
	"github.com/IBM/networking-go-sdk/wafrulegroupsapiv1"
	"github.com/IBM/networking-go-sdk/wafrulepackagesapiv1"
	"github.com/IBM/networking-go-sdk/zonefirewallaccessrulesv1"
	"github.com/IBM/networking-go-sdk/zonelockdownv1"
	"github.com/IBM/networking-go-sdk/zoneratelimitsv1"
	"github.com/IBM/networking-go-sdk/zonesv1"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// CISGenerator ..
type CISGenerator struct {
	IBMService
}

func (g CISGenerator) loadInstances(crn, name, resGrpID string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		crn,
		normalizeResourceName(name, false),
		"ibm_cis",
		"ibm",
		map[string]string{
			"resource_group_id": resGrpID,
		},
		[]string{},
		map[string]interface{}{})
	return resource
}

func (g CISGenerator) loadDomains(crn, domainID string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:%s", domainID, crn),
		normalizeResourceName("ibm_cis_domain", false),
		"ibm_cis_domain",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g CISGenerator) loadDNSRecords(crn, domainID, dnsRecordID string, dependsOn []string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s:%s:%s", dnsRecordID, domainID, crn),
		normalizeResourceName("ibm_cis_dns_record", false),
		"ibm_cis_dns_record",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resources
}

func (g CISGenerator) loadFirewall(crn, domainID, fID, fType string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:%s:%s:%s", fType, fID, domainID, crn),
		normalizeResourceName("ibm_cis_firewall", false),
		"ibm_cis_firewall",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g CISGenerator) loadDomainSettings(crn, dID string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:%s", dID, crn),
		normalizeResourceName("ibm_cis_domain_settings", false),
		"ibm_cis_domain_settings",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g CISGenerator) loadGlobalBalancer(crn, dID, gID string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:%s:%s", gID, dID, crn),
		normalizeResourceName("ibm_cis_global_load_balancer", false),
		"ibm_cis_global_load_balancer",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g CISGenerator) loadGlobalBalancerPool(crn, pID, pName string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:%s", pID, crn),
		normalizeResourceName(pName, false),
		"ibm_cis_origin_pool",
		g.ProviderName,
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g CISGenerator) loadGlobalBalancerMonitor(crn, gblmID, port string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:%s", gblmID, crn),
		normalizeResourceName("ibm_cis_healthcheck", false),
		"ibm_cis_healthcheck",
		"ibm",
		map[string]string{
			"port": port,
		},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

// skipUnavailable tolerates features that need a higher CIS plan. CIS answers
// those with 403, exactly like a missing permission, so a type that was
// selected explicitly must stop the import.
func (g CISGenerator) skipUnavailable(resourceType string, response *core.DetailedResponse, err error) error {
	if err == nil {
		return nil
	}
	if response == nil || response.StatusCode != http.StatusForbidden && response.StatusCode != http.StatusNotFound ||
		slices.ContainsFunc(g.Filter, func(f terraformutils.ResourceFilter) bool { return f.ServiceName == resourceType }) {
		return fmt.Errorf("list ibm_%s: %w", resourceType, err)
	}
	log.Printf("Skipping ibm_%s: not included in the CIS plan, or the API key lacks permission to read it", resourceType)
	reason := importreport.ReasonPermission
	if response.StatusCode == http.StatusNotFound {
		reason = importreport.ReasonUnavailable
	}
	g.CountUnread(reason, "ibm_"+resourceType)
	return nil
}

func (g CISGenerator) loadRateLimit(crn, dID, rID string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:%s:%s", rID, dID, crn),
		normalizeResourceName("ibm_cis_rate_limit", false),
		"ibm_cis_rate_limit",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g CISGenerator) loadEdgeFunctionAction(crn, dID, actionID string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:%s:%s", actionID, dID, crn),
		normalizeResourceName("ibm_cis_edge_functions_action", false),
		"ibm_cis_edge_functions_action",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g CISGenerator) loadEdgeFunctionTrigger(crn, dID, triggerID string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:%s:%s", triggerID, dID, crn),
		normalizeResourceName("ibm_cis_edge_functions_trigger", false),
		"ibm_cis_edge_functions_trigger",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g CISGenerator) loadWafRulePackage(crn, dID, pkgID, actionMode, sensitivity string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:%s:%s", pkgID, dID, crn),
		normalizeResourceName("ibm_cis_waf_package", false),
		"ibm_cis_waf_package",
		"ibm",
		map[string]string{
			"action_mode": actionMode,
			"sensitivity": sensitivity,
		},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g CISGenerator) loadWafGroups(crn, dID, pkgID, grpID string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:%s:%s:%s", grpID, pkgID, dID, crn),
		normalizeResourceName("ibm_cis_waf_group", false),
		"ibm_cis_waf_group",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g CISGenerator) loadPageRule(crn, dID, ruleID string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:%s:%s", ruleID, dID, crn),
		normalizeResourceName("ibm_cis_page_rule", false),
		"ibm_cis_page_rule",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g CISGenerator) loadCustomPage(crn, dID, cpID, url string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:%s:%s", cpID, dID, crn),
		normalizeResourceName("ibm_cis_custom_page", false),
		"ibm_cis_custom_page",
		"ibm",
		map[string]string{
			"url": url,
		},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g CISGenerator) loadRangeApp(crn, dID, appID string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:%s:%s", appID, dID, crn),
		normalizeResourceName("ibm_cis_range_app", false),
		"ibm_cis_range_app",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g CISGenerator) loadSSLCertificates(crn, dID, cID string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:%s:%s", cID, dID, crn),
		normalizeResourceName("ibm_cis_certificate_order", false),
		"ibm_cis_certificate_order",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g CISGenerator) loadCISRouting(crn, dID string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:%s", dID, crn),
		normalizeResourceName("ibm_cis_routing", false),
		"ibm_cis_routing",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g CISGenerator) loadCacheSettings(crn, dID string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:%s", dID, crn),
		normalizeResourceName("ibm_cis_cache_settings", false),
		"ibm_cis_cache_settings",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g CISGenerator) loadTLSSettings(crn, dID string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:%s", dID, crn),
		normalizeResourceName("ibm_cis_tls_settings", false),
		"ibm_cis_tls_settings",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g CISGenerator) loadFilters(crn, dID, fID string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s:%s:%s", fID, dID, crn),
		normalizeResourceName("ibm_cis_filter", false),
		"ibm_cis_filter",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

// InitResources ..
func (g *CISGenerator) InitResources() error {
	bmxConfig := &bluemix.Config{
		BluemixAPIKey: os.Getenv("IC_API_KEY"),
	}

	sess, err := session.New(bmxConfig)
	if err != nil {
		return err
	}

	err = authenticateAPIKey(sess)
	if err != nil {
		return err
	}

	bluemixToken := ""
	if strings.HasPrefix(sess.Config.IAMAccessToken, "Bearer") {
		bluemixToken = sess.Config.IAMAccessToken[7:len(sess.Config.IAMAccessToken)]
	} else {
		bluemixToken = sess.Config.IAMAccessToken
	}

	cisInstances, err := serviceInstances(sess, "internet-svcs")
	if err != nil {
		return err
	}

	return g.addInstances(envFallBack([]string{"IBMCLOUD_CIS_API_ENDPOINT"}, "https://api.cis.cloud.ibm.com"), bluemixToken, cisInstances)
}

func (g *CISGenerator) addInstances(endpoint, bluemixToken string, cisInstances []models.ServiceInstanceV2) error {
	// CIS returns 20 or 50 items by default. Only zones and DNS records allow
	// more than 100.
	perPage, maxPerPage := int64(100), int64(1000)
	for _, c := range cisInstances {
		// Instance
		crn := c.Crn.String()
		g.Resources = append(g.Resources, g.loadInstances(crn, c.Name, c.ResourceGroupID))
		instance := parentID("ibm_cis", crn)

		var cisDependsOn []string
		cisDependsOn = append(cisDependsOn,
			instance)

		// Domain
		zoneOpts := &zonesv1.ZonesV1Options{
			URL: endpoint,
			Authenticator: &core.BearerTokenAuthenticator{
				BearerToken: bluemixToken,
			},
			Crn: &crn,
		}

		zService, err := zonesv1.NewZonesV1(zoneOpts)
		if err != nil {
			return err
		}
		zService.EnableRetries(readRetries, longestRetryWait)

		zones, err := cisPages(func(number int64) (page[zonesv1.ZoneDetails], error) {
			list, _, err := zService.ListZones(&zonesv1.ListZonesOptions{Page: &number, PerPage: &maxPerPage})
			if err != nil || list == nil {
				return page[zonesv1.ZoneDetails]{}, pageError(err)
			}
			if list.ResultInfo == nil {
				return page[zonesv1.ZoneDetails]{}, fmt.Errorf("missing page information")
			}
			info := list.ResultInfo
			return cisPage(list.Result, number, info.Page, info.Count, info.TotalCount)
		}, func(item *zonesv1.ZoneDetails) *string { return item.ID })
		if err != nil {
			return err
		}

		rulesetService, err := core.NewBaseService(&core.ServiceOptions{
			URL:           endpoint,
			Authenticator: &core.BearerTokenAuthenticator{BearerToken: bluemixToken},
		})
		if err != nil {
			return err
		}
		rulesetService.EnableRetries(readRetries, longestRetryWait)
		instanceScope := &cisScope{service: rulesetService, crn: crn, name: c.Name, dependsOn: cisDependsOn, seen: map[string]bool{}}
		rulesets, err := g.readRulesets(instanceScope)
		if err != nil {
			return err
		}
		if err := g.addRulesets(instanceScope, rulesets, func(*cisRuleset, *cisRule) bool { return false }); err != nil {
			return err
		}

		// Origin pool
		gblOpts := &globalloadbalancerpoolsv0.GlobalLoadBalancerPoolsV0Options{
			URL:           endpoint,
			Authenticator: &core.BearerTokenAuthenticator{BearerToken: bluemixToken},
			Crn:           &crn,
		}

		gblService, err := globalloadbalancerpoolsv0.NewGlobalLoadBalancerPoolsV0(gblOpts)
		if err != nil {
			return err
		}
		gblService.EnableRetries(readRetries, longestRetryWait)

		gblPoolList, _, err := gblService.ListAllLoadBalancerPools(&globalloadbalancerpoolsv0.ListAllLoadBalancerPoolsOptions{})
		if err != nil {
			return err
		}
		if gblPoolList == nil {
			return fmt.Errorf("empty CIS list response")
		}
		if info := gblPoolList.ResultInfo; info != nil {
			if err := checkCISCount(len(gblPoolList.Result), info.Count, info.TotalCount); err != nil {
				return err
			}
		}

		for _, gbl := range gblPoolList.Result {
			if gbl.ID != nil {
				g.Resources = append(g.Resources, g.loadGlobalBalancerPool(crn, *gbl.ID, *gbl.Name, cisDependsOn))
			}
		}

		// Health Monitor
		gblmOpts := &globalloadbalancermonitorv1.GlobalLoadBalancerMonitorV1Options{
			URL:           endpoint,
			Authenticator: &core.BearerTokenAuthenticator{BearerToken: bluemixToken},
			Crn:           &crn,
		}

		gblmService, err := globalloadbalancermonitorv1.NewGlobalLoadBalancerMonitorV1(gblmOpts)
		if err != nil {
			return err
		}
		gblmService.EnableRetries(readRetries, longestRetryWait)

		gblmList, _, err := gblmService.ListAllLoadBalancerMonitors(&globalloadbalancermonitorv1.ListAllLoadBalancerMonitorsOptions{})
		if err != nil {
			return err
		}
		if gblmList == nil {
			return fmt.Errorf("empty CIS list response")
		}
		if info := gblmList.ResultInfo; info != nil {
			if err := checkCISCount(len(gblmList.Result), info.Count, info.TotalCount); err != nil {
				return err
			}
		}

		for _, gblm := range gblmList.Result {
			if gblm.Port != nil {
				port := strconv.FormatInt(*gblm.Port, 10)
				g.Resources = append(g.Resources, g.loadGlobalBalancerMonitor(crn, *gblm.ID, port, cisDependsOn))
			}
		}

		for _, z := range zones {
			var domainDependsOn []string
			domainDependsOn = append(domainDependsOn,
				instance)

			g.Resources = append(g.Resources, g.loadDomains(crn, *z.ID, domainDependsOn))
			zone := parentID("ibm_cis_domain", *z.ID+":"+crn)
			domainDependsOn = append(domainDependsOn,
				zone)

			// DNS Record
			zoneID := *z.ID
			dnsOpts := &dnsrecordsv1.DnsRecordsV1Options{
				URL: endpoint,
				Authenticator: &core.BearerTokenAuthenticator{
					BearerToken: bluemixToken,
				},
				Crn:            &crn,
				ZoneIdentifier: &zoneID,
			}

			// Domain Setting
			g.Resources = append(g.Resources, g.loadDomainSettings(crn, *z.ID, domainDependsOn))

			// DNS Records
			dnsService, err := dnsrecordsv1.NewDnsRecordsV1(dnsOpts)
			if err != nil {
				return err
			}
			dnsService.EnableRetries(readRetries, longestRetryWait)

			dnsRecords, err := cisPages(func(number int64) (page[dnsrecordsv1.DnsrecordDetails], error) {
				list, _, err := dnsService.ListAllDnsRecords(&dnsrecordsv1.ListAllDnsRecordsOptions{Page: &number, PerPage: &maxPerPage})
				if err != nil || list == nil {
					return page[dnsrecordsv1.DnsrecordDetails]{}, pageError(err)
				}
				if list.ResultInfo == nil {
					return page[dnsrecordsv1.DnsrecordDetails]{}, fmt.Errorf("missing page information")
				}
				info := list.ResultInfo
				return cisPage(list.Result, number, info.Page, info.Count, info.TotalCount)
			}, func(item *dnsrecordsv1.DnsrecordDetails) *string { return item.ID })
			if err != nil {
				return err
			}

			zoneScope := &cisScope{service: rulesetService, crn: crn, zone: zoneID, name: zoneID, dependsOn: domainDependsOn, seen: instanceScope.seen}
			zoneRulesets, err := g.readRulesets(zoneScope)
			if err != nil {
				return err
			}

			if err := g.addWAFPackages(endpoint, bluemixToken, crn, zoneID, migratedCISWAF(zoneRulesets), domainDependsOn); err != nil {
				return err
			}

			// Rate Limit
			rateLimitPoolOpts := &zoneratelimitsv1.ZoneRateLimitsV1Options{
				URL:            endpoint,
				Authenticator:  &core.BearerTokenAuthenticator{BearerToken: bluemixToken},
				Crn:            &crn,
				ZoneIdentifier: &zoneID,
			}

			rateLimitService, err := zoneratelimitsv1.NewZoneRateLimitsV1(rateLimitPoolOpts)
			if err != nil {
				return err
			}
			rateLimitService.EnableRetries(readRetries, longestRetryWait)
			var response *core.DetailedResponse
			rateLimits, err := cisPages(func(number int64) (page[zoneratelimitsv1.RatelimitObject], error) {
				list, current, err := rateLimitService.ListAllZoneRateLimits(&zoneratelimitsv1.ListAllZoneRateLimitsOptions{Page: &number, PerPage: &perPage})
				if number == 1 { // A later refusal is not a missing feature.
					response = current
				}
				if err != nil || list == nil {
					return page[zoneratelimitsv1.RatelimitObject]{}, pageError(err)
				}
				if list.ResultInfo == nil {
					return page[zoneratelimitsv1.RatelimitObject]{}, fmt.Errorf("missing page information")
				}
				info := list.ResultInfo
				return cisPage(list.Result, number, info.Page, info.Count, info.TotalCount)
			}, func(item *zoneratelimitsv1.RatelimitObject) *string { return item.ID })
			if err := g.skipUnavailable("cis_rate_limit", response, err); err != nil {
				return err
			}

			g.addRateLimits(zoneScope, rateLimits, zoneRulesets)

			// Firewall -  Lockdown
			firewallOpts := &zonelockdownv1.ZoneLockdownV1Options{
				URL: endpoint,
				Authenticator: &core.BearerTokenAuthenticator{
					BearerToken: bluemixToken,
				},
				Crn:            &crn,
				ZoneIdentifier: &zoneID,
			}

			fService, err := zonelockdownv1.NewZoneLockdownV1(firewallOpts)
			if err != nil {
				return err
			}
			fService.EnableRetries(readRetries, longestRetryWait)

			lockdowns, err := cisPages(func(number int64) (page[zonelockdownv1.LockdownObject], error) {
				list, _, err := fService.ListAllZoneLockownRules(&zonelockdownv1.ListAllZoneLockownRulesOptions{Page: &number, PerPage: &perPage})
				if err != nil || list == nil {
					return page[zonelockdownv1.LockdownObject]{}, pageError(err)
				}
				if list.ResultInfo == nil {
					return page[zonelockdownv1.LockdownObject]{}, fmt.Errorf("missing page information")
				}
				info := list.ResultInfo
				return cisPage(list.Result, number, info.Page, info.Count, info.TotalCount)
			}, func(item *zonelockdownv1.LockdownObject) *string { return item.ID })
			if err != nil {
				return err
			}

			for _, f := range lockdowns {
				g.Resources = append(g.Resources, g.loadFirewall(crn, *z.ID, *f.ID, "lockdowns", domainDependsOn))
			}

			// Firewall -  AccessRules
			firewallAccessOpts := &zonefirewallaccessrulesv1.ZoneFirewallAccessRulesV1Options{
				URL: endpoint,
				Authenticator: &core.BearerTokenAuthenticator{
					BearerToken: bluemixToken,
				},
				Crn:            &crn,
				ZoneIdentifier: &zoneID,
			}

			fAccessService, err := zonefirewallaccessrulesv1.NewZoneFirewallAccessRulesV1(firewallAccessOpts)
			if err != nil {
				return err
			}
			fAccessService.EnableRetries(readRetries, longestRetryWait)

			accessRules, err := cisPages(func(number int64) (page[zonefirewallaccessrulesv1.ZoneAccessRuleObject], error) {
				list, _, err := fAccessService.ListAllZoneAccessRules(&zonefirewallaccessrulesv1.ListAllZoneAccessRulesOptions{Page: &number, PerPage: &perPage})
				if err != nil || list == nil {
					return page[zonefirewallaccessrulesv1.ZoneAccessRuleObject]{}, pageError(err)
				}
				if list.ResultInfo == nil {
					return page[zonefirewallaccessrulesv1.ZoneAccessRuleObject]{}, fmt.Errorf("missing page information")
				}
				info := list.ResultInfo
				return cisPage(list.Result, number, info.Page, info.Count, info.TotalCount)
			}, func(item *zonefirewallaccessrulesv1.ZoneAccessRuleObject) *string { return item.ID })
			if err != nil {
				return err
			}

			for _, f := range accessRules {
				if f.Configuration.Target != nil {
					g.Resources = append(g.Resources, g.loadFirewall(crn, *z.ID, *f.ID, "access_rules", domainDependsOn))
				}
			}

			// Useragent blocking rules
			firewallUAOpts := &useragentblockingrulesv1.UserAgentBlockingRulesV1Options{
				URL: endpoint,
				Authenticator: &core.BearerTokenAuthenticator{
					BearerToken: bluemixToken,
				},
				Crn:            &crn,
				ZoneIdentifier: &zoneID,
			}

			fUAService, err := useragentblockingrulesv1.NewUserAgentBlockingRulesV1(firewallUAOpts)
			if err != nil {
				return err
			}
			fUAService.EnableRetries(readRetries, longestRetryWait)

			userAgentRules, err := cisPages(func(number int64) (page[useragentblockingrulesv1.UseragentRuleObject], error) {
				list, _, err := fUAService.ListAllZoneUserAgentRules(&useragentblockingrulesv1.ListAllZoneUserAgentRulesOptions{Page: &number, PerPage: &perPage})
				if err != nil || list == nil {
					return page[useragentblockingrulesv1.UseragentRuleObject]{}, pageError(err)
				}
				if list.ResultInfo == nil {
					return page[useragentblockingrulesv1.UseragentRuleObject]{}, fmt.Errorf("missing page information")
				}
				info := list.ResultInfo
				return cisPage(list.Result, number, info.Page, info.Count, info.TotalCount)
			}, func(item *useragentblockingrulesv1.UseragentRuleObject) *string { return item.ID })
			if err != nil {
				return err
			}

			for _, f := range userAgentRules {
				if f.Configuration.Target != nil {
					g.Resources = append(g.Resources, g.loadFirewall(crn, *z.ID, *f.ID, "ua_rules", domainDependsOn))
				}
			}

			// IBM Network CIS Edge Function Action & Triggers
			cisEdgeFunctionOpt := &edgefunctionsapiv1.EdgeFunctionsApiV1Options{
				URL: endpoint,
				Authenticator: &core.BearerTokenAuthenticator{
					BearerToken: bluemixToken,
				},
				Crn:            &crn,
				ZoneIdentifier: &zoneID,
			}

			cisEdgeFunctionClient, err := edgefunctionsapiv1.NewEdgeFunctionsApiV1(cisEdgeFunctionOpt)
			if err != nil {
				return err
			}
			cisEdgeFunctionClient.EnableRetries(readRetries, longestRetryWait)
			edgeActionResonse, _, err := cisEdgeFunctionClient.ListEdgeFunctionsActions(&edgefunctionsapiv1.ListEdgeFunctionsActionsOptions{})
			if err != nil {
				return err
			}

			// Several routes in a zone can refer to the same script. Import
			// the action once and keep every route's dependency on it.
			actions := make(map[string][]string)
			for _, script := range edgeActionResonse.Result {
				for _, route := range script.Routes {
					if route.Script == nil || route.ID == nil {
						return fmt.Errorf("incomplete CIS route in zone %s", zoneID)
					}
					deps := actions[*route.Script]
					if deps == nil {
						action := g.loadEdgeFunctionAction(crn, zoneID, *route.Script, domainDependsOn)
						g.Resources = append(g.Resources, action)
						deps = makeDependsOn(domainDependsOn, parentID(action.InstanceInfo.Type, action.InstanceState.ID))
						actions[*route.Script] = deps
					}
					g.Resources = append(g.Resources, g.loadEdgeFunctionTrigger(crn, zoneID, *route.ID, deps))
				}
			}

			// Range app
			rangeAppOpt := &rangeapplicationsv1.RangeApplicationsV1Options{
				URL: endpoint,
				Authenticator: &core.BearerTokenAuthenticator{
					BearerToken: bluemixToken,
				},
				Crn:            &crn,
				ZoneIdentifier: &zoneID,
			}

			rangeAppClient, err := rangeapplicationsv1.NewRangeApplicationsV1(rangeAppOpt)
			if err != nil {
				return err
			}
			rangeAppClient.EnableRetries(readRetries, longestRetryWait)
			apps, err := cisPages(func(number int64) (page[rangeapplicationsv1.RangeApplicationObject], error) {
				list, current, err := rangeAppClient.ListRangeApps(&rangeapplicationsv1.ListRangeAppsOptions{Page: &number, PerPage: &perPage})
				if number == 1 {
					response = current
				}
				if err != nil || list == nil {
					return page[rangeapplicationsv1.RangeApplicationObject]{}, pageError(err)
				}
				return page[rangeapplicationsv1.RangeApplicationObject]{items: list.Result}, nil
			}, func(item *rangeapplicationsv1.RangeApplicationObject) *string { return item.ID })
			if err := g.skipUnavailable("cis_range_app", response, err); err != nil {
				return err
			}
			for _, app := range apps {
				g.Resources = append(g.Resources, g.loadRangeApp(crn, *z.ID, *app.ID, domainDependsOn))
			}

			// Page Rules
			pageRueleOpt := &pageruleapiv1.PageRuleApiV1Options{
				URL: endpoint,
				Authenticator: &core.BearerTokenAuthenticator{
					BearerToken: bluemixToken,
				},
				Crn:    &crn,
				ZoneID: &zoneID,
			}

			pageRuleClient, err := pageruleapiv1.NewPageRuleApiV1(pageRueleOpt)
			if err != nil {
				return err
			}
			pageRuleClient.EnableRetries(readRetries, longestRetryWait)
			pageRuleList, _, err := pageRuleClient.ListPageRules(&pageruleapiv1.ListPageRulesOptions{})
			if err != nil {
				return err
			}

			for _, p := range pageRuleList.Result {
				g.Resources = append(g.Resources, g.loadPageRule(crn, *z.ID, *p.ID, domainDependsOn))
			}

			// Custom Page
			customPageOpt := &custompagesv1.CustomPagesV1Options{
				URL: endpoint,
				Authenticator: &core.BearerTokenAuthenticator{
					BearerToken: bluemixToken,
				},
				Crn:            &crn,
				ZoneIdentifier: &zoneID,
			}

			customPageClient, err := custompagesv1.NewCustomPagesV1(customPageOpt)
			if err != nil {
				return err
			}
			customPageClient.EnableRetries(readRetries, longestRetryWait)
			customPageList, _, err := customPageClient.ListInstanceCustomPages(&custompagesv1.ListInstanceCustomPagesOptions{})
			if err != nil {
				return err
			}
			if customPageList == nil {
				return fmt.Errorf("empty CIS list response")
			}
			if info := customPageList.ResultInfo; info != nil {
				if err := checkCISCount(len(customPageList.Result), info.Count, info.TotalCount); err != nil {
					return err
				}
			}

			for _, cp := range customPageList.Result {
				if cp.URL != nil {
					g.Resources = append(g.Resources, g.loadCustomPage(crn, *z.ID, *cp.ID, *cp.URL, domainDependsOn))
				}
			}

			// SSL Certificate - order
			sslOpt := &sslcertificateapiv1.SslCertificateApiV1Options{
				URL: endpoint,
				Authenticator: &core.BearerTokenAuthenticator{
					BearerToken: bluemixToken,
				},
				Crn:            &crn,
				ZoneIdentifier: &zoneID,
			}
			sslClient, err := sslcertificateapiv1.NewSslCertificateApiV1(sslOpt)
			if err != nil {
				return err
			}
			sslClient.EnableRetries(readRetries, longestRetryWait)
			sslList, _, err := sslClient.ListCertificates(&sslcertificateapiv1.ListCertificatesOptions{})
			if err != nil {
				return err
			}
			if sslList == nil {
				return fmt.Errorf("empty CIS list response")
			}
			if info := sslList.ResultInfo; info != nil {
				if err := checkCISCount(len(sslList.Result), info.Count, info.TotalCount); err != nil {
					return err
				}
			}
			for _, cert := range sslList.Result {
				g.Resources = append(g.Resources, g.loadSSLCertificates(crn, *z.ID, *cert.ID, domainDependsOn))
			}

			// routingv1
			routingOpt := &routingv1.RoutingV1Options{
				URL: endpoint,
				Authenticator: &core.BearerTokenAuthenticator{
					BearerToken: bluemixToken,
				},
				Crn:            &crn,
				ZoneIdentifier: &zoneID,
			}

			routingClient, err := routingv1.NewRoutingV1(routingOpt)
			if err != nil {
				return err
			}
			routingClient.EnableRetries(readRetries, longestRetryWait)

			routingList, response, err := routingClient.GetSmartRouting(&routingv1.GetSmartRoutingOptions{})
			if err := g.skipUnavailable("cis_routing", response, err); err != nil {
				return err
			}

			if routingList != nil {
				g.Resources = append(g.Resources, g.loadCISRouting(crn, *z.ID, domainDependsOn))
			}

			// Filters
			filterOpts := &filtersv1.FiltersV1Options{
				URL: endpoint,
				Authenticator: &core.BearerTokenAuthenticator{
					BearerToken: bluemixToken,
				},
			}

			filterClient, err := filtersv1.NewFiltersV1(filterOpts)
			if err != nil {
				return err
			}
			filterClient.EnableRetries(readRetries, longestRetryWait)

			filterList, response, err := filterClient.ListAllFilters(&filtersv1.ListAllFiltersOptions{
				Crn:            &crn,
				ZoneIdentifier: &zoneID,
				XAuthUserToken: &bluemixToken,
			})
			var filters []filtersv1.FilterObject
			switch {
			case err != nil:
				if err := g.skipRefused(response, err, false, "cis_filter"); err != nil {
					return err
				}
			case filterList == nil:
				return fmt.Errorf("empty CIS list response")
			default:
				if info := filterList.ResultInfo; info != nil {
					if err := checkCISCount(len(filterList.Result), info.Count, info.TotalCount); err != nil {
						return err
					}
				}
				filters = filterList.Result
			}
			if err := g.addFiltersAndRulesets(zoneScope, filters, zoneRulesets); err != nil {
				return err
			}

			// Cache Settings
			g.Resources = append(g.Resources, g.loadCacheSettings(crn, *z.ID, domainDependsOn))

			// TLS Settings
			g.Resources = append(g.Resources, g.loadTLSSettings(crn, *z.ID, domainDependsOn))

			for _, d := range dnsRecords {
				g.Resources = append(g.Resources, g.loadDNSRecords(crn, *z.ID, *d.ID, domainDependsOn))
			}

			// Global Load Balancer
			gblSetttingOpts := &globalloadbalancerv1.GlobalLoadBalancerV1Options{
				URL: endpoint,
				Authenticator: &core.BearerTokenAuthenticator{
					BearerToken: bluemixToken,
				},
				Crn:            &crn,
				ZoneIdentifier: &zoneID,
			}

			gblService, err := globalloadbalancerv1.NewGlobalLoadBalancerV1(gblSetttingOpts)
			if err != nil {
				return err
			}
			gblService.EnableRetries(readRetries, longestRetryWait)

			gblList, _, err := gblService.ListAllLoadBalancers(&globalloadbalancerv1.ListAllLoadBalancersOptions{})
			if err != nil {
				return err
			}
			if gblList == nil {
				return fmt.Errorf("empty CIS list response")
			}
			if info := gblList.ResultInfo; info != nil {
				if err := checkCISCount(len(gblList.Result), info.Count, info.TotalCount); err != nil {
					return err
				}
			}

			for _, gb := range gblList.Result {
				g.Resources = append(g.Resources, g.loadGlobalBalancer(crn, *z.ID, *gb.ID, domainDependsOn))
			}
		}
	}

	return g.finishInventory()
}

// addWAFPackages imports the WAF settings of a domain that does not use managed
// rules yet.
func (g *CISGenerator) addWAFPackages(endpoint, token, crn, zoneID string, migrated bool, dependsOn []string) error {
	perPage := int64(100)
	authenticator := &core.BearerTokenAuthenticator{BearerToken: token}
	packages, err := wafrulepackagesapiv1.NewWafRulePackagesApiV1(&wafrulepackagesapiv1.WafRulePackagesApiV1Options{
		URL: endpoint, Authenticator: authenticator, Crn: &crn, ZoneID: &zoneID,
	})
	if err != nil {
		return err
	}
	packages.EnableRetries(readRetries, longestRetryWait)
	groups, err := wafrulegroupsapiv1.NewWafRuleGroupsApiV1(&wafrulegroupsapiv1.WafRuleGroupsApiV1Options{
		URL: endpoint, Authenticator: authenticator, Crn: &crn, ZoneID: &zoneID,
	})
	if err != nil {
		return err
	}
	groups.EnableRetries(readRetries, longestRetryWait)
	var response *core.DetailedResponse
	listed, err := cisPages(func(number int64) (page[wafrulepackagesapiv1.WafPackagesResponseResultItem], error) {
		list, current, err := packages.ListWafPackages(&wafrulepackagesapiv1.ListWafPackagesOptions{Page: &number, PerPage: &perPage})
		if number == 1 { // A later refusal is not a missing feature.
			response = current
		}
		if err != nil || list == nil {
			return page[wafrulepackagesapiv1.WafPackagesResponseResultItem]{}, pageError(err)
		}
		if list.ResultInfo == nil {
			return page[wafrulepackagesapiv1.WafPackagesResponseResultItem]{}, fmt.Errorf("missing page information")
		}
		info := list.ResultInfo
		return cisPage(list.Result, number, info.Page, info.Count, info.TotalCount)
	}, func(item *wafrulepackagesapiv1.WafPackagesResponseResultItem) *string { return item.ID })
	if err != nil {
		return g.skipRefused(response, err, migrated, "cis_waf_package", "cis_waf_group")
	}

	for _, item := range listed {
		wafPackage, response, err := packages.GetWafPackage(&wafrulepackagesapiv1.GetWafPackageOptions{PackageID: item.ID})
		if err != nil {
			if err := g.skipRefused(response, err, migrated, "cis_waf_package", "cis_waf_group"); err != nil {
				return err
			}
			continue
		}
		if wafPackage.Result == nil || wafPackage.Result.ActionMode == nil {
			continue
		}
		id := *wafPackage.Result.ID
		g.Resources = append(g.Resources, g.loadWafRulePackage(crn, zoneID, id, *wafPackage.Result.ActionMode, *wafPackage.Result.Sensitivity, dependsOn))

		wafGroups, err := cisPages(func(number int64) (page[wafrulegroupsapiv1.WafRuleProperties], error) {
			list, current, err := groups.ListWafRuleGroups(&wafrulegroupsapiv1.ListWafRuleGroupsOptions{PkgID: &id, Page: &number, PerPage: &perPage})
			if number == 1 {
				response = current
			}
			if err != nil || list == nil {
				return page[wafrulegroupsapiv1.WafRuleProperties]{}, pageError(err)
			}
			if list.ResultInfo == nil {
				return page[wafrulegroupsapiv1.WafRuleProperties]{}, fmt.Errorf("missing page information")
			}
			info := list.ResultInfo
			return cisPage(list.Result, number, info.Page, info.Count, info.TotalCount)
		}, func(item *wafrulegroupsapiv1.WafRuleProperties) *string { return item.ID })
		if err := g.skipRefused(response, err, migrated, "cis_waf_group"); err != nil {
			return err
		}
		for _, group := range wafGroups {
			g.Resources = append(g.Resources, g.loadWafGroups(crn, zoneID, id, *group.ID, dependsOn))
		}
	}
	return nil
}

// addRateLimits decides who owns the rate limits of a domain. CIS upgraded the
// old ones to rules, and nothing links the two forms. The rules win unless the
// user selects an old object by ID.
func (g *CISGenerator) addRateLimits(s *cisScope, limits []zoneratelimitsv1.RatelimitObject, rulesets []cisRuleset) {
	upgraded := slices.ContainsFunc(rulesets, func(ruleset cisRuleset) bool {
		return ruleset.Phase == cisRateLimits && slices.ContainsFunc(ruleset.rules, func(rule cisRule) bool { return rule.supported })
	})
	resources := make([]terraformutils.Resource, len(limits))
	for i, limit := range limits {
		resources[i] = g.loadRateLimit(s.crn, s.zone, *limit.ID, s.dependsOn)
		s.oldLimits = s.oldLimits || g.selectsID("cis_rate_limit", resources[i])
	}
	if upgraded && !s.oldLimits {
		for _, resource := range resources {
			g.CountSkipped(importreport.ReasonDuplicate, "ibm_cis_rate_limit", resource.InstanceState.ID)
		}
		return
	}
	g.Resources = append(g.Resources, resources...)
}

// addFiltersAndRulesets decides who owns a custom rule. After the migration to
// rulesets, CIS still returns a filter with the same expression for each one.
// The ruleset has the whole rule, so it wins unless the user selects the old
// object by ID.
func (g *CISGenerator) addFiltersAndRulesets(s *cisScope, filters []filtersv1.FilterObject, rulesets []cisRuleset) error {
	converted, owned := map[string]bool{}, map[string]bool{}
	for _, ruleset := range rulesets {
		if ruleset.Phase == cisCustomRules {
			for _, rule := range ruleset.rules {
				if rule.supported {
					converted[rule.Expression] = true
				}
			}
		}
	}
	for _, filter := range filters {
		resource := g.loadFilters(s.crn, s.zone, *filter.ID, s.dependsOn)
		if filter.Expression != nil && converted[*filter.Expression] {
			if g.selects(cisRulesetTypes...) || !g.selectsID("cis_filter", resource) {
				g.CountSkipped(importreport.ReasonDuplicate, "ibm_cis_filter", s.id(*filter.ID))
				continue
			}
			owned[*filter.Expression] = true
		}
		g.Resources = append(g.Resources, resource)
	}
	return g.addRulesets(s, rulesets, func(ruleset *cisRuleset, rule *cisRule) bool {
		return ruleset.Phase == cisCustomRules && owned[rule.Expression] || ruleset.Phase == cisRateLimits && s.oldLimits
	})
}

func makeDependsOn(dependsOn []string, resource string) []string {
	return append(slices.Clip(dependsOn), resource)
}
