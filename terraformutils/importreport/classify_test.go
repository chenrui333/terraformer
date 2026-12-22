// SPDX-License-Identifier: Apache-2.0

package importreport

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestProviderFailureShowsOnlyGuidance(t *testing.T) {
	remote := errors.New("ExpiredToken: token=private-value https://api.example/private-path")
	err := ProviderFailure("resource discovery", fmt.Errorf("list tags: %w", errors.Join(Guidance(`no tag named "blue"`), remote)))
	if got, want := err.Error(), `resource discovery failed (auth): no tag named "blue"`; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if !errors.Is(err, remote) {
		t.Error("lost the cause used for classification")
	}
	if got := ProviderFailure("resource discovery", remote).Error(); strings.Contains(got, "private") {
		t.Errorf("printed a remote error: %q", got)
	}
}

func TestProviderFailurePreservesCategory(t *testing.T) {
	for _, message := range []string{"Throttling", "ExpiredToken", "response"} {
		cause := errors.New(message + ": canary-private-value")
		err := ProviderFailure("refresh", cause)
		if !errors.Is(err, cause) || ClassifyError(err) != ClassifyError(cause) || strings.Contains(err.Error(), "canary-private-value") || strings.Contains(err.Error(), message) {
			t.Fatalf("lost cause, misclassified or exposed %s", message)
		}
	}
}

func TestClassifyError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want ErrorCategory
	}{
		{"nil error", nil, CategoryUnknown},
		{"gRPC auth", fmt.Errorf("read: %w", status.Error(codes.Unauthenticated, "login required")), CategoryAuth},
		{"gRPC import auth after read failure", errors.Join(status.Error(codes.InvalidArgument, "seed"), status.Error(codes.Unauthenticated, "login required")), CategoryAuth},
		{"gRPC resource permission", status.Error(codes.PermissionDenied, "missing access"), CategoryAPI},
		{"SSO expired", errors.New("failed to refresh cached credentials, the SSO session has expired or is invalid"), CategoryAuth},
		{"no valid creds", errors.New("No valid credential sources found"), CategoryAuth},
		{"expired token", errors.New("ExpiredToken: token has expired"), CategoryAuth},
		{"security token expired", errors.New("the security token included in the request is expired"), CategoryAuth},
		{"rate exceeded", errors.New("Rate exceeded for API call"), CategoryRateLimit},
		{"throttling", errors.New("Throttling: rate limit reached"), CategoryRateLimit},
		{"too many requests", errors.New("TooManyRequestsException: slow down"), CategoryRateLimit},
		{"generic API error", errors.New("DescribeInstances: connection timeout"), CategoryAPI},
		{"unknown error", errors.New("something went wrong"), CategoryAPI},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyError(tc.err)
			if got != tc.want {
				t.Errorf("ClassifyError(%q) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}

func TestClassifyErrorMessage(t *testing.T) {
	tests := []struct {
		msg  string
		want ErrorCategory
	}{
		{"InvalidGrantException: device code expired", CategoryAuth},
		{"RequestLimitExceeded: please slow down", CategoryRateLimit},
		{"ProvisionedThroughputExceededException", CategoryRateLimit},
		{"ResourceNotFoundException: table not found", CategoryAPI},
	}

	for _, tc := range tests {
		name := tc.msg
		if len(name) > 40 {
			name = name[:40]
		}
		t.Run(name, func(t *testing.T) {
			got := ClassifyErrorMessage(tc.msg)
			if got != tc.want {
				t.Errorf("ClassifyErrorMessage(%q) = %q, want %q", tc.msg, got, tc.want)
			}
		})
	}
}
