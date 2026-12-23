// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"context"

	"github.com/chenrui333/terraformer/terraformutils"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	core "k8s.io/client-go/kubernetes/typed/core/v1"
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
	return d.initResources(clients.core)
}

func (d *DefaultServiceAccount) initResources(client core.CoreV1Interface) error {
	terraformType := d.TerraformType
	if terraformType == "" {
		terraformType = extractTfResourceName(defaultServiceAccountKind)
	}

	list := client.ServiceAccounts(metav1.NamespaceAll).List
	return listItems(context.Background(), &d.KubernetesService, list, func(obj runtime.Object) {
		account := obj.(metav1.Object)
		name := account.GetNamespace() + "/" + account.GetName()
		if account.GetName() != defaultServiceAccountName || d.skipObject(account, "", "ServiceAccount", terraformType, name, false) {
			return
		}

		d.Resources = append(d.Resources, terraformutils.NewSimpleResource(
			name,
			name,
			terraformType,
			"kubernetes",
			[]string{},
		))
	})
}
