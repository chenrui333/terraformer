// SPDX-License-Identifier: Apache-2.0

package azure

import "regexp"

var aksPoolName = regexp.MustCompile(`^[a-z][a-z0-9]{0,11}$`)

type aksGenerator struct {
	AzureService
}

type clusterProperties struct {
	ProvisioningState string
}

type poolProperties struct {
	ProvisioningState, Mode, Type, VMSize string
	Count                                 *int
}

func (g *aksGenerator) InitResources() error {
	const kind = "kubernetes_cluster_node_pool"
	api, err := g.inventory("Microsoft.ContainerService/managedClusters", "2026-07-01")
	if err != nil {
		return err
	}
	targets, err := g.targets(api, kind, "agentPools")
	if err != nil {
		return err
	}
	return walkARM(api, api.collection(api.group), parentIDs(targets), func(cluster armItem[clusterProperties]) error {
		if cluster.Properties.ProvisioningState != "Succeeded" {
			return nil
		}
		return walkARM(api, cluster.ID+"/agentPools", targets.children(cluster.ID), func(pool armItem[poolProperties]) error {
			// The default system pool is owned inline by the cluster. A
			// managed cluster read would additionally fetch kube credentials.
			p := pool.Properties
			if p.ProvisioningState == "Succeeded" && p.Mode == "User" && p.Type == "VirtualMachineScaleSets" &&
				p.VMSize != "" && p.Count != nil && *p.Count >= 0 && *p.Count <= 1000 && aksPoolName.MatchString(pool.Name) {
				g.appendARM(kind, pool.ID, pool.Name)
			}
			return nil
		})
	})
}
