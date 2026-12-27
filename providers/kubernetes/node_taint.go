// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"context"
	"fmt"
	"strconv"

	"github.com/chenrui333/terraformer/providers/kubernetes/cluster"
	"github.com/chenrui333/terraformer/terraformutils"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

const (
	nodeTaintServiceName       = "nodetaints"
	nodeTaintTerraformType     = "kubernetes_node_taint"
	nodeTaintAllowEmptyPattern = `^taint\.[0-9]+\.value$`
)

type NodeTaint struct {
	KubernetesService
	TerraformType string
}

func (n *NodeTaint) InitResources() error {
	clients, err := n.cluster()
	if err != nil {
		return err
	}
	return n.initResources(clients.core)
}

func (n *NodeTaint) initResources(client *cluster.Client) error {
	terraformType := n.TerraformType
	if terraformType == "" {
		terraformType = nodeTaintTerraformType
	}

	list := func(ctx context.Context, opts metav1.ListOptions) (*cluster.ObjectList[string], error) {
		return cluster.List[string](ctx, client, "", "nodes", opts)
	}
	return listItems(context.Background(), &n.KubernetesService, list, func(obj runtime.Object) {
		node := obj.(*cluster.Object[string])
		if len(node.Spec.Taints) == 0 || n.skipObject(node, "", "Node", terraformType, node.Name, false) {
			return
		}

		attributes := nodeTaintAttributes(node.Name, node.Spec.Taints)
		n.Resources = append(n.Resources, terraformutils.NewResource(
			attributes["id"],
			node.Name,
			terraformType,
			"kubernetes",
			attributes,
			[]string{nodeTaintAllowEmptyPattern},
			map[string]interface{}{},
		))
	})
}

func nodeTaintAttributes(nodeName string, taints []cluster.Taint) map[string]string {
	attributes := map[string]string{
		"id":              nodeTaintID(nodeName, taints),
		"metadata.#":      "1",
		"metadata.0.name": nodeName,
		"taint.#":         strconv.Itoa(len(taints)),
	}
	for i, taint := range taints {
		prefix := "taint." + strconv.Itoa(i) + "."
		attributes[prefix+"effect"] = taint.Effect
		attributes[prefix+"key"] = taint.Key
		attributes[prefix+"value"] = taint.Value
	}
	return attributes
}

func nodeTaintID(nodeName string, taints []cluster.Taint) string {
	id := nodeName
	for _, taint := range taints {
		id += fmt.Sprintf(",%s=%s:%s", taint.Key, taint.Value, taint.Effect)
	}
	return id
}
