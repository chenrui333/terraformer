// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"

	"github.com/IBM/go-sdk-core/v4/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// IkeGenerator ...
type IkeGenerator struct {
	IBMService
}

func (g IkeGenerator) createIkeResources(ikeID, ikeName string) terraformutils.Resource {
	resources := terraformutils.NewSimpleResource(
		ikeID,
		normalizeResourceName(ikeName, false),
		"ibm_is_ike_policy",
		"ibm",
		[]string{})
	return resources
}

func (g *IkeGenerator) PostConvertHook() error {
	preferVPNPolicyLists(g.Resources, "dh_group", "dh_groups")
	return nil
}

// IBM reads both the ordered lists and deprecated scalars, but accepts only
// one form in configuration. Scalars can be sentinels for multiple choices.
func preferVPNPolicyLists(resources []terraformutils.Resource, group, groups string) {
	for _, r := range resources {
		for _, pair := range [][2]string{
			{"authentication_algorithm", "authentication_algorithms"},
			{"encryption_algorithm", "encryption_algorithms"},
			{group, groups},
		} {
			if values, _ := r.Item[pair[1]].([]interface{}); len(values) != 0 {
				delete(r.Item, pair[0])
			}
		}
	}
}

// InitResources ...
func (g *IkeGenerator) InitResources() error {
	region := g.Args["region"].(string)
	apiKey := os.Getenv("IC_API_KEY")
	if apiKey == "" {
		return errMissingICAPIKey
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
	start := ""
	var allrecs []vpcv1.IkePolicy
	for {
		options := &vpcv1.ListIkePoliciesOptions{}
		if start != "" {
			options.Start = &start
		}
		policies, response, err := vpcclient.ListIkePolicies(options)
		if err != nil {
			return fmt.Errorf("error fetching IKE Policies %w\n%s", err, response)
		}
		start = GetNext(policies.Next)
		allrecs = append(allrecs, policies.IkePolicies...)
		if start == "" {
			break
		}
	}

	for _, policy := range allrecs {
		g.Resources = append(g.Resources, g.createIkeResources(*policy.ID, *policy.Name))
	}
	return nil
}
