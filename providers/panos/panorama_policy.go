// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"encoding/base64"
	"strconv"

	"github.com/PaloAltoNetworks/pango"
	"github.com/PaloAltoNetworks/pango/util"
	"github.com/chenrui333/terraformer/terraformutils"
)

type PanoramaPolicyGenerator struct {
	PanosService
}

func (g *PanoramaPolicyGenerator) createResourcesFromList(o getGeneric, terraformResourceName string) (resources []terraformutils.Resource) {
	l := g.list(terraformResourceName, o)

	var positionReference string
	id := o.params[0] + ":" + o.params[1] + ":" + strconv.Itoa(util.MoveTop) + "::"

	for k, r := range l {
		if k > 0 {
			id = o.params[0] + ":" + o.params[1] + ":" + strconv.Itoa(util.MoveAfter) + ":" + positionReference + ":"
		}

		id += base64.StdEncoding.EncodeToString([]byte(r))
		positionReference = r

		resources = append(resources, terraformutils.NewSimpleResource(
			id,
			normalizeResourceName(o.params[0]+":"+o.params[1]+":"+r),
			terraformResourceName,
			"panos",
			[]string{},
		))
	}

	return resources
}

// Only the shared location has a rulebase besides the pre and post rules. The
// SDK rejects it for any other device group.
func panoramaRulebases(dg string) []string {
	if dg == "shared" {
		return []string{util.PreRulebase, util.Rulebase, util.PostRulebase}
	}
	return []string{util.PreRulebase, util.PostRulebase}
}

func (g *PanoramaPolicyGenerator) createNATRuleGroupResources(dg string) (resources []terraformutils.Resource) {
	for _, rulebase := range panoramaRulebases(dg) {
		resources = append(resources, g.createResourcesFromList(
			getGeneric{g.client.(*pango.Panorama).Policies.Nat, []string{dg, rulebase}},
			"panos_panorama_nat_rule_group")...,
		)
	}

	return resources
}

func (g *PanoramaPolicyGenerator) createPBFRuleGroupResources(dg string) (resources []terraformutils.Resource) {
	for _, rulebase := range panoramaRulebases(dg) {
		resources = append(resources, g.createResourcesFromList(
			getGeneric{g.client.(*pango.Panorama).Policies.PolicyBasedForwarding, []string{dg, rulebase}},
			"panos_panorama_pbf_rule_group")...,
		)
	}

	return resources
}

func (g *PanoramaPolicyGenerator) createSecurityRuleGroupRulebaseResources(dg, rulebase string) (resources []terraformutils.Resource) {
	l := g.list("panos_panorama_security_rule_group", getGeneric{g.client.(*pango.Panorama).Policies.Security, []string{dg, rulebase}})

	var positionReference string
	id := dg + ":" + rulebase + ":" + strconv.Itoa(util.MoveTop) + "::"

	for k, r := range l {
		if k > 0 {
			id = dg + ":" + rulebase + ":" + strconv.Itoa(util.MoveAfter) + ":" + positionReference + ":"
		}

		id += base64.StdEncoding.EncodeToString([]byte(r))
		positionReference = r

		resources = append(resources, terraformutils.NewResource(
			id,
			normalizeResourceName(dg+":"+rulebase+":"+r),
			"panos_panorama_security_rule_group",
			"panos",
			map[string]string{
				"device_group":    dg,
				"rulebase":        rulebase,
				"rule.#":          "1", // Add just enough attributes to make the refresh work...
				"rule.0.name":     r,   // Add just enough attributes to make the refresh work...
				"rule.0.target.#": "0", // Add just enough attributes to make the refresh work...
			},
			[]string{},
			map[string]interface{}{},
		))
	}

	return resources
}

func (g *PanoramaPolicyGenerator) createSecurityRuleGroupResources(dg string) (resources []terraformutils.Resource) {
	for _, rulebase := range panoramaRulebases(dg) {
		resources = append(resources, g.createSecurityRuleGroupRulebaseResources(dg, rulebase)...)
	}

	return resources
}

func (g *PanoramaPolicyGenerator) InitResources() error {
	if err := g.Initialize(); err != nil {
		return err
	}

	dg := g.list("device group", getGeneric{g.client.(*pango.Panorama).Panorama.DeviceGroup, nil})
	for _, v := range dg {
		g.Resources = append(g.Resources, g.createNATRuleGroupResources(v)...)
		g.Resources = append(g.Resources, g.createPBFRuleGroupResources(v)...)
		g.Resources = append(g.Resources, g.createSecurityRuleGroupResources(v)...)
	}

	return g.err
}

func (g *PanoramaPolicyGenerator) PostConvertHook() error {
	for _, res := range g.Resources {
		if res.InstanceInfo.Type == "panos_panorama_nat_rule_group" {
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

		if res.InstanceInfo.Type == "panos_panorama_security_rule_group" {
			for _, rule := range res.Item["rule"].([]interface{}) {
				if _, ok := rule.(map[string]interface{})["hip_profiles"]; !ok {
					rule.(map[string]interface{})["hip_profiles"] = []string{"any"}
				}
			}
		}
	}

	return nil
}
