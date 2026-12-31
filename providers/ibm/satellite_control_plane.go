// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	bluemix "github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/session"
	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/chenrui333/terraformer/terraformutils"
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

	return g.discoverSatellite(sess.Config.IAMAccessToken)
}

// Satellite v2 returns unpaginated arrays. Only the host list is controller-scoped.
func satelliteList[T any](client *core.BaseService, route string) ([]T, error) {
	endpoint := strings.TrimRight(client.Options.URL, "/") + "/v2/satellite/" + route
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	var items []T
	if _, err := client.Request(req, &items); err != nil {
		return nil, err
	}
	if items == nil {
		return nil, fmt.Errorf("missing Satellite list for %s", route)
	}
	return items, nil
}

type satelliteLocation struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Deployments *struct {
		Message string `json:"message"`
	} `json:"deployments"`
}

type satelliteHost struct {
	ID         string `json:"id"`
	Assignment struct {
		ClusterName string `json:"clusterName"`
	} `json:"assignment"`
	Labels map[string]string `json:"labels"`
}

type satelliteCluster struct {
	ID       string `json:"id"`
	Location string `json:"location"`
}

func (g *SatelliteControlPlaneGenerator) discoverSatellite(token string) error {
	client, err := core.NewBaseService(&core.ServiceOptions{
		URL:           envFallBack([]string{"IBMCLOUD_SATELLITE_API_ENDPOINT"}, "https://containers.cloud.ibm.com/global"),
		Authenticator: &core.BearerTokenAuthenticator{BearerToken: strings.TrimPrefix(token, "Bearer ")},
	})
	if err != nil {
		return err
	}
	client.EnableRetries(readRetries, longestRetryWait)
	locations, err := satelliteList[satelliteLocation](client, "getControllers")
	if err != nil {
		return err
	}

	byName := make(map[string]string)
	dependencies := make(map[string][]string)
	for i := range locations {
		loc := &locations[i]
		if loc.ID == "" || loc.Name == "" || loc.Deployments == nil || strings.Contains(loc.Deployments.Message, "R0037") {
			continue
		}
		location := g.loadLocations(loc.ID, loc.Name)
		g.Resources = append(g.Resources, location)
		byName[loc.Name] = loc.ID
		dependencies[loc.ID] = []string{"ibm_satellite_location." + location.ResourceName}
		hosts, err := satelliteList[satelliteHost](client, "hostqueue/getHosts?controller="+url.QueryEscape(loc.ID))
		if err != nil {
			return fmt.Errorf("getting satellite control plane hosts: %w", err)
		}
		g.addControlPlaneHosts(loc.ID, hosts, dependencies[loc.ID])
	}
	if len(dependencies) == 0 {
		return nil
	}

	clusters, err := satelliteList[satelliteCluster](client, "getClusters")
	if err != nil {
		return fmt.Errorf("getting satellite clusters: %w", err)
	}
	for i := range clusters {
		cluster := &clusters[i]
		if cluster.ID == "" || cluster.Location == "" {
			continue
		}
		id := cluster.Location
		if _, ok := dependencies[id]; !ok {
			id = byName[id]
		}
		if deps, ok := dependencies[id]; ok {
			g.Resources = append(g.Resources, g.loadROKSCluster(cluster.ID, id, deps))
		}
	}
	return nil
}

func (g *SatelliteControlPlaneGenerator) addControlPlaneHosts(location string, hosts []satelliteHost, dependsOn []string) {
	for i := range hosts {
		host := &hosts[i]
		if host.ID == "" || host.Assignment.ClusterName != "infrastructure" {
			continue
		}
		labels := make([]string, 0, len(host.Labels))
		for key, value := range host.Labels {
			labels = append(labels, key+"="+value)
		}
		slices.Sort(labels)
		g.Resources = append(g.Resources, g.loadAssignHostControlPlane(location, host.ID, labels, dependsOn))
	}
}
