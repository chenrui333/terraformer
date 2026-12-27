// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"github.com/chenrui333/terraformer/internal/lazyregexp"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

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
		if failed, err := operationFailed(cluster.ID, cluster.Properties.ProvisioningState); err != nil {
			return err
		} else if failed != "" {
			return g.ineligibleChildren(importreport.ReasonNotReady, cluster.ID, failed, explicit, kind)
		}
		return walkARM(api, cluster.ID+"/agentPools", targets.children(cluster.ID), func(pool armItem[poolProperties]) error {
			// The default system pool is owned inline by the cluster. A
			// managed cluster read would additionally fetch kube credentials.
			p := pool.Properties
			if p.Mode != "User" || p.Type != "VirtualMachineScaleSets" || !aksPoolName.MatchString(pool.Name) {
				return g.ineligibleARM(importreport.ReasonUnsupported, kind, pool.ID, "not a user pool backed by a virtual machine scale set", explicit)
			}
			if failed, err := operationFailed(pool.ID, p.ProvisioningState); err != nil {
				return err
			} else if failed != "" {
				return g.ineligibleARM(importreport.ReasonNotReady, kind, pool.ID, failed, explicit)
			}
			if p.VMSize == "" || p.Count == nil || *p.Count < 0 || *p.Count > 1000 {
				return g.ineligibleARM(importreport.ReasonUnsupported, kind, pool.ID, "incomplete size or node count", explicit)
			}
			g.appendARM(kind, pool.ID, pool.Name)
			return nil
		})
	})
}

// operationFailed describes a failed operation. It returns an error for every
// state that AKS leaves by itself (creating, scaling, upgrading, stopping,
// deleting...).
func operationFailed(id, state string) (string, error) {
	switch state {
	case "Succeeded":
		return "", nil
	case "Failed", "Canceled":
		return "its last operation ended as " + state, nil
	}
	return "", unsettledARM(id)
}
