// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/smithy-go"
	"github.com/aws/smithy-go/middleware"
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

// awsUnavailableCodes lists codes by which one API says that the account cannot
// have a resource type. The same codes mean something else on other APIs.
var awsUnavailableCodes = map[string][]string{
	// "For all OrganizationConfigRule and OrganizationConformancePack APIs,
	// Config throws an exception if APIs are called from member accounts."
	"AWS Config organization config rules": {"OrganizationAccessDeniedException"},
	// DescribeGlobalSettings "returns an error if the account is not a member of
	// an Organizations organization". This is its only documented client error
	// apart from a missing or invalid parameter, and it takes no parameters.
	"Backup global settings": {"InvalidRequestException"},
}

// awsUnsupported reports that the account or region does not offer an operation.
func awsUnsupported(err error) bool {
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	switch apiErr.ErrorCode() {
	case "DisabledOperationException", "InvalidAction", "UnknownOperationException", "UnsupportedOperation",
		"UnsupportedOperationException", "OptInRequired", "SubscriptionRequiredException":
		return true
	}
	return apiErr.ErrorMessage() == "Unavailable Operation"
}

// awsMissing reports that the object, or the settings it asks for, do not exist.
func awsMissing(err error) bool {
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	switch code := apiErr.ErrorCode(); code {
	case "PipelineDeletedException":
		return true
	default:
		return strings.HasPrefix(code, "NoSuch") || strings.HasSuffix(code, "NotFound") ||
			strings.HasSuffix(code, "NotFoundException") || strings.HasSuffix(code, "NotFoundFault")
	}
}

// awsUnknownValue reports that the API in this region predates a value that the
// SDK knows, such as a new operating system.
func awsUnknownValue(err error) bool {
	var apiErr smithy.APIError
	return errors.As(err, &apiErr) && (apiErr.ErrorCode() == "ValidationException" || apiErr.ErrorCode() == "ValidationError") &&
		strings.Contains(apiErr.ErrorMessage(), "Member must satisfy enum value set")
}

var awsLookupHost = net.DefaultResolver.LookupHost

// awsNoRegionalEndpoint reports that a service has no endpoint in the region.
// The SDK builds a host name for every region, so the only sign is a name that
// does not exist while the region's STS endpoint does. Without that comparison
// a broken resolver would look the same.
func awsNoRegionalEndpoint(err error) bool {
	dnsErr, ok := errors.AsType[*net.DNSError](err)
	if !ok || !dnsErr.IsNotFound {
		return false
	}
	_, domain, ok := strings.Cut(strings.TrimSuffix(dnsErr.Name, "."), ".")
	if !ok || !strings.HasSuffix(domain, ".amazonaws.com") && !strings.HasSuffix(domain, ".amazonaws.com.cn") {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	addresses, err := awsLookupHost(ctx, "sts."+domain)
	return err == nil && len(addresses) > 0
}

// awsSkipOptional omits a resource type only when AWS says that this account or
// region cannot have it, or that the object is missing. Any other failure says
// nothing about what exists, so it stops the import. Call it for the first
// request of a scan only; loadOptional checks that.
func awsSkipOptional(name string, err error) error {
	if err == nil {
		return nil
	}
	var reason string
	var apiErr smithy.APIError
	switch {
	case awsUnsupported(err), awsMissing(err), awsUnknownValue(err),
		errors.As(err, &apiErr) && slices.Contains(awsUnavailableCodes[name], apiErr.ErrorCode()):
		errors.As(err, &apiErr)
		reason = "AWS returned " + apiErr.ErrorCode()
	case awsNoRegionalEndpoint(err):
		reason = "the service has no endpoint in this region"
	default:
		return awsDiscoveryError(name, err)
	}
	log.Printf("Skipping %s: %s", name, reason)
	return nil
}

// loadOptional runs a loader whose resource type may be unavailable. Once a
// request has succeeded or a resource was added, a failure means that the
// inventory is incomplete, whatever its code.
func (s *AWSService) loadOptional(name string, load func() error) error {
	requests, resources := s.succeeded.Load(), len(s.Resources)
	err := load()
	if err != nil && (s.succeeded.Load() != requests || len(s.Resources) != resources) {
		return awsDiscoveryError(name, err)
	}
	return awsSkipOptional(name, err)
}

// countSuccesses counts completed operations of every client made from cfg.
func (s *AWSService) countSuccesses(cfg aws.Config) aws.Config {
	count := middleware.InitializeMiddlewareFunc("TerraformerCountSuccesses", func(
		ctx context.Context, in middleware.InitializeInput, next middleware.InitializeHandler,
	) (middleware.InitializeOutput, middleware.Metadata, error) {
		out, metadata, err := next.HandleInitialize(ctx, in)
		if err == nil {
			s.succeeded.Add(1)
		}
		return out, metadata, err
	})
	cfg.APIOptions = append(slices.Clip(cfg.APIOptions), func(stack *middleware.Stack) error {
		return stack.Initialize.Add(count, middleware.Before)
	})
	return cfg
}
