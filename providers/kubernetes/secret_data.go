// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"context"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/chenrui333/terraformer/terraformutils"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	core "k8s.io/client-go/kubernetes/typed/core/v1"
)

const (
	secretDataServiceName       = "secretdata"
	secretDataTerraformType     = "kubernetes_secret_v1_data" // #nosec G101 -- Terraform resource type, not a credential.
	secretDataAllowEmptyPattern = `^data\.`
	secretDataListTimeout       = 30 * time.Second
)

type SecretData struct {
	KubernetesService
	TerraformType string
}

func (s *SecretData) InitResources() error {
	clients, err := s.cluster()
	if err != nil {
		return err
	}
	return s.initResources(clients.core)
}

func (s *SecretData) initResources(client core.CoreV1Interface) error {
	ctx, cancel := context.WithTimeout(context.Background(), secretDataListTimeout)
	defer cancel()

	terraformType := s.TerraformType
	if terraformType == "" {
		terraformType = secretDataTerraformType
	}

	list := client.Secrets(metav1.NamespaceAll).List
	return listItems(ctx, &s.KubernetesService, list, func(obj runtime.Object) {
		secret := obj.(*corev1.Secret)
		name := secret.Namespace + "/" + secret.Name
		if len(secret.Data) == 0 || s.skipObject(secret, "", "Secret", terraformType, name, false) {
			return
		}

		attributes, ok := secretDataAttributes(*secret)
		if !ok {
			return
		}

		s.Resources = append(s.Resources, terraformutils.NewResource(
			name,
			name,
			terraformType,
			"kubernetes",
			attributes,
			[]string{secretDataAllowEmptyPattern},
			map[string]interface{}{},
		))
	})
}

func secretDataAttributes(secret corev1.Secret) (map[string]string, bool) {
	data := make(map[string]string, len(secret.Data))
	for key, value := range secret.Data {
		// kubernetes_secret_v1_data accepts string data only.
		if !utf8.Valid(value) {
			return nil, false
		}
		data[key] = string(value)
	}

	attributes := map[string]string{
		"id":                   secret.Namespace + "/" + secret.Name,
		"metadata.#":           "1",
		"metadata.0.name":      secret.Name,
		"metadata.0.namespace": secret.Namespace,
		"data.%":               strconv.Itoa(len(data)),
	}
	for key, value := range data {
		attributes["data."+key] = value
	}
	return attributes, true
}
