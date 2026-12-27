// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

var S3AllowEmptyValues = []string{"tags."}

var S3AdditionalFields = map[string]interface{}{}

const (
	s3BucketACLResourceType                             = "aws_s3_bucket_acl"
	s3BucketAnalyticsConfigurationResourceType          = "aws_s3_bucket_analytics_configuration"
	s3BucketIntelligentTieringConfigurationResourceType = "aws_s3_bucket_intelligent_tiering_configuration"
	s3BucketInventoryResourceType                       = "aws_s3_bucket_inventory"
	s3BucketLoggingResourceType                         = "aws_s3_bucket_logging"
	s3BucketMetricResourceType                          = "aws_s3_bucket_metric"
	s3BucketLockResourceType                            = "aws_s3_bucket_object_lock_configuration"
	s3BucketACLIDSeparator                              = ","
	s3BucketCannedACLLogDeliveryWrite                   = "log-delivery-write"
	s3BucketNamedConfigurationIDSeparator               = ":"
)

var s3BucketSplitResourceInlineFields = map[string][]string{
	s3BucketACLResourceType:                              {"acl", "grant"},
	"aws_s3_bucket_accelerate_configuration":             {"acceleration_status"},
	"aws_s3_bucket_cors_configuration":                   {"cors_rule"},
	"aws_s3_bucket_lifecycle_configuration":              {"lifecycle_rule"},
	"aws_s3_bucket_logging":                              {"logging"},
	s3BucketLockResourceType:                             {"object_lock_configuration", "object_lock_enabled"},
	"aws_s3_bucket_policy":                               {"policy"},
	"aws_s3_bucket_replication_configuration":            {"replication_configuration"},
	"aws_s3_bucket_request_payment_configuration":        {"request_payer"},
	"aws_s3_bucket_server_side_encryption_configuration": {"server_side_encryption_configuration"},
	"aws_s3_bucket_versioning":                           {"versioning"},
	"aws_s3_bucket_website_configuration":                {"website"},
}

type S3Generator struct {
	AWSService
}

func (g *S3Generator) createResources(svc *s3.Client, region string) ([]terraformutils.Resource, error) {
	// Accounts with a bucket quota above 10,000 require a paginated request.
	p := s3.NewListBucketsPaginator(svc, &s3.ListBucketsInput{MaxBuckets: aws.Int32(1000)})
	seen := awsPageTokens{}
	var resources []terraformutils.Resource
	metadataOnly := g.metadataOnly()
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return nil, err
		}
		if err := seen.check("ListBuckets", page.ContinuationToken, false); err != nil {
			return nil, err
		}
		for _, bucket := range page.Buckets {
			load, self := selectAWSParent(g.Filter, "s3_bucket", "s3_bucket_", StringValue(bucket.Name),
				s3BucketNamedConfigurationIDSeparator, s3BucketACLIDSeparator)
			if !load || metadataOnly && !g.selectedMetadataBucket(StringValue(bucket.Name)) {
				continue
			}
			start := len(resources)
			if err := g.addBucket(svc, &resources, bucket, region, metadataOnly); err != nil {
				var apiErr smithy.APIError
				if errors.As(err, &apiErr) && apiErr.ErrorCode() == "NoSuchBucket" {
					resources = resources[:start]
					continue
				}
				return nil, fmt.Errorf("S3 bucket %q: %w", StringValue(bucket.Name), err)
			}
			if !self {
				resources = append(resources[:start], keepAWSFilteredTypes(g.Filter, resources[start:])...)
			}
		}
	}
	return resources, nil
}

