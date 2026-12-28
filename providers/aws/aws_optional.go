// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	"github.com/aws/smithy-go"
	"github.com/aws/smithy-go/middleware"
	smithyhttp "github.com/aws/smithy-go/transport/http"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var awsDenialCodes = []string{
	"accessdenied", "accessdeniedexception", "accessdeniedfault", "authorizationerror", "authorizationerrorexception",
	"authfailure", "forbiddenexception", "notauthorized", "notauthorizedexception", "unauthorizedexception",
	"unauthorizedoperation",
}

// An exact ID is a request to import this object, not permission to take
// ownership. Ignore other IDs returned by an unscoped list operation.
func (s *AWSService) skipResource(reason importreport.Reason, kind, id, detail string) error {
	kind = normalizeAWSFilterServiceName(kind)
	exact := false
	for _, filter := range s.Filter {
		if filter.FieldPath != "id" || !filter.IsApplicable(kind) || filter.AcceptableValues == nil {
			continue
		}
		if !slices.Contains(filter.AcceptableValues, id) {
			return nil
		}
		exact = true
	}
	if exact {
		refusal := importreport.WithReason(reason, importreport.Guidance(fmt.Sprintf("cannot import aws_%s %q: %s", kind, id, detail)))
		if s.ledger == nil || !stateReason(reason) {
			return refusal
		}
		// A later page can still show that the object is ready.
		s.ledger.add(awsObject{"aws_" + kind, id}, id, reason, refusal)
		return nil
	}
	log.Printf("Skipping aws_%s %q: %s", kind, id, detail)
	s.CountSkipped(reason, "aws_"+kind, id)
	return nil
}

// selectsID reports whether a filter names objects of a type by ID. Lists that
// normally ask AWS for live objects only must then include ended ones, so that
// skipResource can refuse them.
func (s *AWSService) selectsID(kind string) bool {
	return slices.ContainsFunc(s.Filter, func(filter terraformutils.ResourceFilter) bool {
		return filter.FieldPath == "id" && filter.IsApplicable(kind) && filter.AcceptableValues != nil
	})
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
	if awsDenied(err) && !awsOperationDisabled(err) {
		return importreport.WithReason(importreport.ReasonPermission, fmt.Errorf("%w: %w", importreport.Guidance("AWS denied access to "+name+
			"; grant permission to read it, or exclude the service"), err))
	}
	return fmt.Errorf("loading %s: %w", name, err)
}

// awsUnsupported reports that the account or region does not offer an operation.
func awsUnsupported(err error) bool {
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	switch apiErr.ErrorCode() {
	case "DisabledOperationException", "InvalidAction", "UnknownOperationException", "UnsupportedOperation",
		"UnsupportedOperationException", "OptInRequired", "SubscriptionRequiredException",
		// AWS Config: "All APIs must be called from organization management
		// account." Despite its name, no permission changes this.
		"OrganizationAccessDeniedException":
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
	case "PipelineDeletedException",
		// An account without S3 Access Grants, or an instance without a policy.
		"AccessGrantsInstanceNotExistsError", "AccessGrantsInstanceResourcePolicyNotExists":
		return true
	default:
		return strings.HasPrefix(code, "NoSuch") || strings.HasSuffix(code, "NotFound") ||
			strings.HasSuffix(code, "NotFoundException") || strings.HasSuffix(code, "NotFoundFault")
	}
}

// awsOperationDisabled reports that AWS turned an operation off, as Glue does
// for development endpoints. No permission changes the answer, although it has
// the code of a denial.
func awsOperationDisabled(err error) bool {
	var apiErr smithy.APIError
	operationErr, ok := errors.AsType[*smithy.OperationError](err)
	return ok && errors.As(err, &apiErr) && apiErr.ErrorMessage() == operationErr.Operation()+" operation is currently disabled."
}

// awsRejected reports that the service understood the caller and answered that
// it cannot serve this request. Denials, throttling, timeouts and credential
// errors can also have a 4xx status, but say nothing about what exists.
func awsRejected(err error) bool {
	var apiErr smithy.APIError
	var response *smithyhttp.ResponseError
	if !errors.As(err, &apiErr) || !errors.As(err, &response) || awsDenied(err) || apiErr.ErrorFault() == smithy.FaultServer {
		return false
	}
	switch status := response.HTTPStatusCode(); status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusProxyAuthRequired, http.StatusRequestTimeout, http.StatusTooManyRequests:
		return false
	default:
		if status < 400 || status > 499 {
			return false
		}
	}
	if _, throttled := retry.DefaultThrottleErrorCodes[apiErr.ErrorCode()]; throttled {
		return false
	}
	code := strings.ToLower(apiErr.ErrorCode())
	return !slices.ContainsFunc([]string{
		"accessdenied", "accesskey", "authentication", "clienttoken", "credential", "expired", "internal", "invalidtoken",
		"requesttimetooskewed", "signature", "throttl", "timeout", "toomanyrequests", "unavailable", "unrecognizedclient",
	}, func(part string) bool { return strings.Contains(code, part) })
}

