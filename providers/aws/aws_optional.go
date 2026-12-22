// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var awsDenialCodes = []string{
	"accessdenied", "accessdeniedexception", "accessdeniedfault", "authorizationerror", "authorizationerrorexception",
	"authfailure", "forbiddenexception", "notauthorized", "notauthorizedexception", "unauthorizedexception",
	"unauthorizedoperation",
}

// awsDenied reports a refused request, whatever the reason AWS gives for it.
func awsDenied(err error) bool {
	var apiErr smithy.APIError
	return errors.As(err, &apiErr) && slices.Contains(awsDenialCodes, strings.ToLower(apiErr.ErrorCode()))
}

// awsIAMDenied reports a refusal by an IAM, resource or service control policy.
// Those share one message. Services word their own refusals differently, for
// example when a feature is not enabled for the account.
func awsIAMDenied(err error) bool {
	var apiErr smithy.APIError
	return awsDenied(err) && errors.As(err, &apiErr) &&
		strings.Contains(strings.ToLower(apiErr.ErrorMessage()), "not authorized to perform")
}

// awsDiscoveryError explains a denial and never prints the response. The name
// may include quoted object names, but not remote text.
func awsDiscoveryError(name string, err error) error {
	if _, explained := errors.AsType[importreport.Guidance](err); explained {
		return err
	}
	if awsDenied(err) {
		return fmt.Errorf("%w: %w", importreport.Guidance("AWS denied access to "+name+
			"; grant permission to read it, or exclude the service"), err)
	}
	return fmt.Errorf("loading %s: %w", name, err)
}

// awsSkipOptional omits a resource type that this account or region cannot
// have. The API rejects such requests, or reports the object missing. A denial,
// throttling, a server fault or a failed connection says nothing about what
// exists, so each of them stops the import.
func awsSkipOptional(name string, err error) error {
	if err == nil {
		return nil
	}
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) || awsDenied(err) || apiErr.ErrorFault() == smithy.FaultServer {
		return awsDiscoveryError(name, err)
	}
	code := strings.ToLower(apiErr.ErrorCode())
	for _, retryable := range []string{"throttl", "toomanyrequests", "limitexceeded", "rateexceeded", "expiredtoken", "unrecognizedclient", "invalidclienttoken"} {
		if strings.Contains(code, retryable) {
			return awsDiscoveryError(name, err)
		}
	}
	var response interface{ HTTPStatusCode() int }
	if errors.As(err, &response) {
		status := response.HTTPStatusCode()
		if status == http.StatusUnauthorized || status == http.StatusTooManyRequests || status >= http.StatusInternalServerError {
			return awsDiscoveryError(name, err)
		}
	}
	log.Printf("Skipping %s: AWS returned %s", name, apiErr.ErrorCode())
	return nil
}
