// SPDX-License-Identifier: Apache-2.0

package helm

import (
	"context"
	"fmt"
	"os"

	"github.com/chenrui333/terraformer/providers/kubernetes/cluster"
	"github.com/chenrui333/terraformer/terraformutils"
	"helm.sh/helm/v4/pkg/cli"
	core "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/tools/clientcmd"
)

type Provider struct {
	terraformutils.Provider
	session   *cluster.Session
	discovery releaseDiscovery
}

func (p *Provider) Init(_ []string) error {
	*p = Provider{}
	return nil
}

func resolveCluster() (*cluster.Session, error) {
	settings := cli.New()
	var overrides clientcmd.ConfigOverrides
	overrides.CurrentContext = settings.KubeContext
	overrides.ClusterInfo.Server = settings.KubeAPIServer
	overrides.ClusterInfo.CertificateAuthority = settings.KubeCaFile
	overrides.ClusterInfo.TLSServerName = settings.KubeTLSServerName
	overrides.ClusterInfo.InsecureSkipTLSVerify = settings.KubeInsecureSkipTLSVerify
	overrides.AuthInfo.Token = settings.KubeToken
	overrides.AuthInfo.Impersonate = settings.KubeAsUser
	overrides.AuthInfo.ImpersonateGroups = settings.KubeAsGroups
	session, err := cluster.Resolve("", overrides)
	if err != nil {
		return nil, err
	}
	session.Config.Burst = settings.BurstLimit
	session.Config.QPS = settings.QPS
	return session, nil
}

func storageDriver() string {
	switch driver := os.Getenv("HELM_DRIVER"); driver {
	case "", "secret", "secrets":
		return "secrets"
	case "configmap", "configmaps":
		return "configmaps"
	default:
		return driver
	}
}

func (p *Provider) PrepareImport(ctx context.Context, _ []string) error {
	p.session, p.discovery = nil, nil
	session, err := resolveCluster()
	if err != nil {
		return err
	}
	client, err := core.NewForConfig(session.Config)
	if err != nil {
		return fmt.Errorf("cannot initialize Helm Kubernetes client")
	}
	if err := session.Verify(ctx, client, p.GetName(), storageDriver()); err != nil {
		return err
	}
	p.session = session
	p.discovery = &helmReleaseDiscovery{client: client}
	return nil
}

func (p *Provider) ImportEnvironment() []string {
	return p.session.Env
}

func (p *Provider) VerifiedImportScope(ctx context.Context) (string, error) {
	return p.session.Recheck(ctx, p.GetName(), storageDriver())
}

func (p *Provider) GetName() string {
	return "helm"
}

func (p *Provider) GetProviderData(_ ...string) map[string]interface{} {
	return map[string]interface{}{}
}

func (Provider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{}
}

func (p *Provider) InitService(serviceName string, verbose bool) error {
	if !terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), serviceName, verbose, p.GetName()) {
		return fmt.Errorf("helm: %s not supported service", serviceName)
	}
	return nil
}

func (p *Provider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	return map[string]terraformutils.ServiceGenerator{
		"release": &ReleaseGenerator{discovery: p.discovery},
	}
}

func (p *Provider) ValidateImport(resources []string) error {
	for _, resource := range resources {
		if _, ok := p.GetSupportedService()[resource]; !ok {
			return fmt.Errorf("helm: %s not supported service", resource)
		}
	}
	return nil
}
