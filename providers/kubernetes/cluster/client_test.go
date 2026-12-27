// SPDX-License-Identifier: Apache-2.0

package cluster

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// PreferredResources must agree with client-go for every kind of server.
func TestPreferredResourcesMatchClientGo(t *testing.T) {
	const aggregated = "application/json;g=apidiscovery.k8s.io;v=v2;as=APIGroupDiscoveryList"
	const verbs = `"verbs":["get","list"],"shortNames":["s"],"categories":["all"]`
	legacy := map[string]string{
		"/api":                  `{"kind":"APIVersions","versions":["v1"]}`,
		"/api/v1":               `{"groupVersion":"v1","resources":[{"name":"pods","kind":"Pod","namespaced":true,` + verbs + `},{"name":"pods/log","kind":"Pod","namespaced":true,"verbs":["get"]},{"name":"nodes","kind":"Node",` + verbs + `}]}`,
		"/apis":                 `{"groups":[{"name":"apps","versions":[{"groupVersion":"apps/v1beta1","version":"v1beta1"},{"groupVersion":"apps/v1","version":"v1"}],"preferredVersion":{"groupVersion":"apps/v1","version":"v1"}},{"name":"example.com","versions":[{"groupVersion":"example.com/v2","version":"v2"}],"preferredVersion":{"groupVersion":"example.com/v2","version":"v2"}}]}`,
		"/apis/apps/v1beta1":    `{"groupVersion":"apps/v1beta1","resources":[{"name":"deployments","kind":"Deployment","namespaced":true,` + verbs + `},{"name":"scales","kind":"Scale",` + verbs + `}]}`,
		"/apis/apps/v1":         `{"groupVersion":"apps/v1","resources":[{"name":"deployments","kind":"Deployment","namespaced":true,"group":"apps","version":"v1",` + verbs + `}]}`,
		"/apis/example.com/v2":  `{"groupVersion":"example.com/v2","resources":[{"name":"widgets","singularName":"widget","kind":"Widget",` + verbs + `}]}`,
		"/apis/example.com/v99": ``,
	}
	without := func(paths ...string) map[string]string {
		pages := map[string]string{}
		for path, body := range legacy {
			if !slices.Contains(paths, path) {
				pages[path] = body
			}
		}
		return pages
	}
	const core = `{"items":[{"metadata":{"name":""},"versions":[{"version":"v1","freshness":"Current","resources":[
		{"resource":"pods","singularResource":"pod","scope":"Namespaced","responseKind":{"group":"","version":"v1","kind":"Pod"},` + verbs + `,"subresources":[{"subresource":"log","responseKind":{"group":"","version":"v1","kind":"Pod"},"verbs":["get"]}]},
		{"resource":"hidden","scope":"Cluster","responseKind":{"group":"","version":"","kind":""},"verbs":["get"],"subresources":[{"subresource":"status","responseKind":{"group":"","version":"v1","kind":"Status"},"verbs":["get"]}]},
		{"resource":"nodes","scope":"Cluster","responseKind":{"group":"","version":"v1","kind":"Node"},` + verbs + `}]}]}]}`
	const groups = `{"items":[
		{"metadata":{"name":"apps"},"versions":[{"version":"v1","freshness":"Current","resources":[{"resource":"deployments","scope":"Namespaced","responseKind":{"group":"apps","version":"v1","kind":"Deployment"},` + verbs + `}]},
			{"version":"v1beta1","resources":[{"resource":"deployments","scope":"Namespaced","responseKind":{"group":"apps","version":"v1beta1","kind":"Deployment"},"verbs":["get"]},{"resource":"scales","scope":"Cluster","responseKind":{"group":"autoscaling","version":"v1","kind":"Scale"},` + verbs + `}]}]},
		{"metadata":{"name":"stale.example.com"},"versions":[{"version":"v2","freshness":"Stale"},{"version":"v1","freshness":"Current","resources":[{"resource":"widgets","scope":"Cluster","responseKind":{"group":"stale.example.com","version":"v1","kind":"Widget"},` + verbs + `}]}]},
		{"metadata":{"name":"empty.example.com"},"versions":[]}]}`
	for name, tc := range map[string]struct {
		pages      map[string]string
		aggregated []string
		partial    bool
		fails      bool
		lists      int
	}{
		"legacy":                     {pages: legacy, lists: 4},
		"legacy, group unavailable":  {pages: without("/apis/example.com/v2"), partial: true, lists: 3},
		"legacy, no core resources":  {pages: without("/api/v1"), lists: 4},
		"no core group":              {pages: without("/api", "/api/v1"), lists: 3},
		"no API":                     {pages: without("/apis"), fails: true},
		"no server":                  {pages: map[string]string{}, fails: true},
		"no core versions":           {pages: map[string]string{"/api": `{"versions":[]}`, "/apis": `{"groups":[]}`}},
		"malformed groups":           {pages: map[string]string{"/api": `{"versions":[]}`, "/apis": `{"groups":1}`}, fails: true},
		"aggregated":                 {pages: map[string]string{"/api": core, "/apis": groups}, aggregated: []string{"/api", "/apis"}, partial: true, lists: 4},
		"aggregated, no core group":  {pages: map[string]string{"/apis": groups}, aggregated: []string{"/apis"}, partial: true, lists: 3},
		"aggregated core only":       {pages: mergePages(legacy, map[string]string{"/api": core}), aggregated: []string{"/api"}, lists: 4},
		"aggregated groups only":     {pages: mergePages(legacy, map[string]string{"/apis": strings.Replace(groups, "stale.example.com", "example.com", 2)}), aggregated: []string{"/apis"}, partial: true, lists: 3},
		"aggregated, malformed core": {pages: map[string]string{"/api": `{"items":{}}`, "/apis": groups}, aggregated: []string{"/api", "/apis"}, fails: true},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path := strings.TrimPrefix(r.URL.Path, "/proxy")
				body, ok := tc.pages[path]
				if !ok || path == r.URL.Path {
					http.NotFound(w, r)
					return
				}
				contentType := "application/json"
				if slices.Contains(tc.aggregated, path) {
					if !strings.HasPrefix(r.Header.Get("Accept"), aggregated) {
						t.Errorf("did not ask for aggregated discovery: %s", r.Header.Get("Accept"))
					}
					contentType = aggregated
				}
				w.Header().Set("Content-Type", contentType)
				fmt.Fprint(w, body)
			}))
			defer server.Close()
			config := &rest.Config{Host: server.URL + "/proxy"}
			reference, err := discovery.NewDiscoveryClientForConfig(config)
			if err != nil {
				t.Fatal(err)
			}
			want, wantErr := reference.ServerPreferredResources()
			got, err := PreferredResources(t.Context(), config, http.DefaultClient)
			_, partial := errors.AsType[*GroupError](err)
			if (err != nil) != (wantErr != nil) || partial != discovery.IsGroupDiscoveryFailedError(wantErr) {
				t.Fatalf("got error %v, client-go has %v", err, wantErr)
			}
			if partial && err.Error() != wantErr.Error() {
				t.Errorf("got error %q, client-go has %q", err, wantErr)
			}
			if partial != tc.partial || (err != nil && !partial) != tc.fails || len(got) != tc.lists {
				t.Fatalf("got %d lists and error %v", len(got), err)
			}
			// client-go returns the resources of a list in random order.
			for _, lists := range [][]*metav1.APIResourceList{got, want} {
				for _, list := range lists {
					slices.SortFunc(list.APIResources, func(a, b metav1.APIResource) int { return strings.Compare(a.Name, b.Name) })
				}
			}
			if len(got)+len(want) != 0 && !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v, client-go has %+v", dump(got), dump(want))
			}
		})
	}
}

