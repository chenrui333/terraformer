// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"net/http"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// Some services read ARM with clients of the SDK, and others with armInventory.
func TestAzureThrottlingIsRecognized(t *testing.T) {
	for _, service := range []string{"aks", "managed_identity", "log_analytics", "postgresql_flexible", "role_assignment", "dns"} {
		for status, want := range map[int]bool{http.StatusTooManyRequests: true, http.StatusForbidden: false} {
			requests := 0
			var filters []string
			if service == "managed_identity" { // It reads only the selected ones.
				filters = []string{"user_assigned_identity=" + identityID}
			}
			p := inventoryProvider(t, service, &inventoryTransport{}, filters...)
			p.clientOptions.Transport = blobReply(func(*http.Request) (int, string) {
				requests++
				return status, `{"error":{"code":"Refused","message":"private-response"}}`
			})
			err := p.Service.InitResources()
			if err == nil || requests == 0 || p.Throttled(err) != want {
				t.Errorf("%s: status %d after %d requests: throttled = %t: %v", service, status, requests, !want, err)
			} else if text := importreport.ProviderFailure("resource discovery", err).Error(); strings.Contains(text, "private-response") {
				t.Errorf("%s shows the response: %s", service, text)
			}
		}
	}
}
