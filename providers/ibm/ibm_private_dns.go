// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"
	"strings"

	"github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/models"
	"github.com/IBM-Cloud/bluemix-go/session"
	"github.com/IBM/go-sdk-core/v5/core"
	dns "github.com/IBM/networking-go-sdk/dnssvcsv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// privateDNSTemplateGenerator ...
type privateDNSTemplateGenerator struct {
	IBMService
}

// loadPrivateDNS ...
func (g privateDNSTemplateGenerator) loadPrivateDNS(pDNSID, pDNSName, resGrpID string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		pDNSID,
		normalizeResourceName(pDNSName, false),
		"ibm_resource_instance",
		"ibm",
		map[string]string{
			"resource_group_id": resGrpID,
		},
		[]string{},
		map[string]interface{}{})
	return resource
}

// loadPrivateDNSZone ...
func (g privateDNSTemplateGenerator) loadPrivateDNSZone(pDNSGuid string, zoneID string, dependsOn []string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s", pDNSGuid, zoneID),
		normalizeResourceName("ibm_dns_zone", false),
		"ibm_dns_zone",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resources
}

// loadPrivateDNSPermittedNetwork ...
func (g privateDNSTemplateGenerator) loadPrivateDNSPermittedNetwork(pDNSGuid string, zoneID string, permittedNetworkID string, dependsOn []string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s/%s", pDNSGuid, zoneID, permittedNetworkID),
		normalizeResourceName("ibm_dns_permitted_network", false),
		"ibm_dns_permitted_network",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resources
}

// loadPrivateDNSResourceRecord ...
func (g privateDNSTemplateGenerator) loadPrivateDNSResourceRecord(pDNSGuid, zoneID, recordID, recordName string, dependsOn []string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s/%s", pDNSGuid, zoneID, recordID),
		normalizeResourceName(recordName, false),
		"ibm_dns_resource_record",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resources
}

// loadPrivateDNSGLBMonitor ...
func (g privateDNSTemplateGenerator) loadPrivateDNSGLBMonitor(pDNSGuid, monitorID, monitorName string, dependsOn []string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s", pDNSGuid, monitorID),
		normalizeResourceName(monitorName, false),
		"ibm_dns_glb_monitor",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resources
}

// loadPrivateDNSGLBPool ...
func (g privateDNSTemplateGenerator) loadPrivateDNSGLBPool(pDNSGuid, poolID, poolName string, dependsOn []string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s", pDNSGuid, poolID),
		normalizeResourceName(poolName, false),
		"ibm_dns_glb_pool",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resources
}

// loadPrivateDNSGLB ...
func (g privateDNSTemplateGenerator) loadPrivateDNSGLB(pDNSGuid, zoneID, lbID, lbName string, dependsOn []string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s/%s", pDNSGuid, zoneID, lbID),
		normalizeResourceName(lbName, false),
		"ibm_dns_glb",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resources
}

