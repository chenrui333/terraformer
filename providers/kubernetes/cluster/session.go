// SPDX-License-Identifier: Apache-2.0

// Package cluster binds Kubernetes and Helm discovery to the same API that
// the Terraform plugin refreshes. Only an opaque scope leaves the process.
package cluster

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/mitchellh/go-homedir"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	core "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

type Session struct {
	Config *rest.Config
	Env    []string

	client core.CoreV1Interface
	scope  string
}

// Resolve applies provider settings over CLI defaults without mutating the
// process environment. Preserve merged kubeconfigs and exec authentication;
// explicitly pin the resolved server and context for the child process.
func Resolve(path string, overrides clientcmd.ConfigOverrides) (*Session, error) {
	return resolve(path, overrides, rest.InClusterConfig)
}

func resolve(path string, overrides clientcmd.ConfigOverrides, loadInCluster func() (*rest.Config, error)) (*Session, error) {
	rules := &clientcmd.ClientConfigLoadingRules{}
	single, multiple := os.Getenv("KUBE_CONFIG_PATH"), os.Getenv("KUBE_CONFIG_PATHS")
	if single != "" && multiple != "" {
		return nil, errors.New("set only one of KUBE_CONFIG_PATH and KUBE_CONFIG_PATHS")
	}
	var paths []string
	switch {
	case single != "":
		paths = []string{single}
	case multiple != "":
		paths = filepath.SplitList(multiple)
	case path != "":
		paths = []string{path}
	case os.Getenv("KUBECONFIG") != "":
		paths = filepath.SplitList(os.Getenv("KUBECONFIG"))
	default:
		home, err := os.UserHomeDir()
		if err == nil {
			file := filepath.Join(home, ".kube", "config")
			if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
				paths = []string{file}
			}
		}
	}
	if len(paths) != 0 {
		// Like client-go, skip empty list entries, but never turn an explicit
		// list into an implicit selection of in-cluster credentials.
		paths = slices.DeleteFunc(paths, func(path string) bool { return path == "" })
		if len(paths) == 0 {
			return nil, errors.New("invalid kubeconfig path")
		}
	}
	for i, file := range paths {
		expanded, err := homedir.Expand(file)
		if err != nil || expanded == "" {
			return nil, errors.New("invalid kubeconfig path")
		}
		paths[i] = expanded
	}
	single, multiple = "", ""
	if len(paths) == 1 {
		single, rules.ExplicitPath = paths[0], paths[0]
	} else if len(paths) > 1 {
		multiple, rules.Precedence = strings.Join(paths, string(os.PathListSeparator)), paths
	}
	raw, err := rules.Load()
	if errors.Is(err, os.ErrNotExist) {
		return nil, os.ErrNotExist
	}
	if err != nil {
		return nil, errors.New("cannot load kubeconfig")
	}
	if len(paths) != 0 {
		overrides.CurrentContext = cmp.Or(os.Getenv("KUBE_CTX"), overrides.CurrentContext, raw.CurrentContext)
		overrides.Context.Cluster = os.Getenv("KUBE_CTX_CLUSTER")
		overrides.Context.AuthInfo = os.Getenv("KUBE_CTX_AUTH_INFO")
	} else {
		overrides.CurrentContext = ""
	}
	server, auth := &overrides.ClusterInfo, &overrides.AuthInfo
	server.Server = cmp.Or(os.Getenv("KUBE_HOST"), server.Server)
	server.TLSServerName = cmp.Or(os.Getenv("KUBE_TLS_SERVER_NAME"), server.TLSServerName)
	if value := os.Getenv("KUBE_INSECURE"); value != "" {
		server.InsecureSkipTLSVerify, err = strconv.ParseBool(value)
		if err != nil {
			return nil, errors.New("invalid KUBE_INSECURE value")
		}
	}
	overrides.ClusterDefaults.ProxyURL = os.Getenv("KUBE_PROXY_URL")
	auth.Token = cmp.Or(os.Getenv("KUBE_TOKEN"), auth.Token)
	auth.Username = cmp.Or(os.Getenv("KUBE_USER"), auth.Username)
	auth.Password = cmp.Or(os.Getenv("KUBE_PASSWORD"), auth.Password)
	for _, file := range []struct {
		key  string
		path *string
		data *[]byte
	}{
		{"KUBE_CLUSTER_CA_CERT_DATA", &server.CertificateAuthority, &server.CertificateAuthorityData},
		{"KUBE_CLIENT_CERT_DATA", &auth.ClientCertificate, &auth.ClientCertificateData},
		{"KUBE_CLIENT_KEY_DATA", &auth.ClientKey, &auth.ClientKeyData},
	} {
		if value := os.Getenv(file.key); value != "" {
			*file.data = []byte(value)
		} else if *file.path != "" {
			*file.data, err = os.ReadFile(*file.path)
			if err != nil {
				return nil, errors.New("cannot read Kubernetes TLS configuration")
			}
		}
		*file.path = ""
	}
	var cfg *rest.Config
	inCluster := len(paths) == 0 && server.Server == ""
	if inCluster {
		cfg, err = loadInCluster()
		if err == nil && auth.Token != "" {
			// Match client-go's deferred in-cluster loader. Leaving the
			// mounted token file set would let rotation replace the override.
			cfg.BearerToken = auth.Token
			cfg.BearerTokenFile = ""
		}
	} else {
		cfg, err = clientcmd.NewNonInteractiveClientConfig(*raw, overrides.CurrentContext, &overrides, rules).ClientConfig()
	}
	if err != nil {
		return nil, errors.New("cannot resolve Kubernetes client configuration")
	}
	u, err := url.Parse(cfg.Host)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || strings.ContainsAny(cfg.Host, "?#") {
		return nil, errors.New("expected a Kubernetes API URL without credentials, query or fragment")
	}
	// In-cluster authentication must use the plugin's own service account
	// loader. A host override would disable that fallback.
	if !inCluster {
		server.Server = cfg.Host
	}
	return &Session{Config: cfg, Env: []string{
		"KUBE_CONFIG_PATH=" + single, "KUBE_CONFIG_PATHS=" + multiple,
		"KUBECONFIG=" + cmp.Or(single, multiple), "KUBE_PROXY_URL=" + overrides.ClusterDefaults.ProxyURL,
		"KUBE_CTX_CLUSTER=" + overrides.Context.Cluster, "KUBE_CTX_AUTH_INFO=" + overrides.Context.AuthInfo,
		"KUBE_CTX=" + overrides.CurrentContext, "KUBE_HOST=" + server.Server,
		"KUBE_TLS_SERVER_NAME=" + cfg.ServerName, "KUBE_INSECURE=" + strconv.FormatBool(cfg.Insecure),
		"KUBE_TOKEN=" + auth.Token, "KUBE_USER=" + auth.Username, "KUBE_PASSWORD=" + auth.Password,
		"KUBE_CLUSTER_CA_CERT_DATA=" + string(server.CertificateAuthorityData),
		"KUBE_CLIENT_CERT_DATA=" + string(auth.ClientCertificateData), "KUBE_CLIENT_KEY_DATA=" + string(auth.ClientKeyData),
	}}, nil
}

