// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"os"

	"github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/session"
	"github.com/chenrui333/terraformer/terraformutils"
)

// MonitoringGenerator ...
type MonitoringGenerator struct {
	IBMService
}

// loadCloudMonitoring ...
func (g MonitoringGenerator) loadCloudMonitoring(cdID, cdName, service, region string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		cdID,
		normalizeResourceName(cdName, false),
		"ibm_resource_instance",
		"ibm",
		map[string]string{
			"name":     cdName,
			"service":  service,
			"location": region,
		},
		[]string{},
		map[string]interface{}{})
	return resources
}

// InitResources ...
func (g *MonitoringGenerator) InitResources() error {
	region := g.Args["region"].(string)
	bmxConfig := &bluemix.Config{
		BluemixAPIKey: os.Getenv("IC_API_KEY"),
		Region:        region,
	}
	sess, err := session.New(bmxConfig)
	if err != nil {
		return err
	}

	continuousDeliveryInstances, err := serviceInstances(sess, "sysdig-monitor")
	if err != nil {
		return err
	}

	for _, cd := range continuousDeliveryInstances {
		if cd.RegionID == region && cd.Name != "" {
			g.Resources = append(g.Resources, g.loadCloudMonitoring(cd.ID, cd.Name, cd.ServiceName, cd.RegionID))
		}
	}

	return g.finishInventory()
}
