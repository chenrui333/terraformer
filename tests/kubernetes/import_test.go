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
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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
	writeFile(t, config, fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: local
  cluster:
    server: %s
contexts:
- name: local
  context:
    cluster: local
current-context: local
`, api.URL))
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
	run := func(t *testing.T, dir, binary string, args ...string) {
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
		cmd.Env = []string{"HOME=" + root, "KUBECONFIG=" + config, "KUBE_CONFIG_PATH=" + config,
			"CHECKPOINT_DISABLE=1", "TF_CLI_CONFIG_FILE=" + rc, "GOMAXPROCS=2"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v\n%s", binary, args, err, out)
		}
	}
	for _, tc := range []struct{ provider, service, typ, id string }{
		{"kubernetes", "namespaces", "kubernetes_namespace_v1", "sample"},
		{"kubernetes", "configmaps", "kubernetes_config_map_v1", "sample/web"},
		{"helm", "release", "helm_release", "demo"},
	} {
		t.Run(tc.service, func(t *testing.T) {
			run(t, root, "terraformer", "import", tc.provider, "--resources="+tc.service, "--connect=false")
			dir := filepath.Join(root, "generated", tc.provider, tc.service)
			raw, err := os.ReadFile(filepath.Join(dir, "terraform.tfstate"))
			if err != nil {
				t.Fatal(err)
			}
			var state struct {
				Resources []struct {
					Type      string
					Instances []struct{ Attributes struct{ ID string } }
				}
			}
			if err := json.Unmarshal(raw, &state); err != nil {
				t.Fatal(err)
			}
			if len(state.Resources) != 1 || state.Resources[0].Type != tc.typ || len(state.Resources[0].Instances) != 1 || state.Resources[0].Instances[0].Attributes.ID != tc.id {
				t.Fatalf("expected one %s with ID %s, got %+v", tc.typ, tc.id, state)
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
						for _, file := range []string{"release.tf", "terraform.tfstate"} {
							data, err := os.ReadFile(filepath.Join(work, file))
							if err != nil || bytes.Contains(data, []byte("omit-this")) {
								t.Fatalf("missing or unsanitized %s: %v", file, err)
							}
						}
					}
					run(t, work, engine, "init", "-input=false", "-backend=false", "-no-color")
					run(t, work, engine, "validate", "-no-color")
					run(t, work, engine, "plan", "-detailed-exitcode", "-input=false", "-no-color")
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

func newFixtureAPI(t *testing.T) *httptest.Server {
	t.Helper()
	const namespace = `{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"sample","resourceVersion":"123","uid":"ns-1"},"status":{"phase":"Active"}}`
	const configMap = `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"namespace":"sample","name":"web","resourceVersion":"124","uid":"cm-1"},"data":{"environment":"dev"}}`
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
	secretList := `{"apiVersion":"v1","kind":"SecretList","items":[{"apiVersion":"v1","kind":"Secret","type":"helm.sh/release.v1","metadata":{"namespace":"sample","name":"sh.helm.release.v1.demo.v1","labels":{"owner":"helm","name":"demo","version":"1","status":"deployed"}},"data":{"release":"` + base64.StdEncoding.EncodeToString([]byte(encoded)) + `"}}]}`
	responses := map[string]string{
		"/api":                      `{"kind":"APIVersions","apiVersion":"v1","versions":["v1"]}`,
		"/apis":                     `{"kind":"APIGroupList","apiVersion":"v1","groups":[]}`,
		"/version":                  `{"major":"1","minor":"36","gitVersion":"v1.36.0"}`,
		"/api/v1":                   `{"kind":"APIResourceList","apiVersion":"v1","groupVersion":"v1","resources":[{"kind":"Namespace","name":"namespaces","namespaced":false,"verbs":["get","list"]},{"kind":"ConfigMap","name":"configmaps","namespaced":true,"verbs":["get","list"]}]}`,
		"/api/v1/namespaces":        `{"apiVersion":"v1","kind":"NamespaceList","items":[` + namespace + `]}`,
		"/api/v1/namespaces/sample": namespace,
		"/api/v1/configmaps":        `{"apiVersion":"v1","kind":"ConfigMapList","items":[` + configMap + `]}`,
		"/api/v1/namespaces/sample/configmaps/web": configMap,
		"/api/v1/secrets":                          secretList,
		"/api/v1/namespaces/sample/secrets":        secretList,
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, ok := responses[r.URL.Path]
		if !ok || r.Method != http.MethodGet || strings.TrimSpace(r.Header.Get("Authorization")) != "" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(data)); err != nil {
			t.Error(err)
		}
	}))
}
