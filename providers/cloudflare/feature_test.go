// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"errors"
	"fmt"
	"testing"
)

func TestCloudflareFeatureUnavailable(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{testCloudflareNotFoundError("feature is not available for this zone"), true},
		{testCloudflareRequestError("forbidden: API Gateway is not enabled on this zone"), true},
		{testCloudflareForbiddenError("upgrade your plan to use this setting"), true},
		{fmt.Errorf("list: %w", testCloudflareAuthorizationError("account is not entitled")), true},
		{testCloudflareAuthorizationError("Authentication error"), false},
		{testCloudflareAuthorizationError("Unauthorized to access requested resource"), false},
		{testCloudflareAuthorizationError("access denied: missing permission Page Shield Read"), false},
		{testCloudflareForbiddenError("not authorized"), false},
		{testCloudflareForbiddenError("permission denied"), false},
		{testCloudflareNotFoundError("not found"), false},
		{testCloudflareRequestError("internal server error"), false},
		{errors.New("feature is not available"), false},
	} {
		if got := cloudflareFeatureUnavailable(tc.err); got != tc.want {
			t.Errorf("cloudflareFeatureUnavailable(%v) = %t, want %t", tc.err, got, tc.want)
		}
	}
}
