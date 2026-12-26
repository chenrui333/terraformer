// SPDX-License-Identifier: Apache-2.0

package azure

import "github.com/chenrui333/terraformer/internal/lazyregexp"

var aksPoolName = lazyregexp.New(`^[a-z][a-z0-9]{0,11}$`)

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
		if skip, err := g.skipManaged(cluster.ID, kind); skip || err != nil {
			return err
		}
		explicit := targets.explicit(cluster.ID)
		if settled, err := provisioned(cluster.ID, cluster.Properties.ProvisioningState, explicit); !settled {
			return err
		}
		return walkARM(api, cluster.ID+"/agentPools", targets.children(cluster.ID), func(pool armItem[poolProperties]) error {
			// The default system pool is owned inline by the cluster. A
			// managed cluster read would additionally fetch kube credentials.
			p := pool.Properties
			if p.Mode != "User" || p.Type != "VirtualMachineScaleSets" || !aksPoolName.MatchString(pool.Name) {
				return ineligibleARM(pool.ID, "not a user pool backed by a virtual machine scale set", explicit)
			}
			if settled, err := provisioned(pool.ID, p.ProvisioningState, explicit); !settled {
				return err
			}
			if p.VMSize == "" || p.Count == nil || *p.Count < 0 || *p.Count > 1000 {
				return ineligibleARM(pool.ID, "incomplete size or node count", explicit)
			}
			g.appendARM(kind, pool.ID, pool.Name)
			return nil
		})
	})
}

// provisioned separates the terminal ARM states from every other one, which
// AKS leaves by itself (creating, scaling, upgrading, stopping, deleting...).
func provisioned(id, state string, explicit bool) (bool, error) {
	switch state {
	case "Succeeded":
		return true, nil
	case "Failed", "Canceled":
		return false, ineligibleARM(id, "its last operation ended as "+state, explicit)
	}
	return false, unsettledARM(id)
}
