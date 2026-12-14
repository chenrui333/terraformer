// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"context"
	"encoding/json"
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
		switch terraformType {
		case "kubernetes_namespace_v1", "kubernetes_deployment_v1", "kubernetes_service_v1", "kubernetes_secret_v1":
			// Read preserves the prior timeouts block. Both the framework
			// and SDKv2 importers leave it null; flatmap invents timeouts {}.
			r.InstanceState.Meta = map[string]any{tfcompat.MetaKeyImportBeforeRead: true}
		}
		k.Resources = append(k.Resources, r)
	})
}

func (k *Kind) PostConvertHook() error {
	typ := k.terraformType()
	for i := range k.Resources {
		r := &k.Resources[i]
		if r.Item == nil {
			continue // Conversion failed and was already reported.
		}
		// SDKv2 flattens absent optional integers in nested blocks to
		// zero. These fields only accept positive values in configuration.
		var wait string
		switch typ {
		case "kubernetes_deployment_v1":
			wait = "wait_for_rollout"
			omitZeroOption(r.Item, "active_deadline_seconds", "spec", "template", "spec")
		case "kubernetes_service_v1":
			wait = "wait_for_load_balancer"
			omitZeroOption(r.Item, "health_check_node_port", "spec")
		case "kubernetes_secret_v1":
			wait = "wait_for_service_account_token"
		default:
			return nil
		}
		if err := defaultWaitOption(r, wait); err != nil {
			return err
		}
	}
	return nil
}

func omitZeroOption(item map[string]any, field string, blocks ...string) {
	for _, key := range blocks {
		list, _ := item[key].([]any)
		if len(list) != 1 {
			return
		}
		item, _ = list[0].(map[string]any)
	}
	if item[field] == "0" {
		delete(item, field)
	}
}

// The Kubernetes provider's wait_for_* switches are local lifecycle options,
// not Kubernetes fields. The v3.6.0 schemas default them to true but the
// namespaced importer and Read leave them null. Preserve explicit values and
// don't introduce attributes absent from the installed provider schema.
func defaultWaitOption(r *terraformutils.Resource, key string) error {
	state := r.InstanceState
	if _, present := state.Attributes[key]; present || len(state.TypedAttributes) == 0 {
		return nil
	}
	var attrs map[string]json.RawMessage
	if err := json.Unmarshal(state.TypedAttributes, &attrs); err != nil {
		return fmt.Errorf("decode Kubernetes state for %s: %w", key, err)
	}
	if string(attrs[key]) != "null" {
		return nil
	}
	attrs[key] = json.RawMessage("true")
	raw, err := json.Marshal(attrs)
	if err != nil {
		return fmt.Errorf("encode Kubernetes state for %s: %w", key, err)
	}
	state.Attributes[key] = "true"
	state.SetTypedAttributes(raw)
	r.Item[key] = true
	return nil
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