// awsCredentialRefreshFailed reports that STS or SSO rejected the refresh a
// request needed. The SDK nests that answer in the request's own error, where
// its code and status would otherwise look like an answer from the service.
func awsCredentialRefreshFailed(err error) bool {
	outer, ok := errors.AsType[*smithy.OperationError](err)
	if !ok {
		return false
	}
	_, nested := errors.AsType[*smithy.OperationError](outer.Err)
	return nested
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
	//listcheck:allow error the lookup only confirms that the region has other endpoints
	addresses, err := awsLookupHost(ctx, "sts."+domain)
	return err == nil && len(addresses) > 0
}

// skipOptional decides what a failed optional read means. An absent object is
// not worth a message. If the service rejects the request, only this read is
// omitted, with a message, unless a filter selects one of its types. Any other
// failure says nothing about what exists, so it stops the import. Call it for
// the first request of a scan only; loadOptional checks that.
func (s *AWSService) skipOptional(name string, err error, types ...string) error {
	if awsCredentialRefreshFailed(err) {
		return awsDiscoveryError(name, err)
	}
	if err == nil || awsMissing(err) {
		return nil
	}
	if slices.ContainsFunc(types, func(resourceType string) bool { return awsHasTypedFilter(s.Filter, resourceType) }) {
		return awsDiscoveryError(name, err)
	}
	reason := importreport.ReasonUnavailable
	switch {
	case awsUnsupported(err), awsOperationDisabled(err), awsRejected(err):
		if !awsUnsupported(err) && !awsOperationDisabled(err) {
			reason = importreport.ReasonIncompleteDiscovery // an unknown code proves nothing
		}
		var apiErr smithy.APIError
		errors.As(err, &apiErr)
		operation := "the request"
		if operationErr, ok := errors.AsType[*smithy.OperationError](err); ok {
			operation = operationErr.Operation()
		}
		log.Printf("Skipping %s: AWS rejected %s with %s", name, operation, apiErr.ErrorCode())
	case awsNoRegionalEndpoint(err):
		log.Printf("Skipping %s: the service has no endpoint in this region", name)
	default:
		return awsDiscoveryError(name, err)
	}
	s.countUnread(reason, types...)
	return nil
}

// countUnread takes type names with or without their prefix.
func (s *AWSService) countUnread(reason importreport.Reason, types ...string) {
	for _, resourceType := range types {
		s.CountUnread(reason, "aws_"+normalizeAWSFilterServiceName(resourceType))
	}
}

// skipUnavailable reports a list that the account or region does not offer, as
// the caller recognised from the answer. It fails if a filter selects the type.
//
//listcheck:allow error the caller recognised the answer, and the skip is counted
func (s *AWSService) skipUnavailable(name string, err error, resourceType string) error {
	if awsHasTypedFilter(s.Filter, resourceType) {
		return awsDiscoveryError(name, err)
	}
	s.countUnread(importreport.ReasonUnavailable, resourceType)
	return nil
}

// optionalPageError reports an API that is unavailable in a region. Once it has
// returned a page, the inventory is incomplete.
func (s *AWSService) optionalPageError(err error, first bool, resourceType string) error {
	if first && awsUnsupported(err) {
		return s.skipUnavailable(resourceType, err, resourceType)
	}
	return err
}

// loadOptional runs a loader for types that may be unavailable. A failure after
// a successful request or an added resource means that the inventory is
// incomplete, whatever its code. A loader that reads several parents or objects
// must therefore wrap each of them.
func (s *AWSService) loadOptional(name string, load func() error, types ...string) error {
	requests, resources := s.succeeded.Load(), len(s.Resources)
	err := load()
	if err != nil && (s.succeeded.Load() != requests || len(s.Resources) != resources) {
		return awsDiscoveryError(name, err)
	}
	return s.skipOptional(name, err, types...)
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
