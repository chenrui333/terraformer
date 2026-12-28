// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"context"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/chenrui333/terraformer/providers/kubernetes/cluster"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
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

func (s *SecretData) initResources(client *cluster.Client) error {
	ctx, cancel := context.WithTimeout(context.Background(), secretDataListTimeout)
	defer cancel()

	terraformType := s.TerraformType
	if terraformType == "" {
		terraformType = secretDataTerraformType
	}

	list := func(ctx context.Context, opts metav1.ListOptions) (*cluster.ObjectList[[]byte], error) {
		return cluster.List[[]byte](ctx, client, metav1.NamespaceAll, "secrets", opts)
	}
	return listItems(ctx, &s.KubernetesService, list, func(obj runtime.Object) {
		secret := obj.(*cluster.Object[[]byte])
		name := secret.Namespace + "/" + secret.Name
		if len(secret.Data) == 0 || s.skipObject(secret, "", "Secret", terraformType, name, false) {
			return
		}

		attributes, ok := secretDataAttributes(secret)
		if !ok {
			s.CountSkipped(importreport.ReasonUnsupported, terraformType, name)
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

func secretDataAttributes(secret *cluster.Object[[]byte]) (map[string]string, bool) {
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
