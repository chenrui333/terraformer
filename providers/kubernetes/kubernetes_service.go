// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"context"
	"sync"

	"github.com/chenrui333/terraformer/terraformutils"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/pager"
)

type KubernetesService struct { //nolint
	terraformutils.Service
	clients *clusterClients
}

type clusterClients struct {
	typed     kubernetes.Interface
	dynamic   dynamic.Interface
	preferred func() ([]*metav1.APIResourceList, error)
}

func newClusterClients() (*clusterClients, error) {
	config, _, err := initClientAndConfig()
	if err != nil {
		return nil, err
	}
	httpClient, err := rest.HTTPClientFor(config)
	if err != nil {
		return nil, err
	}
	typed, err := kubernetes.NewForConfigAndClient(config, httpClient)
	if err != nil {
		return nil, err
	}
	dynamicClient, err := dynamic.NewForConfigAndClient(config, httpClient)
	if err != nil {
		return nil, err
	}
	return &clusterClients{
		typed:   typed,
		dynamic: dynamicClient,
		preferred: sync.OnceValues(func() ([]*metav1.APIResourceList, error) {
			return kubernetesPreferredResources(typed.Discovery())
		}),
	}, nil
}

func (s *KubernetesService) cluster() (*clusterClients, error) {
	if s.clients != nil {
		return s.clients, nil
	}
	// Services constructed directly do not have a provider catalog.
	return newClusterClients()
}

// Stream pages without retaining a cluster's worth of objects. A failed list
// must not leave a partial inventory behind, even for optional patch services.
func listItems[T runtime.Object](
	ctx context.Context,
	s *KubernetesService,
	list func(context.Context, metav1.ListOptions) (T, error),
	visit func(runtime.Object),
) error {
	start := len(s.Resources)
	p := pager.New(func(ctx context.Context, opts metav1.ListOptions) (runtime.Object, error) {
		return list(ctx, opts)
	})
	p.PageBufferSize = 0
	err := p.EachListItem(ctx, metav1.ListOptions{}, func(obj runtime.Object) error {
		visit(obj)
		return nil
	})
	if err != nil {
		clear(s.Resources[start:])
		s.Resources = s.Resources[:start]
	}
	return err
}
