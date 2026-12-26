// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/platform-services-go-sdk/iamidentityv1"
)

func TestIAMServiceIDPages(t *testing.T) {
	const next = `,"next":"https://example.com/v1/serviceids?pagetoken=two"`
	for _, tc := range []struct {
		name, link string
		repeated   bool
	}{{"pages", "", false}, {"repeated token", next, true}} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				id, link := "a", next
				if r.URL.Query().Get("pagetoken") == "two" {
					id, link = "b", tc.link
				}
				jsonResponse(fmt.Sprintf(`{"serviceids":[{"id":%q}]%s}`, id, link))(w, r)
			}))
			defer server.Close()
			client, err := iamidentityv1.NewIamIdentityV1(&iamidentityv1.IamIdentityV1Options{
				URL: server.URL, Authenticator: &core.NoAuthAuthenticator{},
			})
			if err != nil {
				t.Fatal(err)
			}
			ids, err := listServiceIDs(client, "account")
			if tc.repeated {
				requireRepeatedCursor(t, err)
				return
			}
			if err != nil || len(ids) != 2 || *ids[0].ID != "a" || *ids[1].ID != "b" {
				t.Fatalf("service IDs = %v, error = %v", ids, err)
			}
		})
	}
}