// InitResources ...
func (g *privateDNSTemplateGenerator) InitResources() error {
	region := g.Args["region"].(string)
	bmxConfig := &bluemix.Config{
		BluemixAPIKey: os.Getenv("IC_API_KEY"),
		Region:        region,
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

	pDNSInstances, err := serviceInstances(sess, "dns-svcs")
	if err != nil {
		return err
	}

	return g.addInstances(envFallBack([]string{"IBMCLOUD_PRIVATE_DNS_API_ENDPOINT"}, "https://api.dns-svcs.cloud.ibm.com/v1"), bluemixToken, pDNSInstances)
}

func (g *privateDNSTemplateGenerator) addInstances(endpoint, bluemixToken string, pDNSInstances []models.ServiceInstanceV2) error {
	for _, instance := range pDNSInstances {
		instanceID := instance.ID
		instanceGUID := instance.Guid
		// Instance
		g.Resources = append(g.Resources, g.loadPrivateDNS(instanceID, instance.Name, instance.ResourceGroupID))
		pDNSDependsOn := []string{parentID("ibm_resource_instance", instanceID)}

		// Zones
		zoneOpts := &dns.DnsSvcsV1Options{
			URL: endpoint,
			Authenticator: &core.BearerTokenAuthenticator{
				BearerToken: bluemixToken,
			},
		}

		zService, err := dns.NewDnsSvcsV1(zoneOpts)
		if err != nil {
			return err
		}
		zService.EnableRetries(readRetries, longestRetryWait)
		zones, err := dnsPages(func(offset *int64) (page[dns.Dnszone], error) {
			list, _, err := zService.ListDnszones(&dns.ListDnszonesOptions{InstanceID: &instanceGUID, Offset: offset})
			if err != nil || list == nil {
				return page[dns.Dnszone]{}, pageError(err)
			}
			return dnsPage(list.Dnszones, list.Next, offset, list.Offset, list.Count, list.TotalCount)
		}, func(item *dns.Dnszone) *string { return item.ID })
		if err != nil {
			return fmt.Errorf("error Listing Zones %w", err)
		}
		for _, zone := range zones {
			zoneID := *zone.ID
			g.Resources = append(g.Resources, g.loadPrivateDNSZone(instanceGUID, zoneID, pDNSDependsOn))
			domainDependsOn := makeDependsOn(pDNSDependsOn, parentID("ibm_dns_zone", instanceGUID+"/"+zoneID))

			// Permitted Network Records
			permittedNetworkOpt := dns.ListPermittedNetworksOptions{
				InstanceID: &instanceGUID,
				DnszoneID:  &zoneID,
			}
			permittedNetworkList, _, err := zService.ListPermittedNetworks(&permittedNetworkOpt)
			if err != nil {
				return fmt.Errorf("error Listing Permitted Networks %w", err)
			}
			for _, permittedNetwork := range permittedNetworkList.PermittedNetworks {
				permittedNetworkID := *permittedNetwork.ID
				g.Resources = append(g.Resources, g.loadPrivateDNSPermittedNetwork(instanceGUID, zoneID, permittedNetworkID, domainDependsOn))
			}

			// Resource Records
			records, err := dnsPages(func(offset *int64) (page[dns.ResourceRecord], error) {
				list, _, err := zService.ListResourceRecords(&dns.ListResourceRecordsOptions{
					InstanceID: &instanceGUID, DnszoneID: &zoneID, Offset: offset,
				})
				if err != nil || list == nil {
					return page[dns.ResourceRecord]{}, pageError(err)
				}
				return dnsPage(list.ResourceRecords, list.Next, offset, list.Offset, list.Count, list.TotalCount)
			}, func(item *dns.ResourceRecord) *string { return item.ID })
			if err != nil {
				return fmt.Errorf("error Listing Resource Records %w", err)
			}

			for _, record := range records {
				g.Resources = append(g.Resources, g.loadPrivateDNSResourceRecord(instanceGUID, zoneID, *record.ID, *record.Name, domainDependsOn))
			}

			// GLB Records
			glbs, err := dnsPages(func(offset *int64) (page[dns.LoadBalancer], error) {
				list, _, err := zService.ListLoadBalancers(&dns.ListLoadBalancersOptions{
					InstanceID: &instanceGUID, DnszoneID: &zoneID, Offset: offset,
				})
				if err != nil || list == nil {
					return page[dns.LoadBalancer]{}, pageError(err)
				}
				return dnsPage(list.LoadBalancers, list.Next, offset, list.Offset, list.Count, list.TotalCount)
			}, func(item *dns.LoadBalancer) *string { return item.ID })
			if err != nil {
				return fmt.Errorf("error Listing GLBs %w", err)
			}
			for _, lb := range glbs {
				g.Resources = append(g.Resources, g.loadPrivateDNSGLB(instanceGUID, zoneID, *lb.ID, *lb.Name, domainDependsOn))
			}
		}
		// Monitor Records
		monitors, err := dnsPages(func(offset *int64) (page[dns.Monitor], error) {
			list, _, err := zService.ListMonitors(&dns.ListMonitorsOptions{InstanceID: &instanceGUID, Offset: offset})
			if err != nil || list == nil {
				return page[dns.Monitor]{}, pageError(err)
			}
			return dnsPage(list.Monitors, list.Next, offset, list.Offset, list.Count, list.TotalCount)
		}, func(item *dns.Monitor) *string { return item.ID })
		if err != nil {
			return fmt.Errorf("error Listing GLB Monitor %w", err)
		}

		for _, monitor := range monitors {
			g.Resources = append(g.Resources, g.loadPrivateDNSGLBMonitor(instanceGUID, *monitor.ID, *monitor.Name, pDNSDependsOn))
		}

		// Pool Records
		pools, err := dnsPages(func(offset *int64) (page[dns.Pool], error) {
			list, _, err := zService.ListPools(&dns.ListPoolsOptions{InstanceID: &instanceGUID, Offset: offset})
			if err != nil || list == nil {
				return page[dns.Pool]{}, pageError(err)
			}
			return dnsPage(list.Pools, list.Next, offset, list.Offset, list.Count, list.TotalCount)
		}, func(item *dns.Pool) *string { return item.ID })
		if err != nil {
			return fmt.Errorf("error Listing GLB Pools %w", err)
		}
		for _, pool := range pools {
			g.Resources = append(g.Resources, g.loadPrivateDNSGLBPool(instanceGUID, *pool.ID, *pool.Name, pDNSDependsOn))
		}
	}

	return g.finishInventory()
}
