// SPDX-License-Identifier: Apache-2.0

package yandex

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"strings"
	"testing"

	"github.com/yandex-cloud/go-sdk/v2/credentials"
)

func TestYandexProviderInitClearsStateOnMissingFolderID(t *testing.T) {
	t.Setenv("YC_TOKEN", "env-token")
	t.Setenv("YC_SERVICE_ACCOUNT_KEY_FILE", "env-key")
	t.Setenv("YC_FOLDER_ID", "")
	provider := YandexProvider{
		token:              "old-token",
		saKeyFileOrContent: "old-key",
		folderID:           "old-folder",
	}

	err := provider.Init(nil)
	if err == nil {
		t.Fatal("expected missing folder ID error")
	}
	if !strings.Contains(err.Error(), "set YC_FOLDER_ID env var") {
		t.Fatalf("expected folder ID error, got %q", err)
	}
	if provider.token != "" {
		t.Fatalf("token = %q, want empty", provider.token)
	}
	if provider.saKeyFileOrContent != "" {
		t.Fatalf("saKeyFileOrContent = %q, want empty", provider.saKeyFileOrContent)
	}
	if provider.folderID != "" {
		t.Fatalf("folderID = %q, want empty", provider.folderID)
	}
}

func TestYandexProviderInitUsesEnvFolderIDWhenArgEmpty(t *testing.T) {
	t.Setenv("YC_TOKEN", "t1.payload.signature")
	t.Setenv("YC_SERVICE_ACCOUNT_KEY_FILE", "")
	t.Setenv("YC_FOLDER_ID", "env-folder")
	var provider YandexProvider

	if err := provider.Init([]string{""}); err != nil {
		t.Fatalf("expected Init to succeed: %v", err)
	}
	if provider.folderID != "env-folder" {
		t.Fatalf("folderID = %q, want env-folder", provider.folderID)
	}
	if provider.token != "t1.payload.signature" || provider.saKeyFileOrContent != "" {
		t.Fatal("expected only the IAM token")
	}
}

func TestYandexProviderCredentials(t *testing.T) {
	for _, tc := range []struct {
		name, token, key, wantError string
	}{
		{"OAuth", "y0_do-not-echo", "", "yc iam create-token"},
		{"malformed", "t1..do-not-echo", "", "IAM token"},
		{"ambiguous", "t1.payload.do-not-echo", "do-not-echo", "only one"},
		{"IAM", "t1.a_b-c.d_e-f==", "", ""},
		{"key", "", "do-not-echo.json", ""},
		{"instance", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("YC_TOKEN", tc.token)
			t.Setenv("YC_SERVICE_ACCOUNT_KEY_FILE", tc.key)
			provider := YandexProvider{token: "previous", folderID: "old"}
			err := provider.Init([]string{"folder"})
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) || strings.Contains(err.Error(), "do-not-echo") {
					t.Fatal("expected safe credential migration guidance")
				}
				if provider.token != "" || provider.saKeyFileOrContent != "" || provider.folderID != "" {
					t.Fatal("failed initialization retained provider state")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if provider.token != tc.token || provider.saKeyFileOrContent != tc.key {
				t.Fatal("expected selected credential to reach discovery unchanged")
			}
			if len(provider.GetProviderData()) != 0 {
				t.Fatal("credentials must not be exported to provider configuration")
			}
		})
	}
}

func TestServiceAccountKeySources(t *testing.T) {
	t.Chdir(t.TempDir())
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]string{
		"id":                 "test-key",
		"service_account_id": "test-account",
		"private_key": string(pem.EncodeToMemory(&pem.Block{
			Type:  "RSA PRIVATE KEY",
			Bytes: x509.MarshalPKCS1PrivateKey(privateKey),
		})),
	})
	if err != nil {
		t.Fatal(err)
	}
	const path = "{key}.json"
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	// Build performs network discovery; verify actual SDK signing offline.
	for _, source := range []string{path, " \n" + string(data)} {
		creds, err := serviceAccountCredentials(source)
		if err != nil {
			t.Fatal(err)
		}
		request, err := creds.IAMTokenRequest()
		if err != nil || request.Identity != credentials.CredentialsIdentityJWT || request.Token == "" {
			t.Fatal("expected a signed service account request")
		}
	}
}

func TestYandexInitSDKKeyFileErrors(t *testing.T) {
	dir := t.TempDir()
	for path, want := range map[string]string{
		dir + "/do-not-echo.json": "does not exist",
		dir:                       "regular file",
	} {
		var service YandexService
		service.SetArgs(map[string]interface{}{KeyToken: "", KeySaKeyFileOrContent: path})
		sdk, err := service.InitSDK()
		if sdk != nil || err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), path) {
			t.Fatal("expected an actionable file error without the path")
		}
	}
}

func TestYandexInitSDKRejectsUnsafeCredentials(t *testing.T) {
	for _, tc := range []struct{ token, key string }{
		{"y3_do-not-echo", ""},
		{"", `{"do-not-echo":"unknown field"}`},
		{"", `{"id":"key","user_account_id":"do-not-echo"}`},
	} {
		var service YandexService
		service.SetArgs(map[string]interface{}{KeyToken: tc.token, KeySaKeyFileOrContent: tc.key})
		sdk, err := service.InitSDK()
		if err == nil || sdk != nil || strings.Contains(err.Error(), "do-not-echo") {
			t.Fatal("expected local credential rejection without disclosing input")
		}
	}
}
