// SPDX-License-Identifier: Apache-2.0

package linode

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOnlyOwnedImagesAreImported(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"page":1,"pages":1,"results":3,"data":[
			{"id":"linode/debian12","is_public":true},
			{"id":"shared/7","is_public":false,"image_sharing":{"shared_by":{"sharegroup_id":3}}},
			{"id":"private/42","is_public":false}]}`))
	}))
	defer server.Close()
	t.Setenv("LINODE_URL", server.URL)

	for filter, wantErr := range map[string]string{
		"":                              "",
		"image=private/42":              "",
		"image='linode/debian12'":       "linode/debian12",
		"image=private/42:shared/7":     "shared/7",
		"Name=id;Value=linode/debian12": "linode/debian12",
	} {
		t.Run(filter, func(t *testing.T) {
			p := &LinodeProvider{token: "test-token"}
			if err := p.InitService("image", false); err != nil {
				t.Fatal(err)
			}
			if filter != "" {
				if err := p.Service.ParseFilters([]string{filter}); err != nil {
					t.Fatal(err)
				}
			}
			err := p.Service.InitResources()
			if wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), wantErr) {
					t.Fatalf("error = %v, want a refusal of %s", err, wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := p.Service.GetResources(); len(got) != 1 || got[0].InstanceState.ID != "private/42" {
				t.Fatalf("got %d images, want only private/42", len(got))
			}
		})
	}
}