func mergePages(pages, changed map[string]string) map[string]string {
	merged := map[string]string{}
	for _, m := range []map[string]string{pages, changed} {
		for path, body := range m {
			merged[path] = body
		}
	}
	return merged
}

func dump(lists []*metav1.APIResourceList) []string {
	var out []string
	for _, list := range lists {
		out = append(out, fmt.Sprintf("%+v", *list))
	}
	return out
}

// The narrow reader sends the same requests as the generated client and reads
// the same fields and errors.
func TestCoreReadsMatchClientGo(t *testing.T) {
	var requests []string
	status := http.StatusOK
	body := `{"metadata":{"continue":"next","resourceVersion":"7"},"items":[{"metadata":{"namespace":"team","name":"example","uid":"u",
		"labels":{"a":"b"},"managedFields":[{"manager":"helm"}],"ownerReferences":[{"name":"o"}]},"data":{"key":"dmFsdWU=","KEY":""},"immutable":true}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.String())
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	defer server.Close()
	config := &rest.Config{Host: server.URL + "/proxy"}
	reference := kubernetes.NewForConfigOrDie(config).CoreV1()
	client, err := NewClient(config)
	if err != nil {
		t.Fatal(err)
	}
	opts := metav1.ListOptions{LabelSelector: "name=example,owner=helm", Limit: 100, Continue: "a+/ b"}
	for _, namespace := range []string{"", "team"} {
		want, err := reference.Secrets(namespace).List(t.Context(), opts)
		if err != nil {
			t.Fatal(err)
		}
		got, err := List[[]byte](t.Context(), client, namespace, "secrets", opts)
		if err != nil {
			t.Fatal(err)
		}
		if requests[0] != requests[1] {
			t.Errorf("got request %s, want %s", requests[1], requests[0])
		}
		requests = nil
		if !reflect.DeepEqual(got.Items[0].ObjectMeta, want.Items[0].ObjectMeta) || !reflect.DeepEqual(got.Items[0].Data, want.Items[0].Data) || got.Continue != want.Continue {
			t.Errorf("got %+v, want %+v", got, want)
		}
		if clone := got.DeepCopyObject(); !reflect.DeepEqual(clone, got) {
			t.Errorf("copy differs: %+v", clone)
		}
	}
	_, err = List[string](t.Context(), client, "", "nodes", metav1.ListOptions{})
	if err != nil || requests[0] != "GET /proxy/api/v1/nodes" {
		t.Errorf("requested %v: %v", requests, err)
	}
	for code, response := range map[int]string{
		http.StatusForbidden: `{"kind":"Status","apiVersion":"v1","status":"Failure","message":"denied by policy","reason":"Forbidden","code":403}`,
		http.StatusGone:      `{"status":"Failure","message":"expired","reason":"Expired","code":410}`,
		http.StatusOK:        `{"items":[{"data":{"key":"%"}}]}`,
	} {
		status, body, requests = code, response, nil
		_, want := reference.Secrets("team").List(t.Context(), opts)
		_, err := List[[]byte](t.Context(), client, "team", "secrets", opts)
		if err == nil || want == nil || apierrors.ReasonForError(err) != apierrors.ReasonForError(want) || code != http.StatusOK && err.Error() != want.Error() {
			t.Errorf("got error %v, client-go has %v", err, want)
		}
		_, want = reference.Namespaces().Get(t.Context(), "kube-system", metav1.GetOptions{})
		_, err = client.namespace(t.Context(), "kube-system")
		if code != http.StatusOK && (err == nil || err.Error() != want.Error()) {
			t.Errorf("got error %v, client-go has %v", err, want)
		}
		if last := len(requests) - 1; requests[last] != requests[last-1] {
			t.Errorf("got request %s, want %s", requests[last], requests[last-1])
		}
	}
}

// A proxy can answer 200 with an error, or with something else.
func TestReadsRejectOtherObjects(t *testing.T) {
	const timeout = `{"kind":"Status","apiVersion":"v1","status":"Failure","message":"etcd timeout","reason":"Timeout","code":504}`
	for _, body := range []string{timeout, `{"kind":"Foo","apiVersion":"v1"}`} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, body)
		}))
		defer server.Close()
		config := &rest.Config{Host: server.URL}
		client, err := NewClient(config)
		if err != nil {
			t.Fatal(err)
		}
		_, listErr := List[string](t.Context(), client, "", "nodes", metav1.ListOptions{})
		_, getErr := client.namespace(t.Context(), "kube-system")
		_, discoveryErr := PreferredResources(t.Context(), config, server.Client())
		for name, err := range map[string]error{"list": listErr, "get": getErr, "discovery": discoveryErr} {
			if err == nil || body == timeout && (err.Error() != "etcd timeout" || !apierrors.IsTimeout(err)) {
				t.Errorf("%s of %s: %v", name, body, err)
			}
		}
	}
}

// An API that accepts a connection but never answers must not hold up others.
func TestDiscoveryTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api":
			fmt.Fprint(w, `{"versions":["v1"]}`)
		case "/api/v1":
			fmt.Fprint(w, `{"groupVersion":"v1","resources":[{"name":"pods","kind":"Pod","verbs":["list"]}]}`)
		case "/apis":
			fmt.Fprint(w, `{"groups":[{"name":"silent.example.com","versions":[{"groupVersion":"silent.example.com/v1","version":"v1"}]}]}`)
		default:
			<-r.Context().Done()
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	client := server.Client()
	lists, err := PreferredResources(ctx, &rest.Config{Host: server.URL, Timeout: 200 * time.Millisecond}, client)
	failed, partial := errors.AsType[*GroupError](err)
	if !partial || len(failed.Groups) != 1 || len(lists) != 1 {
		t.Errorf("got %v and %v, want one silent group", lists, err)
	}
	if client.Timeout != 0 {
		t.Error("changed the shared client")
	}
}
