// SPDX-License-Identifier: Apache-2.0

package cluster

import (
	"os"
	"slices"
	"strings"
	"testing"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

func TestEmptyKubeconfigListRejectsFallback(t *testing.T) {
	t.Setenv("KUBE_CONFIG_PATH", "")
	t.Setenv("KUBE_CONFIG_PATHS", string(os.PathListSeparator))
	t.Setenv("KUBE_HOST", "")
	_, err := resolve("", clientcmd.ConfigOverrides{}, func() (*rest.Config, error) {
		t.Fatal("empty path list selected in-cluster credentials")
		return nil, nil
	})
	if err == nil {
		t.Fatal("accepted an explicit kubeconfig list without a path")
	}
}

func TestInClusterCredentials(t *testing.T) {
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if key == "KUBECONFIG" || strings.HasPrefix(key, "KUBE_") {
			t.Setenv(key, "")
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	const file = "/mounted/token"
	for _, tc := range []struct {
		name, helm, provider, wantToken, wantFile, childToken string
	}{
		{"mounted", "", "", "mounted-token", file, ""},
		{"helm override", "helm-token", "", "helm-token", "", "helm-token"},
		{"provider override", "helm-token", "provider-token", "provider-token", "", "provider-token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("KUBE_TOKEN", tc.provider)
			var overrides clientcmd.ConfigOverrides
			overrides.AuthInfo.Token = tc.helm
			s, err := resolve("", overrides, func() (*rest.Config, error) {
				return &rest.Config{Host: "https://cluster.example", BearerToken: "mounted-token", BearerTokenFile: file}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if s.Config.BearerToken != tc.wantToken || s.Config.BearerTokenFile != tc.wantFile {
				t.Fatal("discovery did not respect explicit authentication or mounted token rotation")
			}
			if !slices.Contains(s.Env, "KUBE_TOKEN="+tc.childToken) || !slices.Contains(s.Env, "KUBE_HOST=") {
				t.Fatal("refresh did not preserve in-cluster authentication")
			}
		})
	}
}
