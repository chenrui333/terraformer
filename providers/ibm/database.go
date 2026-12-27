// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"

	"github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/api/resource/resourcev1/catalog"
	"github.com/IBM-Cloud/bluemix-go/models"
	"github.com/IBM-Cloud/bluemix-go/session"
	"github.com/chenrui333/terraformer/terraformutils"
)

type DatabaseElasticSearchGenerator struct{ IBMService }
type DatabaseETCDGenerator struct{ IBMService }
type DatabaseMongoGenerator struct{ IBMService }
type DatabasePostgresqlGenerator struct{ IBMService }
type DatabaseRabbitMQGenerator struct{ IBMService }
type DatabaseRedisGenerator struct{ IBMService }

func (g *DatabaseElasticSearchGenerator) InitResources() error {
	return g.discoverDatabases("databases-for-elasticsearch")
}

func (g *DatabaseETCDGenerator) InitResources() error {
	return g.discoverDatabases("databases-for-etcd")
}

func (g *DatabaseMongoGenerator) InitResources() error {
	return g.discoverDatabases("databases-for-mongodb")
}

func (g *DatabasePostgresqlGenerator) InitResources() error {
	return g.discoverDatabases("databases-for-postgresql")
}

func (g *DatabaseRabbitMQGenerator) InitResources() error {
	return g.discoverDatabases("messages-for-rabbitmq")
}

func (g *DatabaseRedisGenerator) InitResources() error {
	return g.discoverDatabases("databases-for-redis")
}

func (g *IBMService) discoverDatabases(service string) error {
	region := g.Args["region"].(string)
	sess, err := session.New(&bluemix.Config{BluemixAPIKey: os.Getenv("IC_API_KEY"), Region: region})
	if err != nil {
		return err
	}
	catalogClient, err := catalog.New(sess)
	if err != nil {
		return err
	}
	instances, err := serviceInstances(sess, service)
	if err != nil {
		return err
	}
	if err := g.addDatabases(instances, region, catalogClient.ResourceCatalog().GetServicePlanName); err != nil {
		return err
	}
	return g.finishInventory()
}

func (g *IBMService) addDatabases(instances []models.ServiceInstanceV2, region string, getPlan func(string) (string, error)) error {
	// As in resourceIBMDatabaseImport, resolve the plan before Read selects
	// the classic or Gen 2 backend. Many instances can share one plan.
	plans := make(map[string]string)
	for i := range instances {
		db := &instances[i]
		if db.RegionID != region {
			continue
		}
		if db.State != "active" {
			g.CountSkipped(stateReason(db.State), "ibm_database", db.ID)
			continue
		}
		plan := plans[db.ResourcePlanID]
		if plan == "" {
			name, err := getPlan(db.ResourcePlanID)
			if err != nil {
				return fmt.Errorf("resolving database plan %q: %w", db.ResourcePlanID, err)
			}
			if name == "" {
				return fmt.Errorf("database plan %q has no name", db.ResourcePlanID)
			}
			plans[db.ResourcePlanID] = name
			plan = name
		}
		resource := terraformutils.NewResource(db.ID, normalizeResourceName(db.Name, false)+"_"+db.Guid,
			"ibm_database", "ibm", map[string]string{"plan": plan}, nil, nil)
		resource.IgnoreKeys = append(resource.IgnoreKeys,
			"^node_count$",
			"^members_memory_allocation_mb$",
			"^node_memory_allocation_mb$",
			"^members_disk_allocation_mb$",
			"^members_cpu_allocation_count$",
			"^node_cpu_allocation_count$",
			"^node_disk_allocation_mb$",
		)
		g.Resources = append(g.Resources, resource)
	}
	return nil
}
