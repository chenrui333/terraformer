// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"net/http"
	"testing"
)

// IBM's own images are visible in every account, which cannot change them.
func TestImagesLeaveOutPublicOnes(t *testing.T) {
	g := importVPCService(t, "ibm_is_image", map[string]http.HandlerFunc{
		"/images": func(w http.ResponseWriter, r *http.Request) {
			images := `{"id":"own","name":"golden","visibility":"private"}`
			if r.URL.Query().Get("visibility") != "private" {
				images += `,{"id":"stock","name":"ibm-debian","visibility":"public"}`
			}
			jsonResponse(`{"images":[`+images+`]}`)(w, r)
		},
	})
	requireResources(t, g.GetResources(), "ibm_is_image own")
}