func (g *S3Generator) addBucket(svc *s3.Client, resources *[]terraformutils.Resource, bucket types.Bucket, region string, metadataOnly bool) error {
	bucketRegion := StringValue(bucket.BucketRegion)
	if bucketRegion == "" {
		location, err := svc.GetBucketLocation(context.TODO(), &s3.GetBucketLocationInput{Bucket: bucket.Name})
		if err != nil {
			// Unlike an optional configuration, location determines membership.
			// Skipping AccessDenied could replace state with an incomplete list.
			return err
		}
		bucketRegion = string(location.LocationConstraint)
		switch bucketRegion {
		case "":
			bucketRegion = "us-east-1"
		case "EU":
			bucketRegion = "eu-west-1"
		}
	}
	if bucketRegion != region {
		return nil
	}

	name := StringValue(bucket.Name)
	if metadataOnly {
		return g.addBucketMetadata(svc, resources, name, true)
	}
	if err := g.addBucketConfigurationResources(svc, resources, name); err != nil {
		return err
	}
	attributes := map[string]string{
		"force_destroy": "false",
		"acl":           "private",
	}
	policy, err := svc.GetBucketPolicy(context.TODO(), &s3.GetBucketPolicyInput{Bucket: bucket.Name})
	if err != nil {
		if err := s3BucketConfigurationError(err); err != nil {
			return err
		}
	} else if policy.Policy != nil {
		attributes["policy"] = *policy.Policy
		addS3BucketConfigurationResource(resources, name, "aws_s3_bucket_policy")
	}
	*resources = append(*resources, terraformutils.NewResource(
		name, name, "aws_s3_bucket", "aws", attributes, S3AllowEmptyValues, S3AdditionalFields))
	return nil
}

