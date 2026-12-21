// SPDX-License-Identifier: Apache-2.0

// Package kubernetes_test runs real Terraformer and provider binaries against
// a read-only loopback API. Set TFM_BINARY (built with tfm_select,tfm_kubernetes,
// tfm_helm), TF_BINARY and TOFU_BINARY to absolute executable paths, and
// TFM_PROVIDER_MIRROR to an unpacked filesystem mirror under registry.terraform.io.
package kubernetes_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestKubernetesAndHelmImport(t *testing.T) {
	if os.Getenv("TFM_BINARY") == "" {
		t.Skip("set TFM_BINARY to run the offline provider qualification")
	}
	root := t.TempDir()
	mirror := filepath.Join(root, ".terraform", "providers")
	for name, version := range map[string]string{"kubernetes": "3.6.0", "helm": "3.3.0"} {
		suffix := filepath.Join("hashicorp", name, version, runtime.GOOS+"_"+runtime.GOARCH)
		src := filepath.Join(os.Getenv("TFM_PROVIDER_MIRROR"), "registry.terraform.io", suffix)
		files, err := filepath.Glob(filepath.Join(src, "terraform-provider-"+name+"_v"+version+"*"))
		if err != nil || len(files) != 1 || !filepath.IsAbs(src) {
			t.Fatalf("expected one provider binary in %s: %v", src, err)
		}
		for _, registry := range []string{"registry.terraform.io", "registry.opentofu.org"} {
			dir := filepath.Join(mirror, registry, suffix)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(files[0], filepath.Join(dir, filepath.Base(files[0]))); err != nil {
				t.Fatal(err)
			}
		}
	}
	api := newFixtureAPI(t)
	defer api.Close()
	config := filepath.Join(root, "kubeconfig")
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.Certificate().Raw})
	api.forbidden = append(api.forbidden, base64.StdEncoding.EncodeToString(ca), api.URL, config)
	writeFile(t, config, fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: local
  cluster:
    server: %s
    certificate-authority-data: %s
users:
- name: reader
  user:
    token: omit-this-auth-token
contexts:
- name: local
  context:
    cluster: local
    user: reader
current-context: local
`, api.URL, base64.StdEncoding.EncodeToString(ca)))
	rc := filepath.Join(root, "cli.rc")
	writeFile(t, rc, fmt.Sprintf("provider_installation {\n  filesystem_mirror { path = %q }\n}\n", mirror))
	for name, variable := range map[string]string{"terraformer": "TFM_BINARY", "terraform": "TF_BINARY", "tofu": "TOFU_BINARY"} {
		path := os.Getenv(variable)
		if !filepath.IsAbs(path) {
			t.Fatalf("set %s to an absolute executable path", variable)
		}
		if err := os.Symlink(path, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", root)
	runCommand := func(t *testing.T, dir, binary, failure string, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		var cmd *exec.Cmd
		switch binary {
		case "terraformer":
			cmd = exec.CommandContext(ctx, "terraformer", args...)
		case "terraform":
			cmd = exec.CommandContext(ctx, "terraform", args...)
		case "tofu":
			cmd = exec.CommandContext(ctx, "tofu", args...)
		default:
			t.Fatalf("unknown CLI %q", binary)
		}
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + root, "CHECKPOINT_DISABLE=1", "TF_CLI_CONFIG_FILE=" + rc, "GOMAXPROCS=2"}
		switch {
		case binary != "terraformer":
			cmd.Env = append(cmd.Env, "KUBE_CONFIG_PATH="+config)
		case len(args) >= 2 && args[1] == "plan":
			cmd.Env = append(cmd.Env, "KUBECONFIG="+filepath.Join(root, "missing"))
		default:
			// Terraformer must supply the provider's KUBE_CONFIG_PATH itself.
			cmd.Env = append(cmd.Env, "KUBECONFIG="+config)
		}
		out, err := cmd.CombinedOutput()
		api.checkSafe(t, binary, out)
		if failure != "" {
			if err == nil || !bytes.Contains(out, []byte(failure)) {
				t.Fatalf("%s %v: expected %q, got %v\n%s", binary, args, failure, err, out)
			}
		} else if err != nil {
			t.Fatalf("%s %v: %v\n%s", binary, args, err, out)
		}
	}
	run := func(t *testing.T, dir, binary string, args ...string) {
		t.Helper()
		runCommand(t, dir, binary, "", args...)
	}
	for _, tc := range api.cases {
		t.Run(tc.service, func(t *testing.T) {
			report := tc.service + ".json"
			args := []string{"import", tc.provider, "--resources=" + tc.service, "--connect=false", "--verbose", "--report=" + report}
			if tc.service == "secrets" {
				// Exclude Helm storage explicitly. Even when selected, the
				// controller-owned Secret must not be refreshed or exported.
				args = append(args, "--filter=Name=id;Value=sample/empty:sample/managed-web")
			}
			api.seen.Clear()
			run(t, root, "terraformer", args...)
			api.require(t, identityPath, tc.list, tc.read)
			api.readSafe(t, filepath.Join(root, report))
			dir := filepath.Join(root, "generated", tc.provider, tc.service)
			api.checkInventory(t, dir, tc)
			t.Run("rediscovery", func(t *testing.T) {
				state := filepath.Join(dir, "terraform.tfstate")
				before := api.readSafe(t, state)
				api.seen.Clear()
				run(t, root, "terraformer", args...)
				api.require(t, identityPath, tc.list, tc.read)
				api.readSafe(t, filepath.Join(root, report))
				api.checkInventory(t, dir, tc)
				if !bytes.Equal(before, api.readSafe(t, state)) {
					t.Fatal("unchanged cluster inventory produced different state")
				}
			})
			if tc.service == "namespaces" || tc.service == "release" {
				t.Run("cluster-isolation", func(t *testing.T) {
					planArgs := []string{"plan", tc.provider, "--resources=" + tc.service, "--connect=false", "--path-output=replay"}
					run(t, root, "terraformer", planArgs...)
					planPath := filepath.Join(root, "replay", tc.provider, "terraformer", "plan.json")
					original := api.readSafe(t, planPath)
					var saved struct {
						VerifiedScope string
						Args          []string
					}
					if err := json.Unmarshal(original, &saved); err != nil || len(saved.VerifiedScope) != 64 || len(saved.Args) != 0 {
						t.Fatalf("missing credential-free scope: %v", err)
					}
					api.replaced.Store(true)
					defer api.replaced.Store(false)
					state := filepath.Join(dir, "terraform.tfstate")
					before := api.readSafe(t, state)
					runCommand(t, root, "terraformer", "different import scope", args...)
					runCommand(t, root, "terraformer", "different import scope", planArgs...)
					if !bytes.Equal(before, api.readSafe(t, state)) || !bytes.Equal(original, api.readSafe(t, planPath)) {
						t.Fatal("another cluster replaced the original state or plan")
					}
					api.seen.Clear()
					run(t, root, "terraformer", "import", "plan", planPath)
					api.seen.Range(func(_, _ any) bool {
						t.Error("offline replay contacted the API")
						return false
					})
					api.checkInventory(t, filepath.Join(root, "replay", tc.provider, tc.service), tc)
					runCommand(t, root, "terraformer", "different import scope", "import", tc.provider, "--resources="+tc.service, "--connect=false", "--path-output=replay")
				})
			}
			for _, engine := range []string{"terraform", "tofu"} {
				t.Run(engine, func(t *testing.T) {
					work := t.TempDir()
					if err := os.CopyFS(work, os.DirFS(dir)); err != nil {
						t.Fatal(err)
					}
					if tc.provider == "helm" {
						// Only the chart name is stored on the release. Supply the
						// original chart locally, without editing HCL or state.
						writeFile(t, filepath.Join(work, "samplechart", "Chart.yaml"), chartMetadata)
					}
					run(t, work, engine, "init", "-input=false", "-backend=false", "-no-color")
					run(t, work, engine, "validate", "-no-color")
					api.seen.Clear()
					run(t, work, engine, "plan", "-detailed-exitcode", "-input=false", "-no-color")
					api.require(t, tc.read)
				})
			}
		})
	}
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

const chartMetadata = `{"apiVersion":"v2","name":"samplechart","version":"1.0.0","appVersion":"4.0.0"}`

type importCase struct {
	provider, service, typ, id string
	list, read                 string
	want                       []string
}

type fixtureAPI struct {
	*httptest.Server
	cases     []importCase
	seen      sync.Map
	replaced  atomic.Bool
	forbidden []string
}

func (api *fixtureAPI) require(t *testing.T, paths ...string) {
	t.Helper()
	if _, listed := api.seen.Load(secretPath); listed && !slices.Contains(paths, secretPath) {
		t.Fatal("unexpected cluster-wide Secret list")
	}
	for _, path := range paths {
		if _, ok := api.seen.Load(path); !ok {
			t.Fatalf("missing GET %s", path)
		}
	}
}

func (api *fixtureAPI) checkSafe(t *testing.T, source string, data []byte) {
	t.Helper()
	for _, marker := range api.forbidden {
		if bytes.Contains(data, []byte(marker)) {
			t.Fatalf("protected fixture data leaked into %s", source)
		}
	}
}

func (api *fixtureAPI) readSafe(t *testing.T, file string) []byte {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	api.checkSafe(t, file, data)
	return data
}

func (api *fixtureAPI) checkInventory(t *testing.T, dir string, tc importCase) {
	t.Helper()
	var raw, hcl []byte
	resourceFile := strings.TrimPrefix(tc.typ, tc.provider+"_") + ".tf"
	err := fs.WalkDir(os.DirFS(dir), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data := api.readSafe(t, filepath.Join(dir, path))
		switch path {
		case "terraform.tfstate":
			raw = data
		case resourceFile:
			hcl = data
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		Resources []struct {
			Mode, Type string
			Instances  []struct{ Attributes struct{ ID string } }
		}
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Resources) != 1 || state.Resources[0].Mode != "managed" || state.Resources[0].Type != tc.typ || len(state.Resources[0].Instances) != 1 || state.Resources[0].Instances[0].Attributes.ID != tc.id {
		t.Fatalf("expected one %s with ID %s, got %+v", tc.typ, tc.id, state)
	}
	for _, marker := range tc.want {
		if !bytes.Contains(raw, []byte(marker)) || !bytes.Contains(hcl, []byte(marker)) {
			t.Fatalf("%s: missing %q in refreshed state or HCL", tc.typ, marker)
		}
	}
}

const secretPath = "/api/v1/secrets"
const identityPath = "/api/v1/namespaces/kube-system"

func newFixtureAPI(t *testing.T) *fixtureAPI {
	t.Helper()
	const canary = "omit-this-controller-data"
	encodedCanary := base64.StdEncoding.EncodeToString([]byte(canary))
	api := &fixtureAPI{forbidden: []string{"omit-this", encodedCanary}}
	responses := map[string]string{
		"/api": `{"kind":"APIVersions","apiVersion":"v1","versions":["v1"]}`,
		"/apis": `{"kind":"APIGroupList","apiVersion":"v1","groups":[
			{"name":"apps","versions":[{"groupVersion":"apps/v1","version":"v1"}],"preferredVersion":{"groupVersion":"apps/v1","version":"v1"}},
			{"name":"rbac.authorization.k8s.io","versions":[{"groupVersion":"rbac.authorization.k8s.io/v1","version":"v1"}],"preferredVersion":{"groupVersion":"rbac.authorization.k8s.io/v1","version":"v1"}}]}`,
		"/version": `{"major":"1","minor":"36","gitVersion":"v1.36.0"}`,
	}
	resources := map[string][]string{}
	add := func(service, typ, id, object string, want ...string) {
		t.Helper()
		var header struct {
			APIVersion, Kind string
			Metadata         struct{ Namespace, Name string }
		}
		if err := json.Unmarshal([]byte(object), &header); err != nil {
			t.Fatal(err)
		}
		version := header.APIVersion
		resources[version] = append(resources[version], fmt.Sprintf(`{"kind":%q,"name":%q,"namespaced":%t,"verbs":["get","list"]}`, header.Kind, service, header.Metadata.Namespace != ""))
		prefix := apiPath(version)
		list := prefix + "/" + service
		if header.Metadata.Namespace != "" {
			prefix += "/namespaces/" + header.Metadata.Namespace
		}
		read := prefix + "/" + service + "/" + header.Metadata.Name
		responses[list] = fmt.Sprintf(`{"apiVersion":%q,"kind":%q,"items":[%s]}`, version, header.Kind+"List", object)
		responses[read] = object
		api.cases = append(api.cases, importCase{"kubernetes", service, typ, id, list, read, want})
	}

	add("namespaces", "kubernetes_namespace_v1", "sample",
		`{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"sample","resourceVersion":"123","uid":"ns-1"},"status":{"phase":"Active"}}`, "sample")
	add("configmaps", "kubernetes_config_map_v1", "sample/web",
		`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"namespace":"sample","name":"web","resourceVersion":"124","uid":"cm-1"},"data":{"environment":"dev"}}`, "environment", "dev")
	add("deployments", "kubernetes_deployment_v1", "sample/web",
		`{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"namespace":"sample","name":"web","resourceVersion":"125","uid":"deploy-1","generation":1},
		"spec":{"replicas":2,"selector":{"matchLabels":{"app":"web"}},"progressDeadlineSeconds":600,"revisionHistoryLimit":10,
			"strategy":{"type":"RollingUpdate","rollingUpdate":{"maxSurge":"25%","maxUnavailable":"25%"}},
			"template":{"metadata":{"labels":{"app":"web"}},"spec":{
				"automountServiceAccountToken":false,"enableServiceLinks":true,"restartPolicy":"Always",
				"dnsPolicy":"ClusterFirst","schedulerName":"default-scheduler","terminationGracePeriodSeconds":30,
				"containers":[{"name":"web","image":"example.invalid/web:1.0","imagePullPolicy":"IfNotPresent",
					"terminationMessagePath":"/dev/termination-log","terminationMessagePolicy":"File",
					"resources":{"requests":{"cpu":"100m","memory":"64Mi"},"limits":{"cpu":"500m","memory":"128Mi"}},
					"env":[{"name":"APP_CONFIG","valueFrom":{"secretKeyRef":{"name":"managed-web","key":"config"}}}]}]}}},
		"status":{"observedGeneration":1,"replicas":2,"readyReplicas":2,"availableReplicas":2,"updatedReplicas":2}}`,
		"example.invalid/web:1.0", "100m", "APP_CONFIG", "secret_key_ref", "managed-web")
	add("services", "kubernetes_service_v1", "sample/web",
		`{"apiVersion":"v1","kind":"Service","metadata":{"namespace":"sample","name":"web","resourceVersion":"126","uid":"svc-1"},
		"spec":{"type":"LoadBalancer","selector":{"app":"web"},"clusterIP":"10.96.0.42","clusterIPs":["10.96.0.42"],
			"ipFamilies":["IPv4"],"ipFamilyPolicy":"SingleStack","sessionAffinity":"None","internalTrafficPolicy":"Cluster",
			"externalTrafficPolicy":"Local","allocateLoadBalancerNodePorts":true,"healthCheckNodePort":32001,
			"ports":[{"name":"public-http","protocol":"TCP","port":80,"targetPort":8080,"nodePort":32000}]},
		"status":{"loadBalancer":{"ingress":[{"ip":"192.0.2.10"}]}}}`, "LoadBalancer", "public-http", "8080", "32001")
	add("roles", "kubernetes_role_v1", "sample/web-reader",
		`{"apiVersion":"rbac.authorization.k8s.io/v1","kind":"Role","metadata":{"namespace":"sample","name":"web-reader","resourceVersion":"127","uid":"role-1"},
		"rules":[{"apiGroups":["apps"],"resources":["deployments"],"resourceNames":["web"],"verbs":["get","watch"]}]}`, "deployments", "watch", "resource_names")
	add("rolebindings", "kubernetes_role_binding_v1", "sample/read-web",
		`{"apiVersion":"rbac.authorization.k8s.io/v1","kind":"RoleBinding","metadata":{"namespace":"sample","name":"read-web","resourceVersion":"128","uid":"rb-1"},
		"roleRef":{"apiGroup":"rbac.authorization.k8s.io","kind":"Role","name":"web-reader"},
		"subjects":[{"kind":"ServiceAccount","namespace":"sample","name":"observer"}]}`, "web-reader", "observer", "ServiceAccount")
	add("clusterroles", "kubernetes_cluster_role_v1", "inventory-reader",
		`{"apiVersion":"rbac.authorization.k8s.io/v1","kind":"ClusterRole","metadata":{"name":"inventory-reader","resourceVersion":"129","uid":"cr-1"},
		"rules":[{"apiGroups":["apps"],"resources":["statefulsets","deployments"],"verbs":["list","watch"]}]}`, "statefulsets", "deployments", "watch")
	add("clusterrolebindings", "kubernetes_cluster_role_binding_v1", "read-inventory",
		`{"apiVersion":"rbac.authorization.k8s.io/v1","kind":"ClusterRoleBinding","metadata":{"name":"read-inventory","resourceVersion":"130","uid":"crb-1"},
		"roleRef":{"apiGroup":"rbac.authorization.k8s.io","kind":"ClusterRole","name":"inventory-reader"},
		"subjects":[{"kind":"ServiceAccount","namespace":"sample","name":"observer"}]}`, "inventory-reader", "observer", "sample")
	// Only qualify an empty, user-owned Secret. The provider reads data into
	// state for populated Secrets; an empty plan would not prove redaction.
	const emptySecret = `{"apiVersion":"v1","kind":"Secret","type":"Opaque","metadata":{"namespace":"sample","name":"empty","resourceVersion":"131","uid":"empty-1"}}`
	add("secrets", "kubernetes_secret_v1", "sample/empty", emptySecret, "Opaque")
	for version, kinds := range resources {
		responses[apiPath(version)] = fmt.Sprintf(`{"kind":"APIResourceList","apiVersion":"v1","groupVersion":%q,"resources":[%s]}`, version, strings.Join(kinds, ","))
	}

	const release = `{"name":"demo","namespace":"sample","version":1,"info":{"status":"deployed","description":"omit-this-secret","notes":"omit-this-note"},"chart":{"metadata":` + chartMetadata + `},"config":{"message":"omit-this-value"},"manifest":"# omit-this-manifest"}`
	var compressed bytes.Buffer
	w := gzip.NewWriter(&compressed)
	if _, err := w.Write([]byte(release)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	encoded := base64.StdEncoding.EncodeToString(compressed.Bytes())
	stored := base64.StdEncoding.EncodeToString([]byte(encoded))
	api.forbidden = append(api.forbidden, encoded, stored)
	helmSecret := `{"apiVersion":"v1","kind":"Secret","type":"helm.sh/release.v1","metadata":{"namespace":"sample","name":"sh.helm.release.v1.demo.v1","labels":{"owner":"helm","name":"demo","version":"1","status":"deployed"}},"data":{"release":"` + stored + `"}}`
	managed := `{"apiVersion":"v1","kind":"Secret","type":"Opaque","metadata":{"namespace":"sample","name":"managed-web",
		"ownerReferences":[{"apiVersion":"apps/v1","kind":"Deployment","name":"web","uid":"deploy-1","controller":true}]},"data":{"config":"` + encodedCanary + `"}}`
	// Deliberately provide no individual GET route for either excluded Secret.
	responses[secretPath] = `{"apiVersion":"v1","kind":"SecretList","items":[` + emptySecret + `,` + managed + `,` + helmSecret + `]}`
	const helmRead = "/api/v1/namespaces/sample/secrets"
	helmList := `{"apiVersion":"v1","kind":"SecretList","items":[` + helmSecret + `]}`
	responses[helmRead] = helmList
	api.cases = append(api.cases, importCase{"helm", "release", "helm_release", "demo", secretPath, helmRead, []string{"samplechart"}})

	api.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, ok := responses[r.URL.Path]
		if r.URL.Path == identityPath {
			uid := "omit-this-cluster-uid"
			if api.replaced.Load() {
				uid = "omit-this-replacement-uid"
			}
			data, ok = fmt.Sprintf(`{"kind":"Namespace","apiVersion":"v1","metadata":{"name":"kube-system","uid":%q}}`, uid), true
		}
		if r.URL.Path == secretPath && r.URL.Query().Get("labelSelector") == "owner=helm" {
			data = helmList
		}
		if !ok || r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer omit-this-auth-token" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		api.seen.Store(r.URL.Path, true)
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(data)); err != nil {
			t.Error(err)
		}
	}))
	return api
}

func apiPath(version string) string {
	if version == "v1" {
		return "/api/v1"
	}
	return "/apis/" + version
}
