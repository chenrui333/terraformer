// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
)

func TestDatabaseImportDoesNotInventCredentials(t *testing.T) {
	for _, tc := range []struct {
		service, resourceType, field string
	}{
		{"mongodb", "tencentcloud_mongodb_instance", "password"},
		{"mysql", "tencentcloud_mysql_instance", "root_password"},
	} {
		t.Run(tc.service, func(t *testing.T) {
			var p TencentCloudProvider
			if err := p.InitService(tc.service, false); err != nil {
				t.Fatal(err)
			}
			r := terraformutils.NewSimpleResource("db-1", "primary", tc.resourceType, p.GetName(), nil)
			r.Item = map[string]interface{}{"instance_name": "primary"}
			service := p.GetService()
			service.SetResources([]terraformutils.Resource{r})
			if err := service.PostConvertHook(); err != nil {
				t.Fatal(err)
			}
			got := service.GetResources()[0]
			if _, ok := got.Item[tc.field]; ok {
				t.Errorf("generated configuration contains %s", tc.field)
			}
			if _, ok := got.InstanceState.Attributes[tc.field]; ok {
				t.Errorf("generated state contains %s", tc.field)
			}
		})
	}
}

func TestRequiredDatabasePasswordsBlockImport(t *testing.T) {
	var p TencentCloudProvider
	for _, service := range []string{"elasticsearch", "tcaplus"} {
		if _, ok := p.GetSupportedService()[service]; ok {
			t.Errorf("wildcard would import %s without its password", service)
		}
		if err := p.InitService(service, false); err == nil || !strings.Contains(err.Error(), "password") {
			t.Errorf("InitService(%q) = %v, want password diagnostic", service, err)
		}
	}
}

func TestTemporaryCredentialIsDiscoveryOnlyInGeneratedConfig(t *testing.T) {
	t.Setenv("TENCENTCLOUD_SECRET_ID", "test-id")
	t.Setenv("TENCENTCLOUD_SECRET_KEY", "test-key")
	t.Setenv("TENCENTCLOUD_SECURITY_TOKEN", "test-session")
	var p TencentCloudProvider
	if err := p.Init([]string{"ap-guangzhou"}); err != nil {
		t.Fatal(err)
	}
	if err := p.InitService("cos", false); err != nil {
		t.Fatal(err)
	}
	if p.GetService().GetArgs()["credential"].(common.Credential).Token != "test-session" {
		t.Fatal("temporary credentials missing the discovery token")
	}
	data, err := json.Marshal(p.GetProviderData())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "test-session") {
		t.Fatal("temporary token exposed in generated configuration")
	}
}

func TestTencentCloudProviderInitRequiresRegion(t *testing.T) {
	provider := TencentCloudProvider{
		region: "old-region",
		credential: common.Credential{
			SecretId: "old-secret-id",
		},
	}

	err := provider.Init(nil)
	if err == nil {
		t.Fatal("expected missing region error")
	}
	if !strings.Contains(err.Error(), "expected 1 init arg") {
		t.Fatalf("Init error = %q, want missing region", err)
	}
	if provider.region != "" {
		t.Fatalf("region = %q, want empty after failed init", provider.region)
	}
	if provider.credential.SecretId != "" {
		t.Fatalf("credential.SecretId = %q, want empty after failed init", provider.credential.SecretId)
	}
}