func (g *S3Generator) addBucketConfigurationResources(svc *s3.Client, resources *[]terraformutils.Resource, bucketName string) error {
	if bucketName == "" {
		return nil
	}
	if err := g.addBucketACLResource(svc, resources, bucketName); err != nil {
		return err
	}
	if output, err := svc.GetBucketAccelerateConfiguration(context.TODO(), &s3.GetBucketAccelerateConfigurationInput{Bucket: &bucketName}); err == nil {
		if output.Status == types.BucketAccelerateStatusEnabled {
			addS3BucketConfigurationResource(resources, bucketName, "aws_s3_bucket_accelerate_configuration")
		}
	} else if err := s3BucketConfigurationError(err); err != nil {
		return err
	}
	if output, err := svc.GetBucketCors(context.TODO(), &s3.GetBucketCorsInput{Bucket: &bucketName}); err == nil {
		if len(output.CORSRules) > 0 {
			addS3BucketConfigurationResource(resources, bucketName, "aws_s3_bucket_cors_configuration")
		}
	} else if err := s3BucketConfigurationError(err); err != nil {
		return err
	}
	if output, err := svc.GetBucketLifecycleConfiguration(context.TODO(), &s3.GetBucketLifecycleConfigurationInput{Bucket: &bucketName}); err == nil {
		if len(output.Rules) > 0 {
			addS3BucketConfigurationResource(resources, bucketName, "aws_s3_bucket_lifecycle_configuration")
		}
	} else if err := s3BucketConfigurationError(err); err != nil {
		return err
	}
	if output, err := svc.GetBucketLogging(context.TODO(), &s3.GetBucketLoggingInput{Bucket: &bucketName}); err == nil {
		if output.LoggingEnabled != nil {
			addS3BucketConfigurationResource(resources, bucketName, "aws_s3_bucket_logging")
		}
	} else if err := s3BucketConfigurationError(err); err != nil {
		return err
	}
	if output, err := svc.GetBucketNotificationConfiguration(context.TODO(), &s3.GetBucketNotificationConfigurationInput{Bucket: &bucketName}); err == nil {
		if s3BucketNotificationConfigured(output) {
			addS3BucketConfigurationResource(resources, bucketName, "aws_s3_bucket_notification")
		}
	} else if err := s3BucketConfigurationError(err); err != nil {
		return err
	}
	if output, err := svc.GetBucketOwnershipControls(context.TODO(), &s3.GetBucketOwnershipControlsInput{Bucket: &bucketName}); err == nil {
		if output.OwnershipControls != nil && len(output.OwnershipControls.Rules) > 0 {
			addS3BucketConfigurationResource(resources, bucketName, "aws_s3_bucket_ownership_controls")
		}
	} else if err := s3BucketConfigurationError(err); err != nil {
		return err
	}
	if output, err := svc.GetPublicAccessBlock(context.TODO(), &s3.GetPublicAccessBlockInput{Bucket: &bucketName}); err == nil {
		if output.PublicAccessBlockConfiguration != nil {
			addS3BucketConfigurationResource(resources, bucketName, "aws_s3_bucket_public_access_block")
		}
	} else if err := s3BucketConfigurationError(err); err != nil {
		return err
	}
	if output, err := svc.GetBucketReplication(context.TODO(), &s3.GetBucketReplicationInput{Bucket: &bucketName}); err == nil {
		if output.ReplicationConfiguration != nil && len(output.ReplicationConfiguration.Rules) > 0 {
			addS3BucketConfigurationResource(resources, bucketName, "aws_s3_bucket_replication_configuration")
		}
	} else if err := s3BucketConfigurationError(err); err != nil {
		return err
	}
	if output, err := svc.GetBucketRequestPayment(context.TODO(), &s3.GetBucketRequestPaymentInput{Bucket: &bucketName}); err == nil {
		if output.Payer == types.PayerRequester {
			addS3BucketConfigurationResource(resources, bucketName, "aws_s3_bucket_request_payment_configuration")
		}
	} else if err := s3BucketConfigurationError(err); err != nil {
		return err
	}
	if output, err := svc.GetBucketEncryption(context.TODO(), &s3.GetBucketEncryptionInput{Bucket: &bucketName}); err == nil {
		if output.ServerSideEncryptionConfiguration != nil && len(output.ServerSideEncryptionConfiguration.Rules) > 0 {
			addS3BucketConfigurationResource(resources, bucketName, "aws_s3_bucket_server_side_encryption_configuration")
		}
	} else if err := s3BucketConfigurationError(err); err != nil {
		return err
	}
	if output, err := svc.GetBucketVersioning(context.TODO(), &s3.GetBucketVersioningInput{Bucket: &bucketName}); err == nil {
		if output.Status != "" || output.MFADelete != "" {
			addS3BucketConfigurationResource(resources, bucketName, "aws_s3_bucket_versioning")
		}
	} else if err := s3BucketConfigurationError(err); err != nil {
		return err
	}
	if output, err := svc.GetBucketWebsite(context.TODO(), &s3.GetBucketWebsiteInput{Bucket: &bucketName}); err == nil {
		if s3BucketWebsiteConfigured(output) {
			addS3BucketConfigurationResource(resources, bucketName, "aws_s3_bucket_website_configuration")
		}
	} else if err := s3BucketConfigurationError(err); err != nil {
		return err
	}
	return g.addBucketMetadata(svc, resources, bucketName, false)
}

func (g *S3Generator) addBucketLock(svc *s3.Client, resources *[]terraformutils.Resource, bucketName string) error {
	output, err := svc.GetObjectLockConfiguration(context.TODO(), &s3.GetObjectLockConfigurationInput{Bucket: &bucketName})
	if err != nil {
		return s3BucketConfigurationError(err)
	}
	if s3ObjectLockConfigured(output) {
		addS3BucketConfigurationResource(resources, bucketName, s3BucketLockResourceType)
	}
	return nil
}

func (g *S3Generator) addBucketACLResource(svc *s3.Client, resources *[]terraformutils.Resource, bucketName string) error {
	output, err := svc.GetBucketAcl(context.TODO(), &s3.GetBucketAclInput{Bucket: &bucketName})
	if err != nil {
		return s3BucketConfigurationError(err)
	}
	if s3BucketACLImportable(output) {
		addS3BucketACLResource(resources, bucketName, s3BucketCannedACL(output))
	}
	return nil
}

