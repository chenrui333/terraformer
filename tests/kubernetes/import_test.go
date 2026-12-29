// SPDX-License-Identifier: Apache-2.0

// Package kubernetes_test runs real Terraformer and provider binaries against
// a read-only loopback API. Only tests/providers/functional.sh runs it: it sets
// TFM_BINARY, TF_BINARY, TOFU_BINARY and TFM_PROVIDER_MIRROR in a container.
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

	"github.com/chenrui333/terraformer/tests/isolation"
)

func TestKubernetesAndHelmImport(t *testing.T) {
	if os.Getenv("TFM_BINARY") == "" {
		t.Skip("run the Provider qualification workflow with functional=true and provider=kubernetes")
	}
	if err := isolation.Require(); err != nil {
		t.Fatal(err)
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
			report := strings.ReplaceAll(tc.service, "/", "_") + ".json"
			args := []string{"import", tc.provider, "--resources=" + tc.service, "--connect=false", "--verbose"}
			if tc.service == "secrets" {
				// Even when selected, neither a controller-owned Secret nor a
				// Helm release record may be refreshed or exported.
				args = append(args, "--filter=Name=id;Value=sample/empty:sample/managed-web:sample/sh.helm.release.v1.demo.v1:sample/omit-this-chart-object:sample/omit-this-argo:sample/omit-this-eso")
			}
			api.seen.Clear()
			run(t, root, "terraformer", append(args, "--report="+report)...)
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
				api.checkInventory(t, dir, tc)
				if !bytes.Equal(before, api.readSafe(t, state)) {
					t.Fatal("unchanged cluster inventory produced different state")
				}
			})
			if tc.provider == "helm" {
				t.Run("externally-managed", func(t *testing.T) {
					state := filepath.Join(dir, "terraform.tfstate")
					before := api.readSafe(t, state)
					api.seen.Clear()
					runCommand(t, root, "terraformer", "externally managed", append(args, "--filter=release=sample/flux")...)
					api.require(t, identityPath, tc.read)
					if !bytes.Equal(before, api.readSafe(t, state)) {
						t.Fatal("rejected release replaced the previous state")
					}
				})
			}
			t.Run("denied", func(t *testing.T) {
				state := filepath.Join(dir, "terraform.tfstate")
				before := api.readSafe(t, state)
				api.denied.Store(tc.list)
				defer api.denied.Store("")
				api.seen.Clear()
				runCommand(t, root, "terraformer", tc.provider, args...)
				api.require(t, identityPath, tc.list)
				api.checkInventory(t, dir, tc)
				if !bytes.Equal(before, api.readSafe(t, state)) {
					t.Fatal("denied discovery replaced the previous state")
				}
			})
			if tc.service == "namespaces" || tc.typ == "kubernetes_manifest" || tc.service == "release" {
				t.Run("cluster-isolation", func(t *testing.T) {
					output := filepath.Join("replay", strings.ReplaceAll(tc.service, "/", "_"))
					planArgs := []string{"plan", tc.provider, "--resources=" + tc.service, "--connect=false", "--path-output=" + output}
					run(t, root, "terraformer", planArgs...)
					planPath := filepath.Join(root, output, tc.provider, "terraformer", "plan.json")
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
					replay := filepath.Join(root, output, tc.provider, tc.service)
					api.checkInventory(t, replay, tc)
					if !bytes.Equal(planned(t, before), planned(t, api.readSafe(t, filepath.Join(replay, "terraform.tfstate")))) {
						t.Fatal("replay wrote another state than the direct import")
					}
					runCommand(t, root, "terraformer", "different import scope", "import", tc.provider, "--resources="+tc.service, "--connect=false", "--path-output="+output)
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

// planned removes the private data and identity of the provider, which a saved
// plan never contains.
func planned(t *testing.T, data []byte) []byte {
	t.Helper()
	var state map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&state); err != nil {
		t.Fatal(err)
	}
	for _, resource := range state["resources"].([]any) {
		for _, instance := range resource.(map[string]any)["instances"].([]any) {
			for _, key := range []string{"private", "identity", "identity_schema_version"} {
				delete(instance.(map[string]any), key)
			}
		}
	}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	return data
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
	denied    atomic.Value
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
	api.denied.Store("")
	responses := map[string]string{
		"/api":     `{"kind":"APIVersions","apiVersion":"v1","versions":["v1"]}`,
		"/version": `{"major":"1","minor":"36","gitVersion":"v1.36.0"}`,
	}
	// Objects created by the control plane. Like the chart's copy of every
	// kind below, they have no individual GET route and must never be read.
	builtin := map[string]string{
		"namespaces":          `{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"kube-public"}}`,
		"configmaps":          `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"namespace":"sample","name":"kube-root-ca.crt"},"data":{"ca.crt":"omit-this-ca"}}`,
		"services":            `{"apiVersion":"v1","kind":"Service","metadata":{"namespace":"default","name":"kubernetes"},"spec":{"clusterIP":"10.96.0.1"}}`,
		"roles":               `{"metadata":{"namespace":"kube-public","name":"omit-this-role","labels":{"kubernetes.io/bootstrapping":"rbac-defaults"}}}`,
		"rolebindings":        `{"metadata":{"namespace":"kube-public","name":"omit-this-binding","labels":{"kubernetes.io/bootstrapping":"rbac-defaults"}}}`,
		"clusterroles":        `{"metadata":{"name":"omit-this-role","labels":{"kubernetes.io/bootstrapping":"rbac-defaults"}}}`,
		"clusterrolebindings": `{"metadata":{"name":"omit-this-binding","labels":{"kubernetes.io/bootstrapping":"rbac-defaults"}}}`,
		"priorityclasses":     `{"metadata":{"name":"system-omit-this-critical"},"value":2000000000}`,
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
		verbs := `"get","list"`
		collection := service[strings.LastIndex(service, "/")+1:]
		if typ == "kubernetes_manifest" {
			verbs += `,"create","delete","patch"` // Required of generic objects.
		}
		resources[version] = append(resources[version], fmt.Sprintf(`{"kind":%q,"name":%q,"namespaced":%t,"verbs":[%s]}`, header.Kind, collection, header.Metadata.Namespace != "", verbs))
		prefix := apiPath(version)
		list := prefix + "/" + collection
		if header.Metadata.Namespace != "" {
			prefix += "/namespaces/" + header.Metadata.Namespace
		}
		read := prefix + "/" + collection + "/" + header.Metadata.Name
		// The first page holds only objects that Terraform must not own.
		excluded := fmt.Sprintf(`{"metadata":{"namespace":%q,"name":"omit-this-chart-object","labels":{"app.kubernetes.io/managed-by":"Helm"},
			"annotations":{"meta.helm.sh/release-name":"demo","meta.helm.sh/release-namespace":"sample"}}}`, header.Metadata.Namespace)
		if service == "secrets" {
			excluded += `,{"metadata":{"namespace":"sample","name":"omit-this-argo","annotations":{"argocd.argoproj.io/tracking-id":"demo:/Secret:sample/omit-this-argo"}}},
				{"metadata":{"namespace":"sample","name":"omit-this-eso","managedFields":[{"manager":"external-secrets","operation":"Update","fieldsType":"FieldsV1","fieldsV1":{"f:data":{}}}]},"data":{"config":"` + encodedCanary + `"}}`
		}
		if object := builtin[service]; object != "" {
			excluded += "," + object
		}
		responses[list] = fmt.Sprintf(`{"apiVersion":%q,"kind":%q,"metadata":{"continue":"page-2"},"items":[%s]}`, version, header.Kind+"List", excluded)
		responses[list+"?page-2"] = fmt.Sprintf(`{"apiVersion":%q,"kind":%q,"items":[%s]}`, version, header.Kind+"List", object)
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
	add("serviceaccounts", "kubernetes_service_account_v1", "sample/observer",
		`{"apiVersion":"v1","kind":"ServiceAccount","metadata":{"namespace":"sample","name":"observer","resourceVersion":"140","uid":"sa-1"},
		"automountServiceAccountToken":false,"imagePullSecrets":[{"name":"registry-pull"}]}`, "registry-pull", "automount_service_account_token")
	add("limitranges", "kubernetes_limit_range_v1", "sample/container-defaults",
		`{"apiVersion":"v1","kind":"LimitRange","metadata":{"namespace":"sample","name":"container-defaults","resourceVersion":"141","uid":"lr-1"},
		"spec":{"limits":[{"type":"Container","default":{"cpu":"500m"},"defaultRequest":{"cpu":"50m"},"max":{"memory":"2Gi"}}]}}`, "Container", "500m", "50m", "2Gi")
	add("resourcequotas", "kubernetes_resource_quota_v1", "sample/compute",
		`{"apiVersion":"v1","kind":"ResourceQuota","metadata":{"namespace":"sample","name":"compute","resourceVersion":"142","uid":"rq-1"},
		"spec":{"hard":{"requests.cpu":"4","limits.memory":"16Gi","pods":"20"},"scopes":["NotTerminating"]},"status":{"used":{"pods":"2"}}}`, "requests.cpu", "limits.memory", "16Gi", "NotTerminating")
	add("persistentvolumeclaims", "kubernetes_persistent_volume_claim_v1", "sample/data",
		`{"apiVersion":"v1","kind":"PersistentVolumeClaim","metadata":{"namespace":"sample","name":"data","resourceVersion":"143","uid":"pvc-1",
			"annotations":{"pv.kubernetes.io/bind-completed":"yes"},"finalizers":["kubernetes.io/pvc-protection"]},
		"spec":{"accessModes":["ReadWriteOnce"],"resources":{"requests":{"storage":"10Gi"}},"storageClassName":"fast","volumeMode":"Filesystem","volumeName":"pvc-volume-1"},
		"status":{"phase":"Bound"}}`, "ReadWriteOnce", "10Gi", "fast", "pvc-volume-1", "wait_until_bound")
	// Empty selectors and an empty egress rule all mean "everything".
	add("networkpolicies", "kubernetes_network_policy_v1", "sample/isolate",
		`{"apiVersion":"networking.k8s.io/v1","kind":"NetworkPolicy","metadata":{"namespace":"sample","name":"isolate","resourceVersion":"144","uid":"np-1"},
		"spec":{"podSelector":{},"policyTypes":["Ingress","Egress"],"egress":[{}],"ingress":[
			{"from":[{"namespaceSelector":{}},{"ipBlock":{"cidr":"10.0.0.0/8","except":["10.1.0.0/16"]}}],"ports":[{"port":"http","protocol":"TCP"},{"port":8000,"endPort":8010,"protocol":"TCP"}]},
			{"from":[{"namespaceSelector":{"matchLabels":{"team":"platform"}},"podSelector":{}}]}]}}`,
		"pod_selector", "namespace_selector", "egress", "10.1.0.0/16", "8010", "platform")
	add("ingresses", "kubernetes_ingress_v1", "sample/web",
		`{"apiVersion":"networking.k8s.io/v1","kind":"Ingress","metadata":{"namespace":"sample","name":"web","resourceVersion":"145","uid":"ing-1"},
		"spec":{"ingressClassName":"public","tls":[{"hosts":["web.example.test"],"secretName":"web-tls"}],
			"rules":[{"host":"web.example.test","http":{"paths":[{"path":"/api","pathType":"Prefix","backend":{"service":{"name":"web","port":{"number":80}}}}]}}]},
		"status":{"loadBalancer":{"ingress":[{"ip":"192.0.2.20"}]}}}`, "public", "web.example.test", "web-tls", "Prefix")
	add("ingressclasses", "kubernetes_ingress_class_v1", "public",
		`{"apiVersion":"networking.k8s.io/v1","kind":"IngressClass","metadata":{"name":"public","resourceVersion":"146","uid":"ic-1"},
		"spec":{"controller":"example.test/ingress","parameters":{"apiGroup":"example.test","kind":"IngressParameters","name":"public","scope":"Cluster"}}}`, "example.test/ingress", "IngressParameters")
	add("horizontalpodautoscalers", "kubernetes_horizontal_pod_autoscaler_v2", "sample/web",
		`{"apiVersion":"autoscaling/v2","kind":"HorizontalPodAutoscaler","metadata":{"namespace":"sample","name":"web","resourceVersion":"147","uid":"hpa-1"},
		"spec":{"minReplicas":2,"maxReplicas":9,"scaleTargetRef":{"apiVersion":"apps/v1","kind":"Deployment","name":"web"},
			"metrics":[{"type":"Resource","resource":{"name":"cpu","target":{"type":"Utilization","averageUtilization":65}}}],
			"behavior":{"scaleDown":{"stabilizationWindowSeconds":240,"selectPolicy":"Min","policies":[{"type":"Percent","value":25,"periodSeconds":45}]},
				"scaleUp":{"stabilizationWindowSeconds":0,"selectPolicy":"Max","policies":[{"type":"Pods","value":4,"periodSeconds":15}]}}},
		"status":{"currentReplicas":2,"desiredReplicas":2}}`, "Utilization", "65", "240", "Percent", "Pods")
	add("poddisruptionbudgets", "kubernetes_pod_disruption_budget_v1", "sample/web",
		`{"apiVersion":"policy/v1","kind":"PodDisruptionBudget","metadata":{"namespace":"sample","name":"web","resourceVersion":"148","uid":"pdb-1","generation":1},
		"spec":{"minAvailable":"50%","selector":{"matchLabels":{"app":"web"}}},"status":{"disruptionsAllowed":1}}`, "min_available", "50%", "web")
	add("storageclasses", "kubernetes_storage_class_v1", "fast",
		`{"apiVersion":"storage.k8s.io/v1","kind":"StorageClass","metadata":{"name":"fast","resourceVersion":"149","uid":"sc-1"},
		"provisioner":"ebs.csi.aws.com","parameters":{"type":"gp3","csi.storage.k8s.io/fstype":"ext4"},"reclaimPolicy":"Retain","allowVolumeExpansion":false,
		"volumeBindingMode":"WaitForFirstConsumer","mountOptions":["noatime"],
		"allowedTopologies":[{"matchLabelExpressions":[{"key":"topology.kubernetes.io/zone","values":["zone-a","zone-b"]}]}]}`,
		"ebs.csi.aws.com", "csi.storage.k8s.io/fstype", "Retain", "WaitForFirstConsumer", "noatime", "zone-b")
	add("priorityclasses", "kubernetes_priority_class_v1", "batch-low",
		`{"apiVersion":"scheduling.k8s.io/v1","kind":"PriorityClass","metadata":{"name":"batch-low","resourceVersion":"150","uid":"pc-1","generation":1},
		"value":1200,"description":"Interruptible batch work","preemptionPolicy":"Never"}`, "1200", "Interruptible batch work", "Never")
	const podDefaults = `"automountServiceAccountToken":false,"enableServiceLinks":true,"dnsPolicy":"ClusterFirst","schedulerName":"default-scheduler",
				"terminationGracePeriodSeconds":30,"volumes":[{"name":"scratch","emptyDir":{}}],
				"containers":[{"name":"agent","image":"example.invalid/agent:2.0","imagePullPolicy":"IfNotPresent",
					"terminationMessagePath":"/dev/termination-log","terminationMessagePolicy":"File",
					"resources":{"requests":{"cpu":"20m"}},"volumeMounts":[{"name":"scratch","mountPath":"/scratch"}]}]`
	add("daemonsets", "kubernetes_daemon_set_v1", "sample/agent",
		`{"apiVersion":"apps/v1","kind":"DaemonSet","metadata":{"namespace":"sample","name":"agent","resourceVersion":"151","uid":"ds-1","generation":1,
			"annotations":{"deprecated.daemonset.template.generation":"1"}},
		"spec":{"selector":{"matchLabels":{"app":"agent"}},"revisionHistoryLimit":10,"updateStrategy":{"type":"RollingUpdate","rollingUpdate":{"maxSurge":0,"maxUnavailable":"10%"}},
			"template":{"metadata":{"labels":{"app":"agent"}},"spec":{"restartPolicy":"Always","tolerations":[{"key":"dedicated","operator":"Exists","effect":"NoSchedule"}],`+podDefaults+`}}},
		"status":{"observedGeneration":1,"desiredNumberScheduled":2,"numberReady":2}}`, "example.invalid/agent:2.0", "10%", "dedicated", "empty_dir", "wait_for_rollout")
	// The provider writes completions and parallelism explicitly. It cannot
	// represent a job template that leaves them unset.
	add("cronjobs", "kubernetes_cron_job_v1", "sample/report",
		`{"apiVersion":"batch/v1","kind":"CronJob","metadata":{"namespace":"sample","name":"report","resourceVersion":"152","uid":"cj-1","generation":1},
		"spec":{"schedule":"15 3 * * *","timeZone":"Etc/UTC","concurrencyPolicy":"Forbid","suspend":false,"successfulJobsHistoryLimit":2,"failedJobsHistoryLimit":1,
			"jobTemplate":{"metadata":{},"spec":{"backoffLimit":4,"completions":1,"parallelism":1,"manualSelector":false,
				"template":{"metadata":{"labels":{"app":"report"}},"spec":{"restartPolicy":"OnFailure",`+podDefaults+`}}}}},
		"status":{"lastScheduleTime":"2026-12-20T03:15:00Z"}}`, "15 3 * * *", "Etc/UTC", "Forbid", "OnFailure", "empty_dir")
	// The state holds this object as dynamic values. The provider completes it
	// with the types from the definition, and with null for each absent field.
	resources["apiextensions.k8s.io/v1"] = []string{`{"kind":"CustomResourceDefinition","name":"customresourcedefinitions","namespaced":false,"verbs":["get","list"]}`}
	responses["/apis/apiextensions.k8s.io/v1/customresourcedefinitions"] = `{"apiVersion":"apiextensions.k8s.io/v1","kind":"CustomResourceDefinitionList","items":[
		{"apiVersion":"apiextensions.k8s.io/v1","kind":"CustomResourceDefinition","metadata":{"name":"widgets.example.test"},
			"spec":{"group":"example.test","names":{"kind":"Widget","plural":"widgets"},"scope":"Namespaced","versions":[{"name":"v1","served":true,"storage":true,"schema":{"openAPIV3Schema":{"type":"object","properties":{
				"spec":{"type":"object","properties":{"size":{"type":"integer"},"enabled":{"type":"boolean"},"note":{"type":"string"},"mode":{"type":"string","nullable":true,"default":"auto"},
					"zones":{"type":"array","items":{"type":"string"}},"limits":{"type":"object","additionalProperties":{"type":"integer"}}}}}}}}]}}]}`
	responses["/openapi/v2"] = `{"swagger":"2.0","info":{"title":"fixture","version":"1"},"paths":{},"definitions":{"io.k8s.apimachinery.pkg.apis.meta.v1.ObjectMeta":{"type":"object","properties":{
		"name":{"type":"string"},"namespace":{"type":"string"},"uid":{"type":"string"},"resourceVersion":{"type":"string"},"finalizers":{"type":"array","items":{"type":"string"}},
		"labels":{"type":"object","additionalProperties":{"type":"string"}},"annotations":{"type":"object","additionalProperties":{"type":"string"}}}}}}`
	add("example.test/v1/widgets", "kubernetes_manifest", "",
		`{"apiVersion":"example.test/v1","kind":"Widget","metadata":{"namespace":"sample","name":"demo","resourceVersion":"153","uid":"widget-1","labels":{"team":"platform"}},
		"spec":{"size":3,"enabled":false,"mode":null,"zones":["zone-a","zone-b"],"limits":{"cores":8}},"status":{"phase":"Ready"}}`, "platform", "zone-b", "cores")
	// Only qualify an empty, user-owned Secret. The provider reads data into
	// state for populated Secrets; an empty plan would not prove redaction.
	const emptySecret = `{"apiVersion":"v1","kind":"Secret","type":"Opaque","metadata":{"namespace":"sample","name":"empty","resourceVersion":"131","uid":"empty-1"}}`
	add("secrets", "kubernetes_secret_v1", "sample/empty", emptySecret, "Opaque")
	var groups []string
	for version, kinds := range resources {
		if name, v, ok := strings.Cut(version, "/"); ok {
			served := fmt.Sprintf(`{"groupVersion":%q,"version":%q}`, version, v)
			groups = append(groups, fmt.Sprintf(`{"name":%q,"versions":[%s],"preferredVersion":%s}`, name, served, served))
		}
		responses[apiPath(version)] = fmt.Sprintf(`{"kind":"APIResourceList","apiVersion":"v1","groupVersion":%q,"resources":[%s]}`, version, strings.Join(kinds, ","))
	}
	slices.Sort(groups)
	responses["/apis"] = `{"kind":"APIGroupList","apiVersion":"v1","groups":[` + strings.Join(groups, ",") + `]}`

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
	responses[secretPath] = strings.Replace(responses[secretPath], `"items":[`, `"items":[`+managed+`,`+helmSecret+`,`, 1)
	const helmRead = "/api/v1/namespaces/sample/secrets"
	helmList := `{"apiVersion":"v1","kind":"SecretList","items":[` + helmSecret + `]}`
	responses[helmRead] = helmList
	fluxBody := base64.StdEncoding.EncodeToString([]byte(strings.Replace(release, `"demo"`, `"flux"`, 1)))
	fluxStored := base64.StdEncoding.EncodeToString([]byte(fluxBody))
	api.forbidden = append(api.forbidden, fluxBody, fluxStored)
	fluxSecret := `{"apiVersion":"v1","kind":"Secret","type":"helm.sh/release.v1","metadata":{"namespace":"sample","name":"sh.helm.release.v1.flux.v1","labels":{"owner":"helm","name":"flux","version":"1","status":"deployed"},
		"ownerReferences":[{"apiVersion":"helm.toolkit.fluxcd.io/v2","kind":"HelmRelease","name":"omit-this-owner","uid":"omit-this-uid"}]},"data":{"release":"` + fluxStored + `"}}`
	helmListAll := `{"apiVersion":"v1","kind":"SecretList","items":[` + helmSecret + `,` + fluxSecret + `]}`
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
		query := r.URL.Query()
		if token := query.Get("continue"); token != "" {
			data, ok = responses[r.URL.Path+"?"+token]
		}
		if r.URL.Path == secretPath && query.Get("labelSelector") == "owner=helm" {
			data = helmListAll
		}
		if r.URL.Path == helmRead && query.Get("labelSelector") == "name=flux,owner=helm" {
			data = `{"apiVersion":"v1","kind":"SecretList","items":[` + fluxSecret + `]}`
		}
		if !ok || r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer omit-this-auth-token" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		api.seen.Store(r.URL.Path, true)
		w.Header().Set("Content-Type", "application/json")
		if api.denied.Load() == r.URL.Path {
			w.WriteHeader(http.StatusForbidden)
			data = `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,"message":"list is forbidden"}`
		}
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
