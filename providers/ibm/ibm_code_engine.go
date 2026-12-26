// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"os"

	"github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/session"
	"github.com/chenrui333/terraformer/terraformutils"
)

// CodeEngineGenerator ...
type CodeEngineGenerator struct {
	IBMService
}

// loadCodeEngine ...
func (g CodeEngineGenerator) loadCodeEngine(ceID string, ceName string) terraformutils.Resource {
	resources := terraformutils.NewSimpleResource(
		ceID,
		normalizeResourceName(ceName, false),
		"ibm_resource_instance",
		"ibm",
		[]string{})
	return resources
}

// InitResources ...
func (g *CodeEngineGenerator) InitResources() error {
	region := g.Args["region"].(string)
	bmxConfig := &bluemix.Config{
		BluemixAPIKey: os.Getenv("IC_API_KEY"),
		Region:        region,
	}

	sess, err := session.New(bmxConfig)
	if err != nil {
		return err
	}

	codeEngineInstances, err := serviceInstances(sess, "codeengine")
	if err != nil {
		return err
	}

	for _, ce := range codeEngineInstances {
		if ce.RegionID == region {
			g.Resources = append(g.Resources, g.loadCodeEngine(ce.ID, ce.Name))
		}
	}

	return g.finishInventory()
}
