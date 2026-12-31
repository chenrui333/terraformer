// SPDX-License-Identifier: Apache-2.0

package newrelic

import (
	"io"
	"net/http"
	"testing"
)

func TestNewRelicThrottlingIsRecognized(t *testing.T) {
	for _, tt := range []struct {
		status int
		body   string
		want   bool
	}{
		{http.StatusTooManyRequests, `{}`, true},
		{http.StatusOK, `{"errors":[{"message":"no","extensions":{"errorClass":"TOO_MANY_REQUESTS"}}]}`, true},
		{http.StatusForbidden, `{"error":{"title":"denied"}}`, false},
	} {
		useTransport(t, &recordingTransport{fail: func(w http.ResponseWriter, _ *http.Request) bool {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(tt.status)
			_, _ = io.WriteString(w, tt.body)
			return true
		}})
		var p NewRelicProvider
		if err := p.Init([]string{"api-key", "123", "US"}); err != nil {
			t.Fatal(err)
		}
		if err := p.InitService("alert_policy", false); err != nil {
			t.Fatal(err)
		}
		if err := p.GetService().InitResources(); err == nil || p.Throttled(err) != tt.want {
			t.Errorf("status %d: throttled = %t: %v", tt.status, !tt.want, err)
		}
	}
}
