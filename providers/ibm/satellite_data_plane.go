// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"
	"strings"

	bluemix "github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/session"
	"github.com/chenrui333/terraformer/terraformutils"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
)

type SatelliteDataPlaneGenerator struct {
	IBMService
}

func (g SatelliteDataPlaneGenerator) loadVPCResources(vpcID, vpcName string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		vpcID,
		vpcName,
		"ibm_is_vpc",
		"ibm",
		map[string]string{
			"address_prefix_management": "auto",
		},
		[]string{},
		map[string]interface{}{})

	return resource
}

func (g SatelliteDataPlaneGenerator) loadInstanceResources(instance vpcv1.Instance, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		*instance.ID,
		*instance.Name,
		"ibm_is_instance",
		"ibm",
		map[string]string{
			"vpc":                *instance.VPC.ID,
			"wait_before_delete": "true",
		},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
			"keys":       []string{},
		})

	resource.IgnoreKeys = append(resource.IgnoreKeys,
		"^port_speed$",
		"^primary_network_interface.[0-9].primary_ip.[0-9].address$",
		"^primary_network_interface.[0-9].primary_ip.[0-9].reserved_ip$",
	)

	return resource
}

func (g SatelliteDataPlaneGenerator) loadFloatingIPResources(floatingIPId, floatingIPName string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		floatingIPId,
		floatingIPName,
		"ibm_is_floating_ip",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{})

	// Conflicts with proxied attribute
	resource.IgnoreKeys = append(resource.IgnoreKeys,
		"^zone$",
	)

	return resource
}

func (g SatelliteDataPlaneGenerator) loadSecurityGroupResources(sgID, sgName string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		sgID,
		sgName,
		"ibm_is_security_group",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{})

	return resource
}

func (g SatelliteDataPlaneGenerator) loadSecurityGroupRuleResources(sgID, sgRuleID string, dependsOn []string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s.%s", sgID, sgRuleID),
		sgRuleID,
		"ibm_is_security_group_rule",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})

	return resources
}

func (g SatelliteDataPlaneGenerator) loadSubnetResources(subnetID, subnetName string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		subnetID,
		subnetName,
		"ibm_is_subnet",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})

	// Conflicts with proxied attribute
	resource.IgnoreKeys = append(resource.IgnoreKeys,
		"^total_ipv4_address_count$",
	)

	return resource
}

func contructEndpoint(subdomain, domain string) string {
	endpoint := fmt.Sprintf("https://%s.%s", subdomain, domain)
	return endpoint
}

func vpcClient(region string, sess *session.Session) (*vpcv1.VpcV1, error) {
	var cloudEndpoint = "cloud.ibm.com"

	bluemixToken := ""
	if strings.HasPrefix(sess.Config.IAMAccessToken, "Bearer") {
		bluemixToken = sess.Config.IAMAccessToken[7:len(sess.Config.IAMAccessToken)]
	} else {
		bluemixToken = sess.Config.IAMAccessToken
	}

	vpcurl := contructEndpoint(fmt.Sprintf("%s.iaas", region), fmt.Sprintf("%s/v1", cloudEndpoint))
	// if sess.Config.Visibility == "private" {
	// 	if region == "us-south" || region == "us-east" {
	// 		vpcurl = contructEndpoint(fmt.Sprintf("%s.private.iaas", region), fmt.Sprintf("%s/v1", cloudEndpoint))
	// 	} else {
	// 		return nil, fmt.Errorf("VPC supports private endpoints only in us-south and us-east")
	// 	}
	// }
	// if sess.Config.Visibility == "public-and-private" {
	// 	if region == "us-south" || region == "us-east" {
	// 		vpcurl = contructEndpoint(fmt.Sprintf("%s.private.iaas", region), fmt.Sprintf("%s/v1", cloudEndpoint))
	// 	}
	// 	vpcurl = contructEndpoint(fmt.Sprintf("%s.iaas", region), fmt.Sprintf("%s/v1", cloudEndpoint))
	// }

	vpcoptions := &vpcv1.VpcV1Options{
		URL: envFallBack([]string{"IBMCLOUD_IS_NG_API_ENDPOINT"}, vpcurl),
		Authenticator: &core.BearerTokenAuthenticator{
			BearerToken: bluemixToken,
		},
	}
	vpcclient, err := vpcv1.NewVpcV1(vpcoptions)
	if err != nil {
		return nil, fmt.Errorf("error occurred while configuring vpc service: %w ", err)
	}

	return vpcclient, nil
}

