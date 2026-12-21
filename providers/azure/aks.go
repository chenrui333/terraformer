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
	return walkARM(api, api.collection(api.group), func(cluster armItem[clusterProperties]) error {
		pools := cluster.ID + "/agentPools"
		if cluster.Properties.ProvisioningState != "Succeeded" || !g.selectedCollection(kind, pools) {
			return nil
		}
		return walkARM(api, pools, func(pool armItem[poolProperties]) error {
			// The default system pool is owned inline by the cluster. A
			// managed cluster read would additionally fetch kube credentials.
			p := pool.Properties
			if p.ProvisioningState == "Succeeded" && p.Mode == "User" && p.Type == "VirtualMachineScaleSets" &&
				p.VMSize != "" && p.Count != nil && *p.Count >= 0 && *p.Count <= 1000 && aksPoolName.MatchString(pool.Name) && g.selectedID(kind, pool.ID) {
				g.appendARM(kind, pool.ID, pool.Name)
			}
			return nil
		})
	})
}
