// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chenrui333/terraformer/providers/kubernetes/cluster"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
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
	skipped int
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
func (s *KubernetesService) listPatchItems(client dynamic.Interface, gv schema.GroupVersion, resource metav1.APIResource, terraformType string, visit func(runtime.Object)) error {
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
			if s.selectsKind(terraformType, metadataPatchAPIVersion(gv), resource.Kind) {
				return nil, fmt.Errorf("%w: %w", importreport.Guidance(fmt.Sprintf("cannot list the selected %s %s; grant list permission or remove the selection", gv, resource.Name)), err)
			}
			reason := "RBAC denies list"
			if apierrors.IsNotFound(err) {
				reason = "the API is no longer served"
			}
			log.Printf("kubernetes: skipping %s/%s: %s", gv, resource.Name, reason)
			return &unstructured.UnstructuredList{}, nil
		}
		return page, err
	}, visit)
}

// Patch import IDs start with the API version and kind of their object.
func (s *KubernetesService) selectsKind(terraformType, apiVersion, kind string) bool {
	service := strings.TrimPrefix(terraformType, "kubernetes_")
	prefix := "apiVersion=" + apiVersion + ",kind=" + kind + ","
	return slices.ContainsFunc(s.Filter, func(filter terraformutils.ResourceFilter) bool {
		return filter.FieldPath == "id" && filter.IsApplicable(service) && slices.ContainsFunc(filter.AcceptableValues, func(id string) bool {
			return strings.HasPrefix(id, prefix)
		})
	})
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
	s.skipped = 0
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
	} else if s.skipped != 0 {
		log.Printf("kubernetes: %s: skipped %d Helm-managed or built-in objects; select an exact ID to import one", s.GetName(), s.skipped)
	}
	return err
}

// skipObject keeps one owner per object: controllers own objects with owner
// references and Helm owns its release records. Objects installed by a chart
// or by Kubernetes itself are imported only when selected by exact ID.
func (s *KubernetesService) skipObject(item metav1.Object, terraformType, id string, builtin bool) bool {
	if len(item.GetOwnerReferences()) > 0 || helmStorage(item) {
		return true
	}
	if !builtin && !helmManaged(item) {
		return false
	}
	name := strings.TrimPrefix(terraformType, "kubernetes_")
	for _, filter := range s.Filter {
		if filter.FieldPath == "id" && filter.IsApplicable(name) && slices.Contains(filter.AcceptableValues, id) {
			return false
		}
	}
	s.skipped++
	return true
}

// Helm requires this label and both annotations before it treats an existing
// object as part of a release. The label alone is also set by other tools.
func helmManaged(item metav1.Object) bool {
	annotations := item.GetAnnotations()
	return item.GetLabels()["app.kubernetes.io/managed-by"] == "Helm" &&
		annotations["meta.helm.sh/release-name"] != "" && annotations["meta.helm.sh/release-namespace"] != ""
}

// Release records embed the chart values, which can contain credentials.
func helmStorage(item metav1.Object) bool {
	return item.GetLabels()["owner"] == "helm" && strings.HasPrefix(item.GetName(), "sh.helm.release.v1.")
}

// builtinObject identifies objects that the control plane creates and restores.
func builtinObject(item metav1.Object, terraformType string) bool {
	namespace, name := item.GetNamespace(), item.GetName()
	switch strings.TrimSuffix(terraformType, "_v1") {
	case "kubernetes_cluster_role", "kubernetes_cluster_role_binding", "kubernetes_role", "kubernetes_role_binding":
		return item.GetLabels()["kubernetes.io/bootstrapping"] == "rbac-defaults"
	case "kubernetes_config_map", "kubernetes_config_map_v1_data":
		return name == "kube-root-ca.crt"
	case "kubernetes_namespace":
		switch name {
		case "default", "kube-node-lease", "kube-public", "kube-system":
			return true
		}
	case "kubernetes_priority_class":
		// The API server reserves this prefix.
		return strings.HasPrefix(name, "system-")
	case "kubernetes_service":
		return namespace == "default" && name == "kubernetes"
	}
	return false
}
