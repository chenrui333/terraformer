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
	"github.com/chenrui333/terraformer/providers/kubernetes/ownership"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	core "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/metadata"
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
	core      core.CoreV1Interface
	metadata  metadata.Interface
	dynamic   dynamic.Interface
	preferred func() (clusterAPIs, error)
}

// clusterAPIs has what the cluster serves, and the groups that did not answer.
type clusterAPIs struct {
	lists  []*metav1.APIResourceList
	unread []schema.GroupVersion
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
	typed, err := core.NewForConfigAndClient(config, httpClient)
	if err != nil {
		return nil, err
	}
	discoveryClient, err := discovery.NewDiscoveryClientForConfigAndClient(config, httpClient)
	if err != nil {
		return nil, err
	}
	metadataClient, err := metadata.NewForConfigAndClient(config, httpClient)
	if err != nil {
		return nil, err
	}
	dynamicClient, err := dynamic.NewForConfigAndClient(config, httpClient)
	if err != nil {
		return nil, err
	}
	return &clusterClients{
		session:  session,
		core:     typed,
		metadata: metadataClient,
		dynamic:  dynamicClient,
		preferred: sync.OnceValues(func() (clusterAPIs, error) {
			return kubernetesPreferredResources(discoveryClient)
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
				return nil, importreport.WithReason(importreport.ReasonPermission, fmt.Errorf("%w: %w", importreport.Guidance(fmt.Sprintf("cannot list the selected %s %s; grant list permission or remove the selection", gv, resource.Name)), err))
			}
			reason, detail := importreport.ReasonPermission, "RBAC denies list"
			if apierrors.IsNotFound(err) {
				reason, detail = importreport.ReasonUnavailable, "the API is no longer served"
			}
			log.Printf("kubernetes: skipping %s/%s: %s", gv, resource.Name, detail)
			s.CountUnread(reason, terraformType)
			return &unstructured.UnstructuredList{}, nil
		}
		return page, err
	}, visit)
}

// countUnreadGroups reports API groups that did not answer discovery. Their
// objects can have what a patch service imports.
func (s *KubernetesService) countUnreadGroups(terraformType string, groups []schema.GroupVersion) {
	service := strings.TrimPrefix(terraformType, "kubernetes_")
	for _, gv := range groups {
		prefix := "apiVersion=" + metadataPatchAPIVersion(gv) + ","
		if slices.ContainsFunc(s.Filter, func(filter terraformutils.ResourceFilter) bool {
			return filter.FieldPath == "id" && filter.IsApplicable(service) &&
				!slices.ContainsFunc(filter.AcceptableValues, func(id string) bool { return strings.HasPrefix(id, prefix) })
		}) {
			continue
		}
		s.CountUnread(importreport.ReasonIncompleteDiscovery, terraformType)
	}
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
		log.Printf("kubernetes: %s: skipped %d externally managed, sensitive or built-in objects", s.GetName(), s.skipped)
	}
	return err
}

// Exact filters select built-ins; they never transfer another manager's ownership.
func (s *KubernetesService) skipObject(item metav1.Object, group, kind, terraformType, id string, builtin bool) bool {
	if ownership.Metadata(item, group, kind).Blocked {
		s.skipped++
		s.CountSkipped(importreport.ReasonOwnership, terraformType, id)
		return true
	}
	if !builtin {
		return false
	}
	name := strings.TrimPrefix(terraformType, "kubernetes_")
	for _, filter := range s.Filter {
		if filter.FieldPath == "id" && filter.IsApplicable(name) && slices.Contains(filter.AcceptableValues, id) {
			return false
		}
	}
	s.skipped++
	s.CountSkipped(importreport.ReasonProviderManaged, terraformType, id)
	return true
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
