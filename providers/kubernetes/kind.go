// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

type Kind struct {
	KubernetesService
	Name             string
	ResourceName     string
	Group            string
	Version          string
	Namespaced       bool
	TerraformType    string
	UseDynamicClient bool
}

func (k *Kind) InitResources() error {
	clients, err := k.cluster()
	if err != nil {
		return err
	}
	if k.UseDynamicClient {
		return k.initDynamicResources(clients.dynamic)
	}
	return k.initTypedResources(clients.typed)
}

func (k *Kind) initTypedResources(clientset kubernetes.Interface) error {
	groupMethod := reflect.ValueOf(clientset).MethodByName(extractClientSetFuncGroupName(k.Group, k.Version))
	if !groupMethod.IsValid() {
		return fmt.Errorf("kubernetes: typed client group %s is not supported", kubernetesResourceLogName(k.Group, k.Version, k.Name))
	}
	groupValues := groupMethod.Call([]reflect.Value{})
	if len(groupValues) == 0 || !groupValues[0].IsValid() {
		return fmt.Errorf("kubernetes: typed client group %s is not supported", kubernetesResourceLogName(k.Group, k.Version, k.Name))
	}
	group := groupValues[0]

	param := []reflect.Value{}
	namespace := ""
	if k.Namespaced {
		param = append(param, reflect.ValueOf(namespace))
	}

	resourceMethod := group.MethodByName(extractClientSetFuncTypeName(k.Name))
	if !resourceMethod.IsValid() {
		return fmt.Errorf("kubernetes: typed client resource %s is not supported", kubernetesResourceLogName(k.Group, k.Version, k.Name))
	}
	resourceValues := resourceMethod.Call(param)
	if len(resourceValues) == 0 || !resourceValues[0].IsValid() {
		return fmt.Errorf("kubernetes: typed client resource %s is not supported", kubernetesResourceLogName(k.Group, k.Version, k.Name))
	}
	resource := resourceValues[0]

	list := resource.MethodByName("List")
	listPage := func(ctx context.Context, opts metav1.ListOptions) (runtime.Object, error) {
		results := list.Call([]reflect.Value{reflect.ValueOf(ctx), reflect.ValueOf(opts)})
		if !results[1].IsNil() {
			return nil, results[1].Interface().(error)
		}
		return results[0].Interface().(runtime.Object), nil
	}
	terraformType := k.terraformType()
	return listItems(context.Background(), &k.KubernetesService, listPage, func(obj runtime.Object) {
		item := obj.(metav1.Object)
		if len(item.GetOwnerReferences()) > 0 {
			return
		}
		name := item.GetName()
		if k.Namespaced {
			name = item.GetNamespace() + "/" + name
		}
		r := terraformutils.NewSimpleResource(name, name, terraformType, "kubernetes", []string{})
		if terraformType == "kubernetes_namespace_v1" {
			// The framework provider preserves the prior timeouts block.
			// Its importer leaves it null; a flatmap seed invents timeouts {}.
			r.InstanceState.Meta = map[string]any{tfcompat.MetaKeyImportBeforeRead: true}
		}
		k.Resources = append(k.Resources, r)
	})
}

func (k *Kind) initDynamicResources(client dynamic.Interface) error {
	if k.ResourceName == "" {
		return fmt.Errorf("kubernetes: resource name is required for dynamic resource %s", k.Name)
	}

	resource := client.Resource(schema.GroupVersionResource{
		Group:    k.Group,
		Version:  k.Version,
		Resource: k.ResourceName,
	})

	listClient := dynamic.ResourceInterface(resource)
	if k.Namespaced {
		listClient = resource.Namespace(metav1.NamespaceAll)
	}

	terraformType := k.terraformType()
	return listItems(context.Background(), &k.KubernetesService, listClient.List, func(obj runtime.Object) {
		item := *obj.(*unstructured.Unstructured)
		if len(item.GetOwnerReferences()) > 0 {
			return
		}

		name := k.resourceName(item)
		importID := k.importID(item)
		k.Resources = append(k.Resources, terraformutils.NewSimpleResource(
			importID,
			name,
			terraformType,
			"kubernetes",
			[]string{},
		))
	})
}

func (k *Kind) resourceName(item unstructured.Unstructured) string {
	name := item.GetName()
	if k.terraformType() != manifestTerraformResourceName {
		if k.Namespaced {
			return item.GetNamespace() + "/" + name
		}
		return name
	}

	parts := []string{k.apiVersion(), k.Name}
	if k.Namespaced {
		parts = append(parts, item.GetNamespace())
	}
	parts = append(parts, name)
	return strings.Join(parts, "/")
}

func (k *Kind) terraformType() string {
	if k.TerraformType != "" {
		return k.TerraformType
	}
	return extractTfResourceName(k.Name)
}

func (k *Kind) importID(item unstructured.Unstructured) string {
	name := item.GetName()
	if k.terraformType() != manifestTerraformResourceName {
		if k.Namespaced {
			return item.GetNamespace() + "/" + name
		}
		return name
	}

	parts := []string{
		"apiVersion=" + k.apiVersion(),
		"kind=" + k.Name,
	}
	if k.Namespaced {
		parts = append(parts, "namespace="+item.GetNamespace())
	}
	parts = append(parts, "name="+name)
	return strings.Join(parts, ",")
}

func (k *Kind) apiVersion() string {
	if k.Group == "" {
		return k.Version
	}
	return k.Group + "/" + k.Version
}
