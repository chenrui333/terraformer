// SPDX-License-Identifier: Apache-2.0

package launchdarkly

import (
	"net/http"
	"testing"
)

func TestWebhookPages(t *testing.T) {
	const (
		first   = `{"_links":{"next":{"href":"/api/v2/webhooks?after=2"}},"items":[{"_links":{},"_id":"hook-1","url":"u","on":true,"tags":[]}]}`
		second  = `{"_links":{},"items":[{"_links":{},"_id":"hook-2","url":"u","on":true,"tags":[]}]}`
		repeats = `{"_links":{"next":{"href":"/api/v2/webhooks?after=2"}},"items":[{"_links":{},"_id":"hook-2","url":"u","on":true,"tags":[]}]}`
	)
	for name, tc := range map[string]struct {
		status  int
		body    string
		want    int
		wantErr bool
	}{
		"last page":     {http.StatusOK, second, 2, false},
		"repeated link": {http.StatusOK, repeats, 0, true},
		"denied":        {http.StatusForbidden, `{}`, 0, true},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			serveLaunchDarkly(t, func(uri string) (int, string) {
				if calls++; calls > 3 {
					t.Error("kept requesting a repeated page")
					return http.StatusTeapot, ""
				}
				if uri == "/api/v2/webhooks" {
					return http.StatusOK, first
				}
				return tc.status, tc.body
			})
			resources, err := importWebhooks(t, "")
			if (err != nil) != tc.wantErr || !tc.wantErr && len(resources) != tc.want {
				t.Fatalf("got %d webhooks, error %v", len(resources), err)
			}
		})
	}
}
