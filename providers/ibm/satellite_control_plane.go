// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"
	"slices"
	"strings"

	bluemix "github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/session"
	"github.com/IBM-Cloud/container-services-go-sdk/kubernetesserviceapiv1"
	"github.com/chenrui333/terraformer/terraformutils"

	"github.com/IBM/go-sdk-core/v3/core"
)

type SatelliteControlPlaneGenerator struct {
	IBMService
}

func (g SatelliteControlPlaneGenerator) loadLocations(locID, locName string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		locID,
		normalizeResourceName(locName, false),
		"ibm_satellite_location",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{})

	// Remove parameters
	resource.IgnoreKeys = append(resource.IgnoreKeys,
		"^labels$",
	)

	return resource
}

func (g SatelliteControlPlaneGenerator) loadAssignHostControlPlane(locID, hostID string, labels []string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s/%s", locID, hostID),
		locID+"_"+hostID,
		"ibm_satellite_host",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"labels":     labels,
			"depends_on": dependsOn,
		})

	return resource
}

func (g SatelliteControlPlaneGenerator) loadROKSCluster(clusterID, locationID string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		clusterID,
		locationID+"_"+clusterID,
		"ibm_satellite_cluster",
		"ibm",
		map[string]string{
			"location":               locationID,
			"wait_for_worker_update": "true",
		},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})

	return resource
}

func (g *SatelliteControlPlaneGenerator) InitResources() error {
	bmxConfig := &bluemix.Config{
		BluemixAPIKey: os.Getenv("IC_API_KEY"),
	}

	sess, err := session.New(bmxConfig)
	if err != nil {
		return err
	}

	err = authenticateAPIKey(sess)
	if err != nil {
		return err
	}

	bluemixToken := ""
	if strings.HasPrefix(sess.Config.IAMAccessToken, "Bearer") {
		bluemixToken = sess.Config.IAMAccessToken[7:len(sess.Config.IAMAccessToken)]
	} else {
		bluemixToken = sess.Config.IAMAccessToken
	}

	containerEndpoint := kubernetesserviceapiv1.DefaultServiceURL
	kubernetesServiceV1Options := &kubernetesserviceapiv1.KubernetesServiceApiV1Options{
		URL: envFallBack([]string{"IBMCLOUD_SATELLITE_API_ENDPOINT"}, containerEndpoint),
		Authenticator: &core.BearerTokenAuthenticator{
			BearerToken: bluemixToken,
		},
	}

	satelliteClient, err := kubernetesserviceapiv1.NewKubernetesServiceApiV1(kubernetesServiceV1Options)
	if err != nil {
		return err
	}

	getSatLocOpts := &kubernetesserviceapiv1.GetSatelliteLocationsOptions{}
	locations, _, err := satelliteClient.GetSatelliteLocations(getSatLocOpts)
	if err != nil {
		return err
	}

	byName := make(map[string]string)
	dependencies := make(map[string][]string)
	for i := range locations {
		loc := &locations[i]
		if loc.ID == nil || loc.Name == nil || loc.Deployments == nil ||
			(loc.Deployments.Message != nil && strings.Contains(*loc.Deployments.Message, "R0037")) {
			continue
		}
		location := g.loadLocations(*loc.ID, *loc.Name)
		g.Resources = append(g.Resources, location)
		byName[*loc.Name] = *loc.ID
		dependencies[*loc.ID] = []string{"ibm_satellite_location." + location.ResourceName}
		hosts, _, err := satelliteClient.GetSatelliteHosts(&kubernetesserviceapiv1.GetSatelliteHostsOptions{Controller: loc.ID})
		if err != nil {
			return fmt.Errorf("getting satellite control plane hosts: %w", err)
		}
		g.addControlPlaneHosts(*loc.ID, hosts, dependencies[*loc.ID])
	}
	if len(dependencies) == 0 {
		return nil
	}

	// GetSatelliteClusters lists the account, not just one location.
	clusters, _, err := satelliteClient.GetSatelliteClusters(&kubernetesserviceapiv1.GetSatelliteClustersOptions{})
	if err != nil {
		return fmt.Errorf("getting satellite clusters: %w", err)
	}
	for i := range clusters {
		cluster := &clusters[i]
		if cluster.ID == nil || cluster.Location == nil {
			continue
		}
		id := *cluster.Location
		if _, ok := dependencies[id]; !ok {
			id = byName[id]
		}
		if deps, ok := dependencies[id]; ok {
			g.Resources = append(g.Resources, g.loadROKSCluster(*cluster.ID, id, deps))
		}
	}
	return nil
}

func (g *SatelliteControlPlaneGenerator) addControlPlaneHosts(location string, hosts []kubernetesserviceapiv1.MultishiftQueueNode, dependsOn []string) {
	for i := range hosts {
		host := &hosts[i]
		if host.ID == nil || host.Assignment == nil || host.Assignment.ClusterName == nil || *host.Assignment.ClusterName != "infrastructure" {
			continue
		}
		labels := make([]string, 0, len(host.Labels))
		for key, value := range host.Labels {
			labels = append(labels, key+"="+value)
		}
		slices.Sort(labels)
		g.Resources = append(g.Resources, g.loadAssignHostControlPlane(location, *host.ID, labels, dependsOn))
	}
}
