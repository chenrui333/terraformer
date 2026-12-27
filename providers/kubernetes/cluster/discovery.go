// SPDX-License-Identifier: Apache-2.0

package cluster

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
)

// Servers since Kubernetes 1.30 return all groups and resources at once. Older
// ones ignore the first type and need a request for each group version.
const discoveryAccept = "application/json;g=apidiscovery.k8s.io;v=v2;as=APIGroupDiscoveryList,application/json"

const (
	discoveryAttempts = 2
	discoveryReaders  = 32
)

// GroupError lists the API groups that did not answer. Resources of all other
// groups are complete.
type GroupError struct {
	Groups map[schema.GroupVersion]error
}

func (e *GroupError) Error() string {
	groups := make([]string, 0, len(e.Groups))
	for gv, err := range e.Groups {
		groups = append(groups, fmt.Sprintf("%s: %v", gv, err))
	}
	slices.Sort(groups)
	return "unable to retrieve the complete list of server APIs: " + strings.Join(groups, ", ")
}

// PreferredResources lists every resource in one version: the preferred one of
// its group, or else the first that has it. Subresources are left out. With a
// GroupError it also returns the resources of the other groups.
//
// client-go's discovery package does the same, but links all Kubernetes types.
func PreferredResources(ctx context.Context, config *rest.Config, httpClient *http.Client) ([]*metav1.APIResourceList, error) {
	limited := *config
	limited.APIPath, limited.GroupVersion = "", nil
	if limited.Burst == 0 {
		limited.Burst = 300 // One short request for each group version.
	}
	// The client limits each request, not the configuration. The shared one has
	// no limit by default: one API that never answers would block forever.
	bounded := *httpClient
	if bounded.Timeout == 0 {
		bounded.Timeout = cmp.Or(limited.Timeout, 32*time.Second)
	}
	client, err := newRESTClient(limited, &bounded)
	if err != nil {
		return nil, err
	}
	for attempt := 1; ; attempt++ {
		//listcheck:allow error failed groups are read once more, and the last error is returned
		lists, err := preferredResources(ctx, client)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if _, partial := errors.AsType[*GroupError](err); !partial || attempt == discoveryAttempts {
			return lists, err
		}
	}
}

// catalog holds the group versions of one endpoint in the order of the server.
type catalog struct {
	groups    []metav1.APIGroup
	resources map[schema.GroupVersion][]metav1.APIResource // nil if they need more requests
	failed    map[schema.GroupVersion]error
}

func preferredResources(ctx context.Context, client rest.Interface) ([]*metav1.APIResourceList, error) {
	var all catalog
	aggregated := true
	for _, path := range []string{"/api", "/apis"} {
		next, err := readCatalog(ctx, client, path)
		if err != nil {
			return nil, err
		}
		aggregated = aggregated && next.resources != nil
		all.groups = append(all.groups, next.groups...)
		all.add(next)
	}
	if !aggregated {
		all.resources, all.failed = nil, nil
		all.fetch(ctx, client)
	}
	lists := all.preferred()
	if len(all.failed) != 0 {
		return lists, &GroupError{all.failed}
	}
	return lists, nil
}

func (c *catalog) add(next catalog) {
	if c.resources == nil {
		c.resources, c.failed = map[schema.GroupVersion][]metav1.APIResource{}, map[schema.GroupVersion]error{}
	}
	for gv, resources := range next.resources {
		c.resources[gv] = resources
	}
	for gv, err := range next.failed {
		c.failed[gv] = err
	}
}

// The part of apidiscovery.k8s.io/v2 that preferred uses.
type groupDiscoveryList struct {
	metav1.TypeMeta `json:",inline"`
	Items           []groupDiscovery `json:"items"`
}

type groupDiscovery struct {
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Versions []versionDiscovery `json:"versions"`
}

type versionDiscovery struct {
	Version   string              `json:"version"`
	Freshness string              `json:"freshness"`
	Resources []resourceDiscovery `json:"resources"`
}

type resourceDiscovery struct {
	Resource         string                   `json:"resource"`
	SingularResource string                   `json:"singularResource"`
	Scope            string                   `json:"scope"`
	ResponseKind     *metav1.GroupVersionKind `json:"responseKind"`
	Verbs            []string                 `json:"verbs"`
	ShortNames       []string                 `json:"shortNames"`
	Categories       []string                 `json:"categories"`
}

