// SPDX-License-Identifier: Apache-2.0

//nolint:staticcheck // lint triage: legacy provider/API/security baseline is tracked in #175.
package ibm

import (
	"fmt"
	"os"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// SecurityGroupGenerator ...
type SecurityGroupGenerator struct {
	IBMService
}

func (g SecurityGroupGenerator) createSecurityGroupResources(sgID, sgName string) terraformutils.Resource {
	resources := terraformutils.NewSimpleResource(
		sgID,
		normalizeResourceName(sgName, false),
		"ibm_is_security_group",
		"ibm",
		[]string{})
	return resources
}

func (g SecurityGroupGenerator) createSecurityGroupRuleResources(sgID, sgRuleID string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s.%s", sgID, sgRuleID),
		normalizeResourceName(sgRuleID, false),
		"ibm_is_security_group_rule",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{})
	return resources
}

// InitResources ...
func (g *SecurityGroupGenerator) InitResources() error {
	region := g.Args["region"].(string)
	apiKey := os.Getenv("IC_API_KEY")
	if apiKey == "" {
		return fmt.Errorf("No API key set")
	}

	isURL := GetVPCEndPoint(region)
	iamURL := GetAuthEndPoint()
	vpcoptions := &vpcv1.VpcV1Options{
		URL: isURL,
		Authenticator: &core.IamAuthenticator{
			ApiKey: apiKey,
			URL:    iamURL,
		},
	}

	vpcclient, err := vpcv1.NewVpcV1(vpcoptions)
	if err != nil {
		return err
	}

	rg, err := resourceGroupID(apiKey, g.Args["resource_group"].(string), region)
	if err != nil {
		return err
	}
	allrecs, err := listSecurityGroups(vpcclient, &vpcv1.ListSecurityGroupsOptions{ResourceGroupID: rg})
	if err != nil {
		return fmt.Errorf("error fetching security Groups: %w", err)
	}

	for _, group := range allrecs {
		g.Resources = append(g.Resources, g.createSecurityGroupResources(*group.ID, *group.Name))
		rules, err := listRuleIDs(vpcclient, group.ID)
		if err != nil {
			return err
		}
		for _, rule := range rules {
			g.Resources = append(g.Resources, g.createSecurityGroupRuleResources(*group.ID, rule))
		}
	}
	return g.finishInventory()
}

func (g *SecurityGroupGenerator) PostConvertHook() error {
	for i, rule := range g.Resources {
		if rule.InstanceInfo.Type != "ibm_is_security_group_rule" {
			continue
		}
		for _, sg := range g.Resources {
			if sg.InstanceInfo.Type != "ibm_is_security_group" {
				continue
			}
			if rule.InstanceState.Attributes["group"] == sg.InstanceState.Attributes["id"] {
				g.Resources[i].Item["group"] = "${ibm_is_security_group." + sg.ResourceName + ".id}"
			}
		}
	}

	return nil
}

func listRuleIDs(client *vpcv1.VpcV1, groupID *string) ([]string, error) {
	list, _, err := client.ListSecurityGroupRules(&vpcv1.ListSecurityGroupRulesOptions{SecurityGroupID: groupID})
	if err != nil || list == nil {
		return nil, fmt.Errorf("listing rules for security group %s: %w", *groupID, pageError(err))
	}
	ids := make([]string, 0, len(list.Rules))
	for _, item := range list.Rules {
		var id *string
		switch rule := item.(type) {
		case *vpcv1.SecurityGroupRule:
			id = rule.ID
		case *vpcv1.SecurityGroupRuleProtocolIndividual:
			id = rule.ID
		case *vpcv1.SecurityGroupRuleProtocolIcmptcpudp:
			id = rule.ID
		case *vpcv1.SecurityGroupRuleSecurityGroupRuleProtocolIcmp:
			id = rule.ID
		case *vpcv1.SecurityGroupRuleProtocolAny:
			id = rule.ID
		case *vpcv1.SecurityGroupRuleSecurityGroupRuleProtocolTcpudp:
			id = rule.ID
		default:
			return nil, fmt.Errorf("unexpected security group rule type %T", item)
		}
		if id == nil || *id == "" {
			return nil, fmt.Errorf("missing rule ID for security group %s", *groupID)
		}
		ids = append(ids, *id)
	}
	return ids, nil
}

func listSecurityGroups(client *vpcv1.VpcV1, options *vpcv1.ListSecurityGroupsOptions) ([]vpcv1.SecurityGroup, error) {
	return cursorPages(func(start *string) (page[vpcv1.SecurityGroup], error) {
		options.Start = start
		list, _, err := client.ListSecurityGroups(options)
		if err != nil || list == nil {
			return page[vpcv1.SecurityGroup]{}, pageError(err)
		}
		return vpcPage(list.SecurityGroups, list.Next, list.TotalCount)
	}, func(item *vpcv1.SecurityGroup) *string { return item.ID })
}
