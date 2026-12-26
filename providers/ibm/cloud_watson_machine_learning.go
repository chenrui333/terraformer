// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"os"

	"github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/session"
	"github.com/chenrui333/terraformer/terraformutils"
)

// WatsonMachineLearningGenerator ..
type WatsonMachineLearningGenerator struct {
	IBMService
}

// loadWatsonMachineLearning ..
func (g WatsonMachineLearningGenerator) loadWatsonMachineLearning(wmlID string, wmlName string) terraformutils.Resource {
	resources := terraformutils.NewSimpleResource(
		wmlID,
		normalizeResourceName(wmlName, false),
		"ibm_resource_instance",
		"ibm",
		[]string{})
	return resources
}

// InitResources ...
func (g *WatsonMachineLearningGenerator) InitResources() error {
	region := g.Args["region"].(string)
	bmxConfig := &bluemix.Config{
		BluemixAPIKey: os.Getenv("IC_API_KEY"),
		Region:        region,
	}
	sess, err := session.New(bmxConfig)
	if err != nil {
		return err
	}

	machineLearningInstances, err := serviceInstances(sess, "pm-20")
	if err != nil {
		return err
	}

	for _, wml := range machineLearningInstances {
		if wml.RegionID == region {
			g.Resources = append(g.Resources, g.loadWatsonMachineLearning(wml.ID, wml.Name))
		}
	}

	return g.finishInventory()
}
