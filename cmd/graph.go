// SPDX-License-Identifier: Apache-2.0

package cmd

import "github.com/chenrui333/terraformer/internal/inventory"

// Registered only in builds with the Kubernetes inventory adapter.
var kubernetesGraph func(path, clusterARN string, aws []inventory.Snapshot) (inventory.Snapshot, error)
