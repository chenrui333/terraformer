// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"os"

	bluemix "github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/api/resource/resourcev1/catalog"
	"github.com/IBM-Cloud/bluemix-go/api/resource/resourcev2/controllerv2"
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
		if db.RegionID == region && db.State == "active" {
			name := normalizeResourceName(db.Name, false) + "_" + db.Guid
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(db.ID, name, "ibm_cloudant", "ibm", nil))
		}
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

	catalogClient, err := catalog.New(sess)
	if err != nil {
		return err
	}
	controllerClient, err := controllerv2.New(sess)
	if err != nil {
		return err
	}
	serviceID, err := catalogClient.ResourceCatalog().FindByName("cloudantnosqldb", true)
	if err != nil {
		return err
	}
	for _, service := range serviceID {
		query := controllerv2.ServiceInstanceQuery{
			ServiceID: service.ID,
		}
		cloudantInstances, err := controllerClient.ResourceServiceInstanceV2().ListInstances(query)
		if err != nil {
			return err
		}
		g.addCloudantInstances(cloudantInstances, region)
	}
	return nil
}