func (g *S3Generator) addBucketAnalyticsConfigurations(svc *s3.Client, resources *[]terraformutils.Resource, bucketName string) error {
	seen := awsPageTokens{}
	var continuationToken *string
	for {
		page, err := svc.ListBucketAnalyticsConfigurations(context.TODO(), &s3.ListBucketAnalyticsConfigurationsInput{
			Bucket:            &bucketName,
			ContinuationToken: continuationToken,
		})
		if err != nil {
			if continuationToken != nil {
				return err
			}
			return s3BucketConfigurationError(err)
		}
		for _, configuration := range page.AnalyticsConfigurationList {
			if err := g.addS3BucketNamedConfigurationResource(resources, bucketName, StringValue(configuration.Id), s3BucketAnalyticsConfigurationResourceType); err != nil {
				return err
			}
		}
		if !aws.ToBool(page.IsTruncated) {
			return nil
		}
		if err := seen.check("ListBucketAnalyticsConfigurations", page.NextContinuationToken, true); err != nil {
			return err
		}
		continuationToken = page.NextContinuationToken
	}
}

func (g *S3Generator) addBucketIntelligentTieringConfigurations(svc *s3.Client, resources *[]terraformutils.Resource, bucketName string) error {
	seen := awsPageTokens{}
	var continuationToken *string
	for {
		page, err := svc.ListBucketIntelligentTieringConfigurations(context.TODO(), &s3.ListBucketIntelligentTieringConfigurationsInput{
			Bucket:            &bucketName,
			ContinuationToken: continuationToken,
		})
		if err != nil {
			if continuationToken != nil {
				return err
			}
			return s3BucketConfigurationError(err)
		}
		for _, configuration := range page.IntelligentTieringConfigurationList {
			if err := g.addS3BucketNamedConfigurationResource(resources, bucketName, StringValue(configuration.Id), s3BucketIntelligentTieringConfigurationResourceType); err != nil {
				return err
			}
		}
		if !aws.ToBool(page.IsTruncated) {
			return nil
		}
		if err := seen.check("ListBucketIntelligentTieringConfigurations", page.NextContinuationToken, true); err != nil {
			return err
		}
		continuationToken = page.NextContinuationToken
	}
}

func (g *S3Generator) addBucketInventoryConfigurations(svc *s3.Client, resources *[]terraformutils.Resource, bucketName string) error {
	seen := awsPageTokens{}
	var continuationToken *string
	for {
		page, err := svc.ListBucketInventoryConfigurations(context.TODO(), &s3.ListBucketInventoryConfigurationsInput{
			Bucket:            &bucketName,
			ContinuationToken: continuationToken,
		})
		if err != nil {
			if continuationToken != nil {
				return err
			}
			return s3BucketConfigurationError(err)
		}
		for _, configuration := range page.InventoryConfigurationList {
			if err := g.addS3BucketNamedConfigurationResource(resources, bucketName, StringValue(configuration.Id), s3BucketInventoryResourceType); err != nil {
				return err
			}
		}
		if !aws.ToBool(page.IsTruncated) {
			return nil
		}
		if err := seen.check("ListBucketInventoryConfigurations", page.NextContinuationToken, true); err != nil {
			return err
		}
		continuationToken = page.NextContinuationToken
	}
}

func (g *S3Generator) addBucketMetricConfigurations(svc *s3.Client, resources *[]terraformutils.Resource, bucketName string) error {
	seen := awsPageTokens{}
	var continuationToken *string
	for {
		page, err := svc.ListBucketMetricsConfigurations(context.TODO(), &s3.ListBucketMetricsConfigurationsInput{
			Bucket:            &bucketName,
			ContinuationToken: continuationToken,
		})
		if err != nil {
			if continuationToken != nil {
				return err
			}
			return s3BucketConfigurationError(err)
		}
		for _, configuration := range page.MetricsConfigurationList {
			if err := g.addS3BucketNamedConfigurationResource(resources, bucketName, StringValue(configuration.Id), s3BucketMetricResourceType); err != nil {
				return err
			}
		}
		if !aws.ToBool(page.IsTruncated) {
			return nil
		}
		if err := seen.check("ListBucketMetricsConfigurations", page.NextContinuationToken, true); err != nil {
			return err
		}
		continuationToken = page.NextContinuationToken
	}
}

