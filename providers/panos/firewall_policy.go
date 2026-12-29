// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"encoding/base64"
	"strconv"

	"github.com/PaloAltoNetworks/pango"
	"github.com/PaloAltoNetworks/pango/util"
	"github.com/chenrui333/terraformer/terraformutils"
)

type FirewallPolicyGenerator struct {
	PanosService
}

func (g *FirewallPolicyGenerator) createResourcesFromList(o getGeneric, terraformResourceName string) (resources []terraformutils.Resource) {
	l := g.list(terraformResourceName, o)

	var positionReference string
	id := g.vsys + ":" + strconv.Itoa(util.MoveTop) + "::"

	for k, r := range l {
		if k > 0 {
			id = g.vsys + ":" + strconv.Itoa(util.MoveAfter) + ":" + positionReference + ":"
		}

		id += base64.StdEncoding.EncodeToString([]byte(r))
		positionReference = r

		resources = append(resources, terraformutils.NewSimpleResource(
			id,
			normalizeResourceName(r),
			terraformResourceName,
			"panos",
			[]string{},
		))
	}

	return resources
}

func (g *FirewallPolicyGenerator) createNATRuleGroupResources() []terraformutils.Resource {
	if !g.perVsys("panos_nat_rule_group") {
		return nil
	}
	return g.createResourcesFromList(getGeneric{g.client.(*pango.Firewall).Policies.Nat, []string{g.vsys}}, "panos_nat_rule_group")
}

func (g *FirewallPolicyGenerator) createPBFRuleGroupResources() []terraformutils.Resource {
	if !g.perVsys("panos_pbf_rule_group") {
		return nil
	}
	return g.createResourcesFromList(getGeneric{g.client.(*pango.Firewall).Policies.PolicyBasedForwarding, []string{g.vsys}}, "panos_pbf_rule_group")
}

func (g *FirewallPolicyGenerator) createSecurityRuleGroupResources() []terraformutils.Resource {
	if !g.perVsys("panos_security_rule_group") {
		return nil
	}
	return g.createResourcesFromList(getGeneric{g.client.(*pango.Firewall).Policies.Security, []string{g.vsys}}, "panos_security_rule_group")
}

func (g *FirewallPolicyGenerator) InitResources() error {
	if err := g.Initialize(); err != nil {
		return err
	}

	g.Resources = append(g.Resources, g.createNATRuleGroupResources()...)
	g.Resources = append(g.Resources, g.createPBFRuleGroupResources()...)
	g.Resources = append(g.Resources, g.createSecurityRuleGroupResources()...)

	return g.err
}

func (g *FirewallPolicyGenerator) PostConvertHook() error {
	for _, res := range g.Resources {
		if res.InstanceInfo.Type == "panos_nat_rule_group" {
			for _, rule := range res.Item["rule"].([]interface{}) {
				if _, ok := rule.(map[string]interface{})["translated_packet"]; ok {
					a := rule.(map[string]interface{})["translated_packet"].([]interface{})
					for _, b := range a {
						if _, okb := b.(map[string]interface{})["source"]; !okb {
							b.(map[string]interface{})["source"] = make(map[string]interface{})
						}
					}

					for _, b := range a {
						if _, okb := b.(map[string]interface{})["destination"]; !okb {
							b.(map[string]interface{})["destination"] = make(map[string]interface{})
						}
					}
				}
			}
		}

		if res.InstanceInfo.Type == "panos_security_rule_group" {
			fillHIPProfiles(res.Item)
		}
	}

	return nil
}

// fillHIPProfiles writes "any" for a rule without HIP profiles if the provider
// requires the argument, as it does before version 1.9.0. Only then does an
// empty list get here. Later versions treat any value as a change.
func fillHIPProfiles(item map[string]any) {
	rules, _ := item["rule"].([]any)
	for _, rule := range rules {
		fields, _ := rule.(map[string]any)
		if profiles, ok := fields["hip_profiles"].([]any); ok && len(profiles) == 0 {
			fields["hip_profiles"] = []any{"any"}
		}
	}
}
