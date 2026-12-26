// SPDX-License-Identifier: Apache-2.0

package helm

import (
	"os"
	"reflect"
	"testing"

	"k8s.io/client-go/tools/clientcmd"
)

func TestClusterSettings(t *testing.T) {
	type settings struct {
		context, server, caFile, tlsServerName string
		insecure                               bool
		token, user                            string
		groups                                 []string
		burst                                  int
		qps                                    float32
	}
	const unset = "<unset>"
	defaults := settings{burst: 100, qps: 0}
	for _, tc := range []struct {
		variable, value string
		want            settings
	}{
		{"HELM_KUBECONTEXT", unset, defaults},
		{"HELM_KUBECONTEXT", "", defaults},
		{"HELM_KUBECONTEXT", "staging", settings{context: "staging", burst: 100}},
		{"HELM_KUBECONTEXT", " staging ", settings{context: " staging ", burst: 100}},

		{"HELM_KUBEAPISERVER", unset, defaults},
		{"HELM_KUBEAPISERVER", "", defaults},
		{"HELM_KUBEAPISERVER", "https://api.example.test", settings{server: "https://api.example.test", burst: 100}},
		{"HELM_KUBEAPISERVER", "::not a URL", settings{server: "::not a URL", burst: 100}},

		{"HELM_KUBECAFILE", unset, defaults},
		{"HELM_KUBECAFILE", "", defaults},
		{"HELM_KUBECAFILE", "/tls/ca.pem", settings{caFile: "/tls/ca.pem", burst: 100}},
		{"HELM_KUBECAFILE", "~/missing.pem", settings{caFile: "~/missing.pem", burst: 100}},

		{"HELM_KUBETLS_SERVER_NAME", unset, defaults},
		{"HELM_KUBETLS_SERVER_NAME", "", defaults},
		{"HELM_KUBETLS_SERVER_NAME", "tls.example.test", settings{tlsServerName: "tls.example.test", burst: 100}},
		{"HELM_KUBETLS_SERVER_NAME", "not a name", settings{tlsServerName: "not a name", burst: 100}},

		{"HELM_KUBEINSECURE_SKIP_TLS_VERIFY", unset, defaults},
		{"HELM_KUBEINSECURE_SKIP_TLS_VERIFY", "", defaults},
		{"HELM_KUBEINSECURE_SKIP_TLS_VERIFY", "true", settings{insecure: true, burst: 100}},
		{"HELM_KUBEINSECURE_SKIP_TLS_VERIFY", "T", settings{insecure: true, burst: 100}},
		{"HELM_KUBEINSECURE_SKIP_TLS_VERIFY", "1", settings{insecure: true, burst: 100}},
		{"HELM_KUBEINSECURE_SKIP_TLS_VERIFY", "false", defaults},
		{"HELM_KUBEINSECURE_SKIP_TLS_VERIFY", "yes", defaults},
		{"HELM_KUBEINSECURE_SKIP_TLS_VERIFY", " true", defaults},

		{"HELM_KUBETOKEN", unset, defaults},
		{"HELM_KUBETOKEN", "", defaults},
		{"HELM_KUBETOKEN", "fixture-token", settings{token: "fixture-token", burst: 100}},
		{"HELM_KUBETOKEN", "fixture token\n", settings{token: "fixture token\n", burst: 100}},

		{"HELM_KUBEASUSER", unset, defaults},
		{"HELM_KUBEASUSER", "", defaults},
		{"HELM_KUBEASUSER", "auditor", settings{user: "auditor", burst: 100}},
		{"HELM_KUBEASUSER", "a,b", settings{user: "a,b", burst: 100}},

		{"HELM_KUBEASGROUPS", unset, defaults},
		{"HELM_KUBEASGROUPS", "", defaults},
		{"HELM_KUBEASGROUPS", "readers", settings{groups: []string{"readers"}, burst: 100}},
		{"HELM_KUBEASGROUPS", "readers,auditors", settings{groups: []string{"readers", "auditors"}, burst: 100}},
		{"HELM_KUBEASGROUPS", " ,readers, auditors ,,ops, ", settings{groups: []string{"readers", " auditors ", "", "ops"}, burst: 100}},
		{"HELM_KUBEASGROUPS", `"a,b"`, settings{groups: []string{`"a`, `b"`}, burst: 100}},
		{"HELM_KUBEASGROUPS", "\treaders", settings{groups: []string{"\treaders"}, burst: 100}},
		{"HELM_KUBEASGROUPS", " , ,", defaults},

		{"HELM_BURST_LIMIT", unset, defaults},
		{"HELM_BURST_LIMIT", "", defaults},
		{"HELM_BURST_LIMIT", "250", settings{burst: 250}},
		{"HELM_BURST_LIMIT", "0", settings{burst: 0}},
		{"HELM_BURST_LIMIT", "-1", settings{burst: -1}},
		{"HELM_BURST_LIMIT", "many", defaults},
		{"HELM_BURST_LIMIT", "2.5", defaults},
		{"HELM_BURST_LIMIT", " 250", defaults},
		{"HELM_BURST_LIMIT", "99999999999999999999", defaults},

		{"HELM_QPS", unset, defaults},
		{"HELM_QPS", "", defaults},
		{"HELM_QPS", "12.5", settings{burst: 100, qps: 12.5}},
		{"HELM_QPS", "1e2", settings{burst: 100, qps: 100}},
		{"HELM_QPS", "-1", settings{burst: 100, qps: -1}},
		{"HELM_QPS", "fast", defaults},
		{"HELM_QPS", "12,5", defaults},
		{"HELM_QPS", "1e39", defaults},
	} {
		t.Run(tc.variable+"="+tc.value, func(t *testing.T) {
			clearHelmDiscoveryKubeEnv(t)
			t.Setenv(tc.variable, tc.value)
			if tc.value == unset {
				os.Unsetenv(tc.variable)
			}
			var want clientcmd.ConfigOverrides
			want.CurrentContext = tc.want.context
			want.ClusterInfo.Server = tc.want.server
			want.ClusterInfo.CertificateAuthority = tc.want.caFile
			want.ClusterInfo.TLSServerName = tc.want.tlsServerName
			want.ClusterInfo.InsecureSkipTLSVerify = tc.want.insecure
			want.AuthInfo.Token = tc.want.token
			want.AuthInfo.Impersonate = tc.want.user
			want.AuthInfo.ImpersonateGroups = tc.want.groups
			got, burst, qps := clusterSettings()
			if !reflect.DeepEqual(got, want) || burst != tc.want.burst || qps != tc.want.qps {
				t.Errorf("got %+v, burst %d, QPS %v; want %+v", got, burst, qps, tc.want)
			}
		})
	}
}
