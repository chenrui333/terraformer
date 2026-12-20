// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"context"
	"errors"
	"log"
	"net/url"
	"sync"
	"time"

	"github.com/chenrui333/terraformer/providers/kubernetes/cluster"
	"github.com/chenrui333/terraformer/terraformutils"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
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
	session   *cluster.Session
	typed     kubernetes.Interface
	dynamic   dynamic.Interface
	preferred func() ([]*metav1.APIResourceList, error)
}

func newClusterClients() (*clusterClients, error) {
	session, err := resolveCluster()
	if err != nil {
		return nil, err
	}
	config := session.Config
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
		session: session,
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

// Patch services probe many kinds. RBAC or a vanished API can prevent a
// kind from being listed, but once a snapshot starts every page is required.
func (s *KubernetesService) listPatchItems(client dynamic.Interface, gv schema.GroupVersion, resource metav1.APIResource, visit func(runtime.Object)) error {
	rc := client.Resource(gv.WithResource(resource.Name))
	listClient := dynamic.ResourceInterface(rc)
	if resource.Namespaced {
		listClient = rc.Namespace(metav1.NamespaceAll)
	}
	return listItems(context.Background(), s, func(ctx context.Context, opts metav1.ListOptions) (*unstructured.UnstructuredList, error) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		page, err := listClient.List(ctx, opts)
		if opts.Continue == "" && (apierrors.IsForbidden(err) || apierrors.IsNotFound(err)) {
			log.Printf("kubernetes: skipping unavailable %s/%s: %v", gv, resource.Name, err)
			return &unstructured.UnstructuredList{}, nil
		}
		return page, err
	}, visit)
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
	seen := make(map[string]struct{})
	p := pager.New(func(ctx context.Context, opts metav1.ListOptions) (runtime.Object, error) {
		if token := opts.Continue; token != "" {
			if _, ok := seen[token]; ok {
				return nil, errors.New("kubernetes: repeated list continuation token")
			}
			seen[token] = struct{}{}
		}
		page, err := list(ctx, opts)
		if err != nil && opts.Continue != "" {
			// Transport errors include the full URL, including opaque tokens.
			var requestErr *url.Error
			if errors.As(err, &requestErr) {
				return nil, requestErr.Err
			}
		}
		return page, err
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
