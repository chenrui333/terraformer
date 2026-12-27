// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"os"

	bluemix "github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/models"
	"github.com/IBM-Cloud/bluemix-go/session"
	"github.com/chenrui333/terraformer/terraformutils"
)

// CloudantGenerator ...
type CloudantGenerator struct {
	IBMService
}

func (g *CloudantGenerator) addCloudantInstances(instances []models.ServiceInstanceV2, region string) {
	for i := range instances {
		db := &instances[i]
		if db.RegionID != region {
			continue
		}
		if db.State != "active" {
			g.CountSkipped(stateReason(db.State), "ibm_cloudant", db.ID)
			continue
		}
		name := normalizeResourceName(db.Name, false) + "_" + db.Guid
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(db.ID, name, "ibm_cloudant", "ibm", nil))
	}
}

// InitResources ...
func (g *CloudantGenerator) InitResources() error {
	region := g.Args["region"].(string)

	bmxConfig := &bluemix.Config{
		BluemixAPIKey: os.Getenv("IC_API_KEY"),
		Region:        region,
	}
	sess, err := session.New(bmxConfig)
	if err != nil {
		return err
	}

	instances, err := serviceInstances(sess, "cloudantnosqldb")
	if err != nil {
		return err
	}
	g.addCloudantInstances(instances, region)
	return g.finishInventory()
}
