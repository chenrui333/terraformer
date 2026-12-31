//go:build !tfm_select || (tfm_aws && !tfm_aws_core)

// SPDX-License-Identifier: Apache-2.0

package cmd

import awsterraformer "github.com/chenrui333/terraformer/providers/aws"

func init() {
	inventoryECSConfigSource = awsterraformer.InventoryWithECSConfigLinks
	inventoryManagerSource = awsterraformer.InventoryWithManagers
}