func addS3BucketConfigurationResource(resources *[]terraformutils.Resource, bucketName, resourceType string) {
	resource := terraformutils.NewResource(
		bucketName,
		bucketName,
		resourceType,
		"aws",
		map[string]string{
			"bucket": bucketName,
		},
		S3AllowEmptyValues,
		S3AdditionalFields,
	)
	switch resourceType {
	case s3BucketLoggingResourceType:
		// The provider requires target_prefix even when logs use the bucket root.
		resource.AllowEmptyValues = append([]string{"^target_prefix$"}, S3AllowEmptyValues...)
	case "aws_s3_bucket_lifecycle_configuration":
		// Read preserves the synthetic flatmap timeouts {}. Import by bucket
		// first so the framework seeds null instead of planning its removal.
		resource.InstanceState.Meta = map[string]any{tfcompat.MetaKeyImportBeforeRead: true}
	}
	*resources = append(*resources, resource)
}

func addS3BucketACLResource(resources *[]terraformutils.Resource, bucketName, acl string) {
	if bucketName == "" {
		return
	}
	importID := bucketName
	attributes := map[string]string{
		"bucket": bucketName,
	}
	if acl != "" {
		importID = strings.Join([]string{bucketName, acl}, s3BucketACLIDSeparator)
		attributes["acl"] = acl
	}
	*resources = append(*resources, terraformutils.NewResource(
		importID,
		bucketName,
		s3BucketACLResourceType,
		"aws",
		attributes,
		S3AllowEmptyValues,
		S3AdditionalFields,
	))
}

func (g *S3Generator) addS3BucketNamedConfigurationResource(resources *[]terraformutils.Resource, bucketName, configurationName, resourceType string) error {
	if bucketName == "" || configurationName == "" {
		return nil
	}
	// All four provider readers split on every colon and require two parts.
	id := s3BucketNamedConfigurationImportID(bucketName, configurationName)
	if strings.Contains(configurationName, s3BucketNamedConfigurationIDSeparator) {
		return g.skipResource(importreport.ReasonUnsupported, resourceType, id, "the provider cannot import configuration names containing a colon")
	}
	allowEmpty := S3AllowEmptyValues
	if resourceType == s3BucketInventoryResourceType {
		// The provider defaults enabled to true. Preserve disabled schedules.
		allowEmpty = append([]string{"^enabled$"}, allowEmpty...)
	}
	*resources = append(*resources, terraformutils.NewResource(
		id,
		s3BucketNamedConfigurationResourceName(resourceType, bucketName, configurationName),
		resourceType,
		"aws",
		map[string]string{
			"bucket": bucketName,
			"name":   configurationName,
		},
		allowEmpty,
		S3AdditionalFields,
	))
	return nil
}

func s3BucketNamedConfigurationImportID(bucketName, configurationName string) string {
	return strings.Join([]string{bucketName, configurationName}, s3BucketNamedConfigurationIDSeparator)
}

func s3BucketNamedConfigurationResourceName(resourceType, bucketName, configurationName string) string {
	return strings.Join([]string{strings.TrimPrefix(resourceType, s3BucketResourceTypePrefix()), bucketName, configurationName}, "_")
}

func s3BucketResourceTypePrefix() string {
	return "aws" + "_s3_bucket_"
}

func s3BucketACLImportable(output *s3.GetBucketAclOutput) bool {
	return output != nil && !s3BucketACLIsDefaultPrivate(output)
}

