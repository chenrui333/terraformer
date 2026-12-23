// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"context"
	"strconv"
	"time"

	"github.com/chenrui333/terraformer/terraformutils"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	core "k8s.io/client-go/kubernetes/typed/core/v1"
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

func (c *ConfigMapData) initResources(client core.CoreV1Interface) error {
	ctx, cancel := context.WithTimeout(context.Background(), configMapDataListTimeout)
	defer cancel()

	terraformType := c.TerraformType
	if terraformType == "" {
		terraformType = configMapDataTerraformType
	}

	list := client.ConfigMaps(metav1.NamespaceAll).List
	return listItems(ctx, &c.KubernetesService, list, func(obj runtime.Object) {
		configMap := obj.(*corev1.ConfigMap)
		name := configMap.Namespace + "/" + configMap.Name
		if len(configMap.Data) == 0 || c.skipObject(configMap, "", "ConfigMap", terraformType, name, builtinObject(configMap, terraformType)) {
			return
		}

		c.Resources = append(c.Resources, terraformutils.NewResource(
			name,
			name,
			terraformType,
			"kubernetes",
			configMapDataAttributes(*configMap),
			[]string{configMapDataAllowEmptyPattern},
			map[string]interface{}{},
		))
	})
}

func configMapDataAttributes(configMap corev1.ConfigMap) map[string]string {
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
