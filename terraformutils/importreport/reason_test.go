// SPDX-License-Identifier: Apache-2.0

package importreport

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestReasonFor(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want Reason
	}{
		{errors.New("list: 500"), ReasonIncompleteDiscovery},
		{WithReason(ReasonOwnership, errors.New("ExpiredToken")), ReasonOwnership},
		{ProviderFailure("resource discovery", fmt.Errorf("a: %w", WithReason(ReasonCredential, Guidance("b")))), ReasonCredential},
		{ProviderFailure("resource discovery", context.Canceled), ReasonCancelled},
		{errors.New("ExpiredToken"), ReasonAuthentication},
		{errors.New("Throttling"), ReasonRateLimit},
		{ProviderFailure("refresh", status.Error(codes.PermissionDenied, "no")), ReasonPermission},
	} {
		if got := ReasonFor(tc.err, ReasonIncompleteDiscovery); got != tc.want {
			t.Errorf("%v: got %s, want %s", tc.err, got, tc.want)
		}
	}
	// The code must not change what users read.
	if err := WithReason(ReasonCredential, Guidance("text")); err.Error() != "text" || WithReason(ReasonCredential, nil) != nil {
		t.Errorf("got %v", err)
	}
}

func TestReasonsAreDescribed(t *testing.T) {
	expected := 0
	for _, reason := range Reasons() {
		if reason.Action() == "" {
			t.Errorf("%s has no action", reason)
		}
		if reason.Expected() {
			expected++
		}
	}
	if len(Reasons()) != 19 || expected != 5 {
		t.Errorf("%d reasons, %d of them expected", len(Reasons()), expected)
	}
}