func s3BucketCannedACL(output *s3.GetBucketAclOutput) string {
	if output == nil || output.Owner == nil {
		return ""
	}
	ownerID := StringValue(output.Owner.ID)
	if ownerID == "" {
		return ""
	}
	ownerFullControl := s3BucketACLGrantMatcher{
		granteeType: types.TypeCanonicalUser,
		id:          ownerID,
		permission:  types.PermissionFullControl,
	}
	allUsersRead := s3BucketACLGrantMatcher{
		granteeType: types.TypeGroup,
		uriSuffix:   "/groups/global/AllUsers",
		permission:  types.PermissionRead,
	}
	allUsersWrite := s3BucketACLGrantMatcher{
		granteeType: types.TypeGroup,
		uriSuffix:   "/groups/global/AllUsers",
		permission:  types.PermissionWrite,
	}
	authenticatedUsersRead := s3BucketACLGrantMatcher{
		granteeType: types.TypeGroup,
		uriSuffix:   "/groups/global/AuthenticatedUsers",
		permission:  types.PermissionRead,
	}
	logDeliveryWrite := s3BucketACLGrantMatcher{
		granteeType: types.TypeGroup,
		uriSuffix:   "/groups/s3/LogDelivery",
		permission:  types.PermissionWrite,
	}
	logDeliveryReadACP := s3BucketACLGrantMatcher{
		granteeType: types.TypeGroup,
		uriSuffix:   "/groups/s3/LogDelivery",
		permission:  types.PermissionReadAcp,
	}
	switch {
	case s3BucketACLHasOnlyGrants(output, ownerFullControl, allUsersRead):
		return string(types.BucketCannedACLPublicRead)
	case s3BucketACLHasOnlyGrants(output, ownerFullControl, allUsersRead, allUsersWrite):
		return string(types.BucketCannedACLPublicReadWrite)
	case s3BucketACLHasOnlyGrants(output, ownerFullControl, authenticatedUsersRead):
		return string(types.BucketCannedACLAuthenticatedRead)
	case s3BucketACLHasOnlyGrants(output, ownerFullControl, logDeliveryWrite, logDeliveryReadACP):
		return s3BucketCannedACLLogDeliveryWrite
	default:
		return ""
	}
}

type s3BucketACLGrantMatcher struct {
	granteeType types.Type
	id          string
	uriSuffix   string
	permission  types.Permission
}

func s3BucketACLHasOnlyGrants(output *s3.GetBucketAclOutput, matchers ...s3BucketACLGrantMatcher) bool {
	if output == nil || len(output.Grants) != len(matchers) {
		return false
	}
	matched := make([]bool, len(output.Grants))
	for _, matcher := range matchers {
		matcherFound := false
		for i, grant := range output.Grants {
			if matched[i] || !matcher.matches(grant) {
				continue
			}
			matched[i] = true
			matcherFound = true
			break
		}
		if !matcherFound {
			return false
		}
	}
	return true
}

func (m s3BucketACLGrantMatcher) matches(grant types.Grant) bool {
	if grant.Grantee == nil || grant.Permission != m.permission || grant.Grantee.Type != m.granteeType {
		return false
	}
	if m.id != "" && StringValue(grant.Grantee.ID) != m.id {
		return false
	}
	if m.uriSuffix != "" && !strings.HasSuffix(StringValue(grant.Grantee.URI), m.uriSuffix) {
		return false
	}
	return true
}

func s3BucketACLIsDefaultPrivate(output *s3.GetBucketAclOutput) bool {
	if output == nil || len(output.Grants) != 1 {
		return false
	}
	if output.Owner == nil {
		return false
	}
	ownerID := StringValue(output.Owner.ID)
	grant := output.Grants[0]
	if grant.Grantee == nil || ownerID == "" {
		return false
	}
	return grant.Permission == types.PermissionFullControl &&
		grant.Grantee.Type == types.TypeCanonicalUser &&
		StringValue(grant.Grantee.ID) == ownerID
}

func s3BucketNotificationConfigured(output *s3.GetBucketNotificationConfigurationOutput) bool {
	return output != nil &&
		(output.EventBridgeConfiguration != nil ||
			len(output.LambdaFunctionConfigurations) > 0 ||
			len(output.QueueConfigurations) > 0 ||
			len(output.TopicConfigurations) > 0)
}

func s3ObjectLockConfigured(output *s3.GetObjectLockConfigurationOutput) bool {
	return output != nil &&
		output.ObjectLockConfiguration != nil &&
		output.ObjectLockConfiguration.ObjectLockEnabled == types.ObjectLockEnabledEnabled
}

