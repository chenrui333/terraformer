// SPDX-License-Identifier: Apache-2.0

package yandex

import (
	"strings"
	"testing"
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