// Verify uses a stable object from the API, not a local context name or a
// credential fingerprint. Recreating a cluster at the same URL changes its UID.
func (s *Session) Verify(ctx context.Context, client core.CoreV1Interface, provider, storage string) error {
	s.client = client
	scope, err := s.identity(ctx, provider, storage)
	if err != nil {
		return err
	}
	s.scope = scope
	return nil
}

func (s *Session) identity(ctx context.Context, provider, storage string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ns, err := s.client.Namespaces().Get(ctx, "kube-system", metav1.GetOptions{})
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil || ns.Name != "kube-system" || ns.UID == "" || ns.DeletionTimestamp != nil {
		return "", errors.New("cannot verify cluster identity: require get on namespace kube-system and a stable UID")
	}
	return terraformutils.ImportScopeDigest(ctx, provider, s.Config.Host, string(ns.UID), storage)
}

func (s *Session) Recheck(ctx context.Context, provider, storage string) (string, error) {
	if s == nil || s.scope == "" {
		return "", errors.New("no verified cluster session; rerun discovery")
	}
	scope, err := s.identity(ctx, provider, storage)
	if err != nil {
		return "", err
	}
	if scope != s.scope {
		return "", errors.New("cluster identity changed during import; refusing publication")
	}
	return scope, nil
}