func s3BucketWebsiteConfigured(output *s3.GetBucketWebsiteOutput) bool {
	return output != nil &&
		(output.ErrorDocument != nil ||
			output.IndexDocument != nil ||
			output.RedirectAllRequestsTo != nil ||
			len(output.RoutingRules) > 0)
}

// Only an absent configuration is optional. Skipping a denied read would
// publish an inventory that silently lost the bucket's settings.
//
//listcheck:allow error the provider also reads features that a region lacks as unconfigured
func s3BucketConfigurationError(err error) error {
	if s3BucketConfigurationMissing(err) {
		return nil
	}
	return err
}

// NoSuchBucket must reach the bucket loop: it invalidates all earlier probes.
func s3BucketConfigurationMissing(err error) bool {
	var notFound *types.NotFound
	if errors.As(err, &notFound) {
		return true
	}
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	switch apiErr.ErrorCode() {
	case "NoSuchConfiguration",
		"NoSuchBucketPolicy",
		"NoSuchCORSConfiguration",
		"NoSuchLifecycleConfiguration",
		"NoSuchPublicAccessBlockConfiguration",
		"NoSuchWebsiteConfiguration",
		"ObjectLockConfigurationNotFoundError",
		"OwnershipControlsNotFoundError",
		"ReplicationConfigurationNotFoundError",
		"ServerSideEncryptionConfigurationNotFoundError",
		// The provider also reads features absent from a partition or region,
		// such as transfer acceleration, as unconfigured.
		"MethodNotAllowed", "NotImplemented", "UnsupportedArgument", "UnsupportedOperation":
		return true
	default:
		return false
	}
}

// Generate TerraformResources from AWS API,
// Need bucket name as ID for terraform resource
func (g *S3Generator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	g.Resources, e = g.createResources(s3.NewFromConfig(config), g.GetArgs()["region"].(string))
	return e
}

// PostGenerateHook for add bucket policy json as heredoc
// support only bucket with policy
func (g *S3Generator) PostConvertHook() error {
	terraformutils.EscapeResourceLiterals(g.Resources)
	inlineFieldsByBucket := s3BucketInlineFieldsByBucket(g.Resources)
	for i, resource := range g.Resources {
		switch resource.InstanceInfo.Type {
		case "aws_s3_bucket":
			removeS3BucketInlineFields(&g.Resources[i], inlineFieldsByBucket[resource.InstanceState.ID])
			if val, ok := g.Resources[i].Item["acl"]; ok && val == "private" {
				delete(g.Resources[i].Item, "acl")
			}
			if val, ok := g.Resources[i].Item["policy"]; ok {
				g.Resources[i].Item["policy"] = fmt.Sprintf(`<<POLICY
%s
POLICY`, val)
			}
		case "aws_s3_bucket_policy":
			if val, ok := g.Resources[i].Item["policy"]; ok {
				g.Resources[i].Item["policy"] = fmt.Sprintf(`<<POLICY
%s
POLICY`, val)
			}
		case "aws_s3_bucket_lifecycle_configuration":
			cleanS3LifecycleExpirations(resource.Item)
		case s3BucketLockResourceType:
			// Read flattens both units, but configuration allows only one.
			for _, rule := range nestedBlocks(resource.Item, "rule") {
				for _, retention := range nestedBlocks(rule, "default_retention") {
					deleteZeroArguments(retention, "days", "years")
					for _, hold := range nestedBlocks(retention, "default_event_hold") {
						deleteZeroArguments(hold, "days", "years")
					}
				}
			}
		case s3BucketLoggingResourceType:
			restoreS3LoggingSimplePrefix(resource)
		case "aws_s3_bucket_website_configuration":
			selectS3RoutingRules(resource.Item)
		case s3BucketACLResourceType:
			removeS3BucketACLComputedPolicy(&g.Resources[i])
		}
	}
	return nil
}

