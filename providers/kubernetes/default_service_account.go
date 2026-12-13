// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"context"

	"github.com/chenrui333/terraformer/terraformutils"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
)

const (
	defaultServiceAccountKind        = "DefaultServiceAccount"
	defaultServiceAccountName        = "default"
	defaultServiceAccountServiceName = "defaultserviceaccounts"
)

type DefaultServiceAccount struct {
	KubernetesService
	TerraformType string
}

func (d *DefaultServiceAccount) InitResources() error {
	clients, err := d.cluster()
	if err != nil {
		return err
	}
	return d.initResources(clients.typed)
}

func (d *DefaultServiceAccount) initResources(clientset kubernetes.Interface) error {
	terraformType := d.TerraformType
	if terraformType == "" {
		terraformType = extractTfResourceName(defaultServiceAccountKind)
	}

	list := clientset.CoreV1().ServiceAccounts(metav1.NamespaceAll).List
	return listItems(context.Background(), &d.KubernetesService, list, func(obj runtime.Object) {
		account := obj.(metav1.Object)
		if account.GetName() != defaultServiceAccountName || len(account.GetOwnerReferences()) > 0 {
			return
		}

		name := account.GetNamespace() + "/" + account.GetName()
		d.Resources = append(d.Resources, terraformutils.NewSimpleResource(
			name,
			name,
			terraformType,
			"kubernetes",
			[]string{},
		))
	})
}
