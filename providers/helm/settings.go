// SPDX-License-Identifier: Apache-2.0

package helm

import (
	"os"
	"strconv"
	"strings"

	"k8s.io/client-go/tools/clientcmd"
)

const defaultBurstLimit = 100

// clusterSettings reads the cluster access settings of the Helm CLI. Its
// pkg/cli reader also links cli-runtime and Kustomize. Match Helm's parsing:
// malformed and empty numbers or booleans fall back to the default, and group
// names keep their inner whitespace.
func clusterSettings() (overrides clientcmd.ConfigOverrides, burst int, qps float32) {
	overrides.CurrentContext = os.Getenv("HELM_KUBECONTEXT")
	overrides.ClusterInfo.Server = os.Getenv("HELM_KUBEAPISERVER")
	overrides.ClusterInfo.CertificateAuthority = os.Getenv("HELM_KUBECAFILE")
	overrides.ClusterInfo.TLSServerName = os.Getenv("HELM_KUBETLS_SERVER_NAME")
	if insecure, err := strconv.ParseBool(os.Getenv("HELM_KUBEINSECURE_SKIP_TLS_VERIFY")); err == nil {
		overrides.ClusterInfo.InsecureSkipTLSVerify = insecure
	}
	overrides.AuthInfo.Token = os.Getenv("HELM_KUBETOKEN")
	overrides.AuthInfo.Impersonate = os.Getenv("HELM_KUBEASUSER")
	if groups := strings.Trim(os.Getenv("HELM_KUBEASGROUPS"), ", "); groups != "" {
		overrides.AuthInfo.ImpersonateGroups = strings.Split(groups, ",")
	}
	burst = defaultBurstLimit
	if limit, err := strconv.Atoi(os.Getenv("HELM_BURST_LIMIT")); err == nil {
		burst = limit
	}
	// Zero selects the client-go default. ParseFloat returns infinity along
	// with an out-of-range error, so only assign a successful result.
	if limit, err := strconv.ParseFloat(os.Getenv("HELM_QPS"), 32); err == nil {
		qps = float32(limit)
	}
	return overrides, burst, qps
}