// Provider read supplies legacy zero days and false delete markers even
// though configuration accepts only one expiration action. Keep state intact.
func cleanS3LifecycleExpirations(item map[string]interface{}) {
	rules, _ := item["rule"].([]interface{})
	for _, raw := range rules {
		rule, _ := raw.(map[string]interface{})
		expirations, _ := rule["expiration"].([]interface{})
		for _, block := range expirations {
			expiration, _ := block.(map[string]interface{})
			switch expiration["days"] {
			case "0", 0, float64(0):
				delete(expiration, "days")
			}
			if expiration["date"] != nil || expiration["days"] != nil {
				delete(expiration, "expired_object_delete_marker")
			}
		}
	}
}

// An empty simple_prefix block selects the default key format. Flatmap
// conversion drops blocks without attributes.
func restoreS3LoggingSimplePrefix(resource terraformutils.Resource) {
	if resource.Item != nil && resource.InstanceState.Attributes["target_object_key_format.0.simple_prefix.#"] == "1" {
		resource.Item["target_object_key_format"] = []interface{}{
			map[string]interface{}{"simple_prefix": []interface{}{map[string]interface{}{}}},
		}
	}
}

// Provider read returns the same rules as blocks and as JSON, but accepts only
// one. Blocks cannot carry a meaningful empty string, such as a redirect that
// strips the key prefix, so keep the JSON form for those rules.
func selectS3RoutingRules(item map[string]interface{}) {
	rules, _ := item["routing_rules"].(string)
	if strings.Contains(rules, `:""`) {
		delete(item, "routing_rule")
	} else {
		delete(item, "routing_rules")
	}
}

func s3BucketInlineFieldsByBucket(resources []terraformutils.Resource) map[string]map[string]struct{} {
	fieldsByBucket := map[string]map[string]struct{}{}
	for _, resource := range resources {
		fields, ok := s3BucketSplitResourceInlineFields[resource.InstanceInfo.Type]
		if !ok {
			continue
		}
		bucketName := s3BucketNameForSplitResource(resource)
		if bucketName == "" {
			continue
		}
		if fieldsByBucket[bucketName] == nil {
			fieldsByBucket[bucketName] = map[string]struct{}{}
		}
		for _, field := range fields {
			fieldsByBucket[bucketName][field] = struct{}{}
		}
	}
	return fieldsByBucket
}

func s3BucketNameForSplitResource(resource terraformutils.Resource) string {
	if resource.InstanceState != nil && resource.InstanceState.Attributes != nil {
		if bucketName := resource.InstanceState.Attributes["bucket"]; bucketName != "" {
			return bucketName
		}
	}
	if resource.InstanceState != nil {
		return resource.InstanceState.ID
	}
	return ""
}

func removeS3BucketInlineFields(resource *terraformutils.Resource, fields map[string]struct{}) {
	if resource == nil {
		return
	}
	for field := range fields {
		if resource.Item != nil {
			delete(resource.Item, field)
		}
		if resource.InstanceState != nil {
			deleteFlatmapAttribute(resource.InstanceState.Attributes, field)
		}
	}
}

func removeS3BucketACLComputedPolicy(resource *terraformutils.Resource) {
	if resource == nil {
		return
	}
	acl := ""
	if resource.Item != nil {
		if val, ok := resource.Item["acl"].(string); ok {
			acl = val
		}
	}
	if acl == "" && resource.InstanceState != nil && resource.InstanceState.Attributes != nil {
		acl = resource.InstanceState.Attributes["acl"]
	}
	if acl == "" {
		return
	}
	if resource.Item != nil {
		delete(resource.Item, "access_control_policy")
	}
	if resource.InstanceState != nil {
		deleteFlatmapAttribute(resource.InstanceState.Attributes, "access_control_policy")
	}
}

func deleteFlatmapAttribute(attributes map[string]string, field string) {
	delete(attributes, field)
	prefix := field + "."
	for key := range attributes {
		if strings.HasPrefix(key, prefix) {
			delete(attributes, key)
		}
	}
}