func (g *SatelliteDataPlaneGenerator) InitResources() error {
	vpcName := g.Args["vpc"].(string)
	if len(vpcName) == 0 {
		return fmt.Errorf("required VPC name missing, '-vpc=<vpcName>' flag not set")
	}

	region := g.Args["region"].(string)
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

	// VPC
	vpcObj, err := vpcClient(region, sess)
	if err != nil {
		return err
	}

	return g.discoverDataPlane(vpcObj, vpcName)
}

func (g *SatelliteDataPlaneGenerator) discoverDataPlane(client *vpcv1.VpcV1, vpcName string) error {
	vpcs, err := listVPCs(client, &vpcv1.ListVpcsOptions{})
	if err != nil {
		return fmt.Errorf("listing Satellite VPCs: %w", err)
	}
	var floatingIPs []vpcv1.FloatingIP
	loadedIPs := false
	for _, vpc := range vpcs {
		if core.StringNilMapper(vpc.Name) != vpcName {
			continue
		}
		deps := []string{parentID("ibm_is_vpc", *vpc.ID)}
		g.Resources = append(g.Resources, g.loadVPCResources(*vpc.ID, vpcName))
		instances, err := listInstances(client, &vpcv1.ListInstancesOptions{VPCID: vpc.ID})
		if err != nil {
			return fmt.Errorf("listing instances for VPC %s: %w", *vpc.ID, err)
		}
		// Floating IPs cannot be filtered by VPC. Fetch once and match only
		// assigned targets on this VPC's primary interfaces.
		if !loadedIPs && len(instances) > 0 {
			floatingIPs, err = listFloatingIps(client, &vpcv1.ListFloatingIpsOptions{})
			if err != nil {
				return fmt.Errorf("listing Satellite floating IPs: %w", err)
			}
			loadedIPs = true
		}
		interfaces := make(map[string]bool, len(instances))
		for _, instance := range instances {
			if instance.VPC == nil || instance.VPC.ID == nil || *instance.VPC.ID != *vpc.ID {
				return fmt.Errorf("instance %s missing or outside VPC %s", *instance.ID, *vpc.ID)
			}
			g.Resources = append(g.Resources, g.loadInstanceResources(instance, deps))
			if nic := instance.PrimaryNetworkInterface; nic != nil && nic.ID != nil {
				interfaces[*nic.ID] = true
			}
		}
		for _, ip := range floatingIPs {
			if target, ok := ip.Target.(*vpcv1.FloatingIPTarget); ok && target.ID != nil && interfaces[*target.ID] {
				g.Resources = append(g.Resources, g.loadFloatingIPResources(*ip.ID, *ip.Name))
			}
		}
		groups, err := listSecurityGroups(client, &vpcv1.ListSecurityGroupsOptions{VPCID: vpc.ID})
		if err != nil {
			return fmt.Errorf("listing security groups for VPC %s: %w", *vpc.ID, err)
		}
		for _, group := range groups {
			sgDeps := []string{parentID("ibm_is_security_group", *group.ID)}
			g.Resources = append(g.Resources, g.loadSecurityGroupResources(*group.ID, *group.Name))
			rules, err := listRuleIDs(client, group.ID)
			if err != nil {
				return err
			}
			for _, rule := range rules {
				g.Resources = append(g.Resources, g.loadSecurityGroupRuleResources(*group.ID, rule, sgDeps))
			}
		}
		subnets, err := listSubnets(client, &vpcv1.ListSubnetsOptions{VPCID: vpc.ID})
		if err != nil {
			return fmt.Errorf("listing subnets for VPC %s: %w", *vpc.ID, err)
		}
		for _, subnet := range subnets {
			g.Resources = append(g.Resources, g.loadSubnetResources(*subnet.ID, *subnet.Name, deps))
		}
	}
	return g.finishInventory()
}
