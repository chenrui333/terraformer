// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"context"
	"strconv"
	"time"

	"github.com/chenrui333/terraformer/providers/kubernetes/cluster"
	"github.com/chenrui333/terraformer/terraformutils"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

const (
	configMapDataServiceName       = "configmapdata"
	configMapDataTerraformType     = "kubernetes_config_map_v1_data"
	configMapDataAllowEmptyPattern = `^data\.`
	configMapDataListTimeout       = 30 * time.Second
)

type ConfigMapData struct {
	KubernetesService
	TerraformType string
}

func (c *ConfigMapData) InitResources() error {
	clients, err := c.cluster()
	if err != nil {
		return err
	}
	return c.initResources(clients.core)
}

func (c *ConfigMapData) initResources(client *cluster.Client) error {
	ctx, cancel := context.WithTimeout(context.Background(), configMapDataListTimeout)
	defer cancel()

	terraformType := c.TerraformType
	if terraformType == "" {
		terraformType = configMapDataTerraformType
	}

	list := func(ctx context.Context, opts metav1.ListOptions) (*cluster.ObjectList[string], error) {
		return cluster.List[string](ctx, client, metav1.NamespaceAll, "configmaps", opts)
	}
	return listItems(ctx, &c.KubernetesService, list, func(obj runtime.Object) {
		configMap := obj.(*cluster.Object[string])
		name := configMap.Namespace + "/" + configMap.Name
		if len(configMap.Data) == 0 || c.skipObject(configMap, "", "ConfigMap", terraformType, name, builtinObject(configMap, terraformType)) {
			return
		}

		c.Resources = append(c.Resources, terraformutils.NewResource(
			name,
			name,
			terraformType,
			"kubernetes",
			configMapDataAttributes(configMap),
			[]string{configMapDataAllowEmptyPattern},
			map[string]interface{}{},
		))
	})
}

func configMapDataAttributes(configMap *cluster.Object[string]) map[string]string {
	attributes := map[string]string{
		"id":                   configMap.Namespace + "/" + configMap.Name,
		"metadata.#":           "1",
		"metadata.0.name":      configMap.Name,
		"metadata.0.namespace": configMap.Namespace,
		"data.%":               strconv.Itoa(len(configMap.Data)),
	}
	for key, value := range configMap.Data {
		attributes["data."+key] = value
	}
	return attributes
}