func readCatalog(ctx context.Context, client rest.Interface, path string) (catalog, error) {
	var contentType string
	body, err := client.Get().AbsPath(path).SetHeader("Accept", discoveryAccept).Do(ctx).ContentType(&contentType).Raw()
	if path == "/api" && apierrors.IsNotFound(err) {
		// Aggregated API servers do not have the core group.
		return catalog{resources: map[schema.GroupVersion][]metav1.APIResource{}}, nil
	}
	if err != nil {
		return catalog{}, err
	}
	base, params, err := mime.ParseMediaType(contentType)
	if err == nil && base == "application/json" && params["g"] == "apidiscovery.k8s.io" && params["v"] == "v2" && params["as"] == "APIGroupDiscoveryList" {
		var list groupDiscoveryList
		if err := decode(body, &list, "APIGroupDiscoveryList"); err != nil {
			return catalog{}, err
		}
		return list.catalog(), nil
	}
	if path == "/apis" {
		var list metav1.APIGroupList
		err := decode(body, &list, "APIGroupList")
		return catalog{groups: list.Groups}, err
	}
	var core metav1.APIVersions
	if err := decode(body, &core, "APIVersions"); err != nil || len(core.Versions) == 0 {
		return catalog{}, err
	}
	var group metav1.APIGroup
	for _, version := range core.Versions {
		group.Versions = append(group.Versions, metav1.GroupVersionForDiscovery{GroupVersion: version, Version: version})
	}
	group.PreferredVersion = group.Versions[0]
	return catalog{groups: []metav1.APIGroup{group}}, nil
}

func (l *groupDiscoveryList) catalog() catalog {
	c := catalog{resources: map[schema.GroupVersion][]metav1.APIResource{}, failed: map[schema.GroupVersion]error{}}
	for _, item := range l.Items {
		group := metav1.APIGroup{Name: item.Metadata.Name}
		for _, v := range item.Versions {
			gv := schema.GroupVersion{Group: group.Name, Version: v.Version}
			if v.Freshness == "Stale" {
				c.failed[gv] = fmt.Errorf("stale GroupVersion discovery: %v", gv)
				continue
			}
			group.Versions = append(group.Versions, metav1.GroupVersionForDiscovery{GroupVersion: gv.String(), Version: gv.Version})
			resources := []metav1.APIResource{}
			for _, r := range v.Resources {
				if r.ResponseKind == nil || *r.ResponseKind == (metav1.GroupVersionKind{}) {
					continue // Only the parent of subresources.
				}
				resources = append(resources, metav1.APIResource{
					Name: r.Resource, SingularName: r.SingularResource, Namespaced: r.Scope == "Namespaced",
					Group: r.ResponseKind.Group, Version: r.ResponseKind.Version, Kind: r.ResponseKind.Kind,
					Verbs: r.Verbs, ShortNames: r.ShortNames, Categories: r.Categories,
				})
			}
			c.resources[gv] = resources
		}
		if len(group.Versions) != 0 {
			group.PreferredVersion = group.Versions[0] // The first that is not stale.
		}
		c.groups = append(c.groups, group)
	}
	return c
}

// fetch reads each group version. One that fails does not stop the others.
func (c *catalog) fetch(ctx context.Context, client rest.Interface) {
	c.add(catalog{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	slots := make(chan struct{}, discoveryReaders)
	for _, group := range c.groups {
		for _, version := range group.Versions {
			gv := schema.GroupVersion{Group: group.Name, Version: version.Version}
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				path := "/apis/" + gv.String()
				if gv.String() == "v1" {
					path = "/api/v1"
				}
				var list metav1.APIResourceList
				err := read(ctx, client.Get().AbsPath(path), &list, "APIResourceList")
				if gv.String() == "v1" && apierrors.IsNotFound(err) {
					err = nil // As client-go: no core resources.
				}
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					c.failed[gv] = err
				} else {
					c.resources[gv] = list.APIResources
				}
			})
		}
	}
	wg.Wait()
}

func (c *catalog) preferred() []*metav1.APIResourceList {
	lists := []*metav1.APIResourceList{}
	for _, group := range c.groups {
		selected := map[string]*metav1.APIResource{}
		for _, version := range group.Versions {
			resources := c.resources[schema.GroupVersion{Group: group.Name, Version: version.Version}]
			for i := range resources {
				name := resources[i].Name
				if selected[name] == nil || version.Version == group.PreferredVersion.Version {
					selected[name] = &resources[i]
				}
			}
		}
		for _, version := range group.Versions {
			resources, ok := c.resources[schema.GroupVersion{Group: group.Name, Version: version.Version}]
			if !ok {
				continue
			}
			list := &metav1.APIResourceList{GroupVersion: version.GroupVersion}
			for i := range resources {
				if r := &resources[i]; selected[r.Name] == r && !strings.Contains(r.Name, "/") {
					list.APIResources = append(list.APIResources, *r)
				}
			}
			lists = append(lists, list)
		}
	}
	return lists
}
