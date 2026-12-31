// SPDX-License-Identifier: Apache-2.0

package importreport

import (
	"errors"
	"slices"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var authPatterns = []string{
	"SSO session has expired",
	"No valid credential sources",
	"ExpiredToken",
	"security token included in the request is expired",
	"InvalidGrantException",
	"failed to refresh cached credentials",
	"UnauthorizedAccess",
	"InvalidClientTokenId",
	"AuthFailure",
	"ExpiredTokenException",
	"RequestExpired",
	"AADSTS700082",
	"refresh token has expired",
	"AzureCLICredential",
	"please run 'az login'",
	"DefaultAzureCredential",
	"CredentialUnavailableError",
}

var rateLimitPatterns = []string{
	"Rate exceeded",
	"Throttling",
	"TooManyRequests",
	"TooManyRequestsException",
	"RequestLimitExceeded",
	"ThrottledException",
	"ProvisionedThroughputExceededException",
}

// Guidance is an explanation written by Terraformer that ProviderFailure may
// print. Its text must never include a remote error, response, credential or
// URL. Quote object names with %q. Any error it is joined to stays withheld.
type Guidance string

func (g Guidance) Error() string { return string(g) }

// ProviderFailure keeps the cause available for cancellation and error
// classification, but never prints a remote response, credential or URL.
func ProviderFailure(operation string, cause error) error {
	return &providerFailure{operation, cause}
}

type providerFailure struct {
	operation string
	cause     error
}

func (e *providerFailure) Error() string {
	category := string(ClassifyError(e.cause))
	if guidance, ok := errors.AsType[Guidance](e.cause); ok {
		return e.operation + " failed (" + category + "): " + string(guidance)
	}
	return e.operation + " failed (" + category + "; provider details withheld)"
}

func (e *providerFailure) Unwrap() error { return e.cause }

func ClassifyError(err error) ErrorCategory {
	if err == nil {
		return CategoryUnknown
	}
	if unauthenticated(err) {
		return CategoryAuth
	}
	if failure, ok := errors.AsType[*providerFailure](err); ok {
		return ClassifyError(failure.cause)
	}
	if limited, ok := errors.AsType[*reasonError](err); ok && limited.reason == ReasonRateLimit {
		return CategoryRateLimit
	}
	return ClassifyErrorMessage(err.Error())
}

// A failed fallback wraps both the read and import errors. status.Code alone
// sees only the first status, which can hide an expired session on the second.
func unauthenticated(err error) bool {
	type joined interface {
		error
		Unwrap() []error
	}
	if causes, ok := errors.AsType[joined](err); ok {
		return slices.ContainsFunc(causes.Unwrap(), unauthenticated)
	}
	return status.Code(err) == codes.Unauthenticated
}

func ClassifyErrorMessage(msg string) ErrorCategory {
	if isAuthError(msg) {
		return CategoryAuth
	}
	if isRateLimitError(msg) {
		return CategoryRateLimit
	}
	return CategoryAPI
}

func isAuthError(msg string) bool {
	lower := strings.ToLower(msg)
	for _, pattern := range authPatterns {
		if strings.Contains(lower, strings.ToLower(pattern)) {
			return true
		}
	}
	return false
}

func isRateLimitError(msg string) bool {
	lower := strings.ToLower(msg)
	for _, pattern := range rateLimitPatterns {
		if strings.Contains(lower, strings.ToLower(pattern)) {
			return true
		}
	}
	return false
}
