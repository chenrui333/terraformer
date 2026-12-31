// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/s3control"
	s3controltypes "github.com/aws/aws-sdk-go-v2/service/s3control/types"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const (
	s3AccountPublicAccessBlockResourceType             = "aws_s3_account_public_access_block"
	s3ControlAccessPointResourceType                   = "aws_s3_access_point"
	s3ControlAccessPointPolicyResourceType             = "aws_s3control_access_point_policy"
	s3ControlAccessGrantResourceType                   = "aws_s3control_access_grant"
	s3ControlAccessGrantsInstanceResourceType          = "aws_s3control_access_grants_instance"
	s3ControlAccessGrantsInstanceResourcePolicyType    = "aws_s3control_access_grants_instance_resource_policy"
	s3ControlAccessGrantsLocationResourceType          = "aws_s3control_access_grants_location"
	s3ControlMultiRegionAccessPointResourceType        = "aws_s3control_multi_region_access_point"
	s3ControlObjectLambdaAccessPointResourceType       = "aws_s3control_object_lambda_access_point"
	s3ControlObjectLambdaAccessPointPolicyResourceType = "aws_s3control_object_lambda_access_point_policy"
	s3ControlStorageLensConfigurationResourceType      = "aws_s3control_storage_lens_configuration"
	s3ControlAccessPointIDSeparator                    = ":"
	s3ControlCommaIDSeparator                          = ","
	s3ControlMultiRegionAccessPointRegion              = "us-west-2"
)

var s3ControlAllowEmptyValues = []string{"tags."}

type S3ControlGenerator struct {
	AWSService
}

func (g *S3ControlGenerator) wants(kinds ...string) bool {
	return selectsAWSResource(g.Filter, []string{"s3control_", "s3_access_point", "s3_account_public_access_block"}, kinds...)
}

func (g *S3ControlGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	accountID, err := g.getAccountNumber(config)
	if err != nil {
		return err
	}
	if accountID == nil || *accountID == "" {
		return errors.New("missing account ID for S3 Control discovery")
	}

	svc := (*s3controlSDKReader)(s3control.NewFromConfig(config))
	loadAccountGlobalResources := s3ControlShouldLoadAccountGlobalResources(g.GetArgs()["region"].(string))
	if loadAccountGlobalResources && g.wants("s3_account_public_access_block") && awsIDFiltersMatch(g.Filter, "s3_account_public_access_block", func(id string) bool { return id == *accountID }) {
		if err := g.addAccountPublicAccessBlock(svc, *accountID); err != nil {
			return err
		}
	}
	if g.wants("s3control_access_grant", "s3control_access_grants_instance", "s3control_access_grants_instance_resource_policy", "s3control_access_grants_location") {
		if err := g.loadAccessGrants(svc, *accountID); err != nil {
			return err
		}
	}
	if loadAccountGlobalResources && g.wants("s3control_multi_region_access_point") {
		if err := g.loadOptional(fmt.Sprintf("S3 Control Multi-Region Access Point for %q", *accountID), func() error { return g.loadMultiRegionAccessPoints(svc, *accountID) }, "aws_s3control_multi_region_access_point"); err != nil {
			return err
		}
	}
	if g.wants("s3control_storage_lens_configuration") {
		if err := g.loadOptional(fmt.Sprintf("S3 Control Storage Lens for %q", *accountID), func() error { return g.loadStorageLensConfigurations(svc, *accountID) }, "aws_s3control_storage_lens_configuration"); err != nil {
			return err
		}
	}
	if g.wants("s3_access_point", "s3control_access_point_policy") {
		if err := g.loadAccessPoints(svc, *accountID); err != nil {
			return err
		}
	}
	if g.wants("s3control_object_lambda_access_point", "s3control_object_lambda_access_point_policy") {
		return g.loadObjectLambdaAccessPoints(svc, *accountID)
	}
	return nil
}

func (g *S3ControlGenerator) PostConvertHook() error {
	splitPolicyIDs := s3ControlSplitAccessPointPolicyIDs(g.Resources)
	for i, resource := range g.Resources {
		if resource.InstanceInfo == nil {
			continue
		}
		switch resource.InstanceInfo.Type {
		case s3ControlAccessPointResourceType:
			if resource.InstanceState != nil && splitPolicyIDs[resource.InstanceState.ID] {
				if g.Resources[i].Item != nil {
					delete(g.Resources[i].Item, "policy")
				}
				if g.Resources[i].InstanceState != nil {
					deleteFlatmapAttribute(g.Resources[i].InstanceState.Attributes, "policy")
				}
			}
			escapeS3ControlPolicy(g, &g.Resources[i])
		case s3ControlAccessPointPolicyResourceType,
			s3ControlAccessGrantsInstanceResourcePolicyType,
			s3ControlObjectLambdaAccessPointPolicyResourceType:
			escapeS3ControlPolicy(g, &g.Resources[i])
		}
	}
	return nil
}

func (g *S3ControlGenerator) addAccountPublicAccessBlock(svc *s3controlSDKReader, accountID string) error {
	if accountID == "" {
		return nil
	}
	output, err := svc.GetPublicAccessBlock(context.TODO(), &s3control.GetPublicAccessBlockInput{
		AccountId: aws.String(accountID),
	})
	if s3ControlResourceNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	resource, ok := newS3AccountPublicAccessBlockResource(accountID, output.PublicAccessBlockConfiguration)
	if !ok {
		const reason = "S3 account public access block: effective settings may come from an Organizations policy. Keep an existing block in configuration or remove it from state without destroying it"
		if awsHasTypedFilter(g.Filter, s3AccountPublicAccessBlockResourceType) {
			return importreport.WithReason(importreport.ReasonOperatorInput, importreport.Guidance("cannot establish local ownership of "+reason))
		}
		log.Print("Skipping " + reason)
		// Only the user can look at the policies, so this is not expected.
		g.CountObjects(importreport.ReasonOperatorInput, s3AccountPublicAccessBlockResourceType, 1)
		return nil
	}
	g.Resources = append(g.Resources, resource)
	return nil
}

func (g *S3ControlGenerator) loadAccessGrants(svc *s3controlSDKReader, accountID string) error {
	if accountID == "" {
		return nil
	}
	for _, loader := range []struct {
		name  string
		types []string
		load  func(*s3controlSDKReader, string) error
	}{
		{"instances", []string{"aws_s3control_access_grants_instance", "aws_s3control_access_grants_instance_resource_policy"}, g.loadAccessGrantsInstances},
		{"locations", []string{"aws_s3control_access_grants_location"}, g.loadAccessGrantsLocations},
		{"grants", []string{"aws_s3control_access_grant"}, g.loadAccessGrantResources},
	} {
		if err := g.loadOptional("S3 Access Grants "+loader.name, func() error { return loader.load(svc, accountID) }, loader.types...); err != nil {
			return err
		}
	}
	return nil
}

func (g *S3ControlGenerator) loadAccessGrantsInstances(svc *s3controlSDKReader, accountID string) error {
	paginator := s3control.NewListAccessGrantsInstancesPaginator(svc, &s3control.ListAccessGrantsInstancesInput{
		AccountId: aws.String(accountID),
	})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, instance := range page.AccessGrantsInstancesList {
			if resource, ok := newS3ControlAccessGrantsInstanceResource(accountID, instance); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return g.addAccessGrantsInstanceResourcePolicy(svc, accountID)
}

func (g *S3ControlGenerator) addAccessGrantsInstanceResourcePolicy(svc *s3controlSDKReader, accountID string) error {
	policy, ok, err := g.getAccessGrantsInstanceResourcePolicy(svc, accountID)
	if err != nil || !ok {
		return err
	}
	if resource, ok := newS3ControlAccessGrantsInstanceResourcePolicyResource(accountID, policy); ok {
		g.Resources = append(g.Resources, resource)
	}
	return nil
}

func (g *S3ControlGenerator) loadAccessGrantsLocations(svc *s3controlSDKReader, accountID string) error {
	paginator := s3control.NewListAccessGrantsLocationsPaginator(svc, &s3control.ListAccessGrantsLocationsInput{
		AccountId: aws.String(accountID),
	})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, location := range page.AccessGrantsLocationsList {
			if resource, ok := newS3ControlAccessGrantsLocationResource(accountID, location); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *S3ControlGenerator) loadAccessGrantResources(svc *s3controlSDKReader, accountID string) error {
	paginator := s3control.NewListAccessGrantsPaginator(svc, &s3control.ListAccessGrantsInput{
		AccountId: aws.String(accountID),
	})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, grant := range page.AccessGrantsList {
			if resource, ok := newS3ControlAccessGrantResource(accountID, grant); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *S3ControlGenerator) loadMultiRegionAccessPoints(svc *s3controlSDKReader, accountID string) error {
	paginator := s3control.NewListMultiRegionAccessPointsPaginator(svc, &s3control.ListMultiRegionAccessPointsInput{
		AccountId: aws.String(accountID),
	})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(context.TODO(), s3ControlMultiRegionAccessPointOperationOption)
		if err != nil {
			return err
		}
		for _, accessPoint := range page.AccessPoints {
			g.countUnready(s3ControlMultiRegionAccessPointImportable(accessPoint), s3ControlMultiRegionAccessPointResourceType, s3ControlColonImportID(accountID, StringValue(accessPoint.Name)), awsStateReason(string(accessPoint.Status)))
			if resource, ok := newS3ControlMultiRegionAccessPointResource(accountID, accessPoint); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *S3ControlGenerator) loadStorageLensConfigurations(svc *s3controlSDKReader, accountID string) error {
	paginator := s3control.NewListStorageLensConfigurationsPaginator(svc, &s3control.ListStorageLensConfigurationsInput{
		AccountId: aws.String(accountID),
	})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, configuration := range page.StorageLensConfigurationList {
			if resource, ok := newS3ControlStorageLensConfigurationResource(accountID, configuration); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *S3ControlGenerator) loadAccessPoints(svc *s3controlSDKReader, accountID string) error {
	points := g.wants("s3_access_point")
	policies := g.wants("s3control_access_point_policy")
	ids := awsLookupValues(g.Filter, "s3_access_point", "id")
	policyIDs := awsLookupValues(g.Filter, "s3control_access_point_policy", "id")
	load := func(apiName string) error {
		if apiName == "" {
			return nil
		}
		point, err := svc.GetAccessPoint(context.TODO(), &s3control.GetAccessPointInput{AccountId: &accountID, Name: &apiName})
		if s3ControlResourceNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		name, pointARN := StringValue(point.Name), StringValue(point.AccessPointArn)
		resource, ok := newS3ControlAccessPointResource(accountID, point)
		if !ok {
			const reason = "cannot verify access point ownership, bucket owner or VPC configuration"
			if policies && policyIDs[pointARN] {
				return g.skipResource(importreport.ReasonUnsupported, s3ControlAccessPointPolicyResourceType, pointARN, reason)
			}
			id := s3ControlAccessPointImportID(accountID, apiName, apiName)
			return g.skipResource(importreport.ReasonUnsupported, s3ControlAccessPointResourceType, id, reason)
		}
		if s3ControlAccessPointAPIName(name, pointARN) != apiName {
			return errors.New("GetAccessPoint returned a different access point")
		}
		parent := points && (ids == nil || ids[resource.InstanceState.ID])
		child := policies && (policyIDs == nil || policyIDs[pointARN])
		if !parent && !child {
			return nil
		}
		// The provider also reads the policy inline and can mistake a denied
		// read for absence. Check it even when no standalone policy is wanted.
		policy, configured, err := g.getAccessPointPolicy(svc, accountID, apiName)
		if err != nil {
			return err
		}
		if parent {
			g.Resources = append(g.Resources, resource)
		}
		if child && configured {
			if r, ok := newS3ControlAccessPointPolicyResource(accountID, name, pointARN, policy); ok {
				g.Resources = append(g.Resources, r)
			}
		}
		return nil
	}

	if (!points || ids != nil) && (!policies || policyIDs != nil) {
		names := map[string]bool{}
		for id := range ids {
			if name, ok := strings.CutPrefix(id, accountID+":"); ok {
				names[name] = true
			} else if a, err := arn.Parse(id); err == nil && a.Service == "s3-outposts" && a.AccountID == accountID {
				names[id] = true
			} else {
				return g.skipResource(importreport.ReasonOperatorInput, s3ControlAccessPointResourceType, id, "expected a local account-id:name or Outposts ARN")
			}
		}
		for id := range policyIDs {
			if a, err := arn.Parse(id); err == nil && a.AccountID == accountID {
				if _, ok := s3ControlAccessPointImportIDFromARN(id); ok {
					names[s3ControlAccessPointAPIName(strings.TrimPrefix(a.Resource, "accesspoint/"), id)] = true
					continue
				}
			}
			return g.skipResource(importreport.ReasonOperatorInput, s3ControlAccessPointPolicyResourceType, id, "expected a local access point ARN")
		}
		for _, name := range slices.Sorted(maps.Keys(names)) {
			if err := load(name); err != nil {
				return err
			}
		}
		return nil
	}

	p := s3control.NewListAccessPointsPaginator(svc, &s3control.ListAccessPointsInput{AccountId: &accountID})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListAccessPoints", page.NextToken, false); err != nil {
			return err
		}
		for _, point := range page.AccessPointList {
			pointARN := StringValue(point.AccessPointArn)
			if pointARN != "" {
				if a, err := arn.Parse(pointARN); err != nil || a.AccountID != accountID {
					log.Printf("Skipping S3 access point %q: ARN does not identify a local access point", pointARN)
					g.CountSkipped(importreport.ReasonOwnership, s3ControlAccessPointResourceType, pointARN)
					continue
				}
			}
			if err := load(s3ControlAccessPointAPIName(StringValue(point.Name), pointARN)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *S3ControlGenerator) loadObjectLambdaAccessPoints(svc *s3controlSDKReader, accountID string) error {
	if accountID == "" {
		return nil
	}
	p := s3control.NewListAccessPointsForObjectLambdaPaginator(svc, &s3control.ListAccessPointsForObjectLambdaInput{
		AccountId: aws.String(accountID),
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if s3ControlResourceNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, accessPoint := range page.ObjectLambdaAccessPointList {
			name := StringValue(accessPoint.Name)
			if name == "" {
				continue
			}
			configuration, err := svc.GetAccessPointConfigurationForObjectLambda(context.TODO(), &s3control.GetAccessPointConfigurationForObjectLambdaInput{
				AccountId: aws.String(accountID),
				Name:      aws.String(name),
			})
			if s3ControlResourceNotFound(err) {
				continue
			}
			if err != nil {
				return err
			}
			details, err := svc.GetAccessPointForObjectLambda(context.TODO(), &s3control.GetAccessPointForObjectLambdaInput{
				AccountId: aws.String(accountID),
				Name:      aws.String(name),
			})
			if s3ControlResourceNotFound(err) {
				continue
			}
			if err != nil {
				return err
			}
			if !s3ControlObjectLambdaAccessPointReadable(details) {
				continue
			}
			if resource, ok := newS3ControlObjectLambdaAccessPointResource(accountID, accessPoint, configuration); ok {
				g.Resources = append(g.Resources, resource)
			}
			if err := g.addObjectLambdaAccessPointPolicy(svc, accountID, name); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *S3ControlGenerator) addObjectLambdaAccessPointPolicy(svc *s3controlSDKReader, accountID, name string) error {
	policy, ok, err := g.getObjectLambdaAccessPointPolicy(svc, accountID, name)
	if err != nil || !ok {
		return err
	}
	if resource, ok := newS3ControlObjectLambdaAccessPointPolicyResource(accountID, name, policy); ok {
		g.Resources = append(g.Resources, resource)
	}
	return nil
}

func newS3AccountPublicAccessBlockResource(accountID string, configuration *s3controltypes.PublicAccessBlockConfiguration) (terraformutils.Resource, bool) {
	// GetPublicAccessBlock returns effective settings. Organizations can
	// enforce all four flags or none; only mixed values prove local ownership.
	if accountID == "" || configuration == nil || configuration.BlockPublicAcls == nil ||
		configuration.BlockPublicPolicy == nil || configuration.IgnorePublicAcls == nil || configuration.RestrictPublicBuckets == nil {
		return terraformutils.Resource{}, false
	}
	others := []bool{*configuration.BlockPublicPolicy, *configuration.IgnorePublicAcls, *configuration.RestrictPublicBuckets}
	if !slices.Contains(others, !*configuration.BlockPublicAcls) {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		accountID,
		s3ControlResourceName("account_public_access_block", accountID),
		s3AccountPublicAccessBlockResourceType,
		"aws",
		map[string]string{
			"account_id": accountID,
		},
		s3ControlAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newS3ControlAccessGrantsInstanceResource(accountID string, instance s3controltypes.ListAccessGrantsInstanceEntry) (terraformutils.Resource, bool) {
	instanceID := StringValue(instance.AccessGrantsInstanceId)
	if accountID == "" || instanceID == "" {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		accountID,
		s3ControlResourceName("access_grants_instance", accountID, instanceID),
		s3ControlAccessGrantsInstanceResourceType,
		"aws",
		map[string]string{
			"account_id": accountID,
		},
		s3ControlAllowEmptyValues,
		map[string]interface{}{},
	)
	setAwsFrameworkResourcePreserveIDAfterRefresh(&resource)
	return resource, true
}

func newS3ControlAccessGrantsInstanceResourcePolicyResource(accountID, policy string) (terraformutils.Resource, bool) {
	if accountID == "" || policy == "" {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		accountID,
		s3ControlResourceName("access_grants_instance_resource_policy", accountID),
		s3ControlAccessGrantsInstanceResourcePolicyType,
		"aws",
		map[string]string{
			"account_id": accountID,
			"policy":     policy,
		},
		s3ControlAllowEmptyValues,
		map[string]interface{}{},
	)
	setAwsFrameworkResourcePreserveIDAfterRefresh(&resource)
	return resource, true
}

func newS3ControlAccessGrantsLocationResource(accountID string, location s3controltypes.ListAccessGrantsLocationsEntry) (terraformutils.Resource, bool) {
	locationID := StringValue(location.AccessGrantsLocationId)
	locationScope := StringValue(location.LocationScope)
	iamRoleARN := StringValue(location.IAMRoleArn)
	if accountID == "" || locationID == "" || locationScope == "" || iamRoleARN == "" {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		s3ControlCommaImportID(accountID, locationID),
		s3ControlResourceName("access_grants_location", accountID, locationID),
		s3ControlAccessGrantsLocationResourceType,
		"aws",
		map[string]string{
			"access_grants_location_id": locationID,
			"account_id":                accountID,
			"iam_role_arn":              iamRoleARN,
			"location_scope":            locationScope,
		},
		s3ControlAllowEmptyValues,
		map[string]interface{}{},
	)
	setAwsFrameworkResourcePreserveIDAfterRefresh(&resource)
	return resource, true
}

func newS3ControlAccessGrantResource(accountID string, grant s3controltypes.ListAccessGrantEntry) (terraformutils.Resource, bool) {
	grantID := StringValue(grant.AccessGrantId)
	locationID := StringValue(grant.AccessGrantsLocationId)
	permission := string(grant.Permission)
	if accountID == "" || grantID == "" || locationID == "" || permission == "" || grant.Grantee == nil {
		return terraformutils.Resource{}, false
	}
	if StringValue(grant.Grantee.GranteeIdentifier) == "" || grant.Grantee.GranteeType == "" {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		s3ControlCommaImportID(accountID, grantID),
		s3ControlResourceName("access_grant", accountID, grantID),
		s3ControlAccessGrantResourceType,
		"aws",
		map[string]string{
			"access_grant_id":           grantID,
			"access_grants_location_id": locationID,
			"account_id":                accountID,
			"permission":                permission,
		},
		s3ControlAllowEmptyValues,
		map[string]interface{}{},
	)
	setAwsFrameworkResourcePreserveIDAfterRefresh(&resource)
	return resource, true
}

func newS3ControlMultiRegionAccessPointResource(accountID string, accessPoint s3controltypes.MultiRegionAccessPointReport) (terraformutils.Resource, bool) {
	name := StringValue(accessPoint.Name)
	if accountID == "" || name == "" || !s3ControlMultiRegionAccessPointImportable(accessPoint) {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		s3ControlColonImportID(accountID, name),
		s3ControlResourceName("multi_region_access_point", accountID, name),
		s3ControlMultiRegionAccessPointResourceType,
		"aws",
		map[string]string{
			"account_id": accountID,
		},
		s3ControlAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newS3ControlStorageLensConfigurationResource(accountID string, configuration s3controltypes.ListStorageLensConfigurationEntry) (terraformutils.Resource, bool) {
	configID := StringValue(configuration.Id)
	if accountID == "" || configID == "" {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		s3ControlColonImportID(accountID, configID),
		s3ControlResourceName("storage_lens_configuration", accountID, configID),
		s3ControlStorageLensConfigurationResourceType,
		"aws",
		map[string]string{
			"account_id": accountID,
			"config_id":  configID,
		},
		s3ControlAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newS3ControlAccessPointResource(accountID string, accessPoint *s3control.GetAccessPointOutput) (terraformutils.Resource, bool) {
	if accessPoint == nil {
		return terraformutils.Resource{}, false
	}
	name := StringValue(accessPoint.Name)
	bucket := StringValue(accessPoint.Bucket)
	accessPointARN := StringValue(accessPoint.AccessPointArn)
	pointARN, err := arn.Parse(accessPointARN)
	if err != nil || accountID == "" || pointARN.AccountID != accountID || name == "" || bucket == "" {
		return terraformutils.Resource{}, false
	}
	// A general purpose bucket can belong to a different account. Ownership
	// of the access point comes from its ARN, not BucketAccountId.
	owner := StringValue(accessPoint.BucketAccountId)
	switch pointARN.Service {
	case "s3", "s3express":
		if pointARN.Resource != "accesspoint/"+name || !accountNumber.MatchString(owner) || pointARN.Service == "s3express" && owner != accountID {
			return terraformutils.Resource{}, false
		}
	case "s3-outposts":
		if !strings.HasSuffix(pointARN.Resource, "/accesspoint/"+name) || owner != "" && owner != accountID {
			return terraformutils.Resource{}, false
		}
	default:
		return terraformutils.Resource{}, false
	}
	if accessPoint.NetworkOrigin == s3controltypes.NetworkOriginVpc && (accessPoint.VpcConfiguration == nil || StringValue(accessPoint.VpcConfiguration.VpcId) == "") {
		return terraformutils.Resource{}, false
	}
	attributes := map[string]string{
		"account_id": accountID,
		"bucket":     bucket,
		"name":       name,
	}
	if owner != "" {
		attributes["bucket_account_id"] = owner
	}
	return terraformutils.NewResource(
		s3ControlAccessPointImportID(accountID, name, accessPointARN),
		s3ControlResourceName("access_point", accountID, name, accessPointARN),
		s3ControlAccessPointResourceType,
		"aws",
		attributes,
		[]string{"tags.", `^public_access_block_configuration\.0\.(block_public_acls|block_public_policy|ignore_public_acls|restrict_public_buckets)$`},
		map[string]interface{}{},
	), true
}

func newS3ControlAccessPointPolicyResource(accountID, accessPointName, accessPointARN, policy string) (terraformutils.Resource, bool) {
	if accountID == "" || accessPointName == "" || accessPointARN == "" || policy == "" {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		accessPointARN,
		s3ControlResourceName("access_point_policy", accountID, accessPointName, accessPointARN),
		s3ControlAccessPointPolicyResourceType,
		"aws",
		map[string]string{
			"access_point_arn": accessPointARN,
			"policy":           policy,
		},
		s3ControlAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newS3ControlObjectLambdaAccessPointResource(accountID string, accessPoint s3controltypes.ObjectLambdaAccessPoint, configuration *s3control.GetAccessPointConfigurationForObjectLambdaOutput) (terraformutils.Resource, bool) {
	name := StringValue(accessPoint.Name)
	if accountID == "" || name == "" || !s3ControlObjectLambdaAccessPointImportable(configuration) {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		s3ControlObjectLambdaAccessPointImportID(accountID, name),
		s3ControlResourceName("object_lambda_access_point", accountID, name, StringValue(accessPoint.ObjectLambdaAccessPointArn)),
		s3ControlObjectLambdaAccessPointResourceType,
		"aws",
		map[string]string{
			"account_id": accountID,
			"name":       name,
		},
		s3ControlAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newS3ControlObjectLambdaAccessPointPolicyResource(accountID, name, policy string) (terraformutils.Resource, bool) {
	if accountID == "" || name == "" || policy == "" {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		s3ControlObjectLambdaAccessPointImportID(accountID, name),
		s3ControlResourceName("object_lambda_access_point_policy", accountID, name),
		s3ControlObjectLambdaAccessPointPolicyResourceType,
		"aws",
		map[string]string{
			"account_id": accountID,
			"name":       name,
			"policy":     policy,
		},
		s3ControlAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func (g *S3ControlGenerator) getAccessPointPolicy(svc *s3controlSDKReader, accountID, apiName string) (string, bool, error) {
	if accountID == "" || apiName == "" {
		return "", false, nil
	}
	policyOutput, err := svc.GetAccessPointPolicy(context.TODO(), &s3control.GetAccessPointPolicyInput{
		AccountId: aws.String(accountID),
		Name:      aws.String(apiName),
	})
	if s3ControlResourceNotFound(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if policyOutput == nil {
		return "", false, nil
	}
	policy := StringValue(policyOutput.Policy)
	if policy == "" {
		return "", false, nil
	}
	if _, ok, err := g.getAccessPointPolicyStatus(svc, accountID, apiName); err != nil || !ok {
		return "", false, err
	}
	return policy, true, nil
}

func (g *S3ControlGenerator) getAccessPointPolicyStatus(svc *s3controlSDKReader, accountID, apiName string) (*s3controltypes.PolicyStatus, bool, error) {
	//listcheck:allow error access points of directory buckets are never public
	statusOutput, err := svc.GetAccessPointPolicyStatus(context.TODO(), &s3control.GetAccessPointPolicyStatusInput{
		AccountId: aws.String(accountID),
		Name:      aws.String(apiName),
	})
	if s3ControlResourceNotFound(err) {
		return nil, false, nil
	}
	if s3ControlDirectoryBucketPolicyStatusUnsupported(err) {
		return &s3controltypes.PolicyStatus{IsPublic: false}, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	if statusOutput == nil || statusOutput.PolicyStatus == nil {
		return nil, false, nil
	}
	return statusOutput.PolicyStatus, true, nil
}

func (g *S3ControlGenerator) getObjectLambdaAccessPointPolicy(svc *s3controlSDKReader, accountID, name string) (string, bool, error) {
	if accountID == "" || name == "" {
		return "", false, nil
	}
	policyOutput, err := svc.GetAccessPointPolicyForObjectLambda(context.TODO(), &s3control.GetAccessPointPolicyForObjectLambdaInput{
		AccountId: aws.String(accountID),
		Name:      aws.String(name),
	})
	if s3ControlResourceNotFound(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, g.skipOptional("S3 Control Object Lambda access point policy for "+name, err, "aws_s3control_object_lambda_access_point_policy")
	}
	if policyOutput == nil {
		return "", false, nil
	}
	policy := StringValue(policyOutput.Policy)
	if policy == "" {
		return "", false, nil
	}
	statusOutput, err := svc.GetAccessPointPolicyStatusForObjectLambda(context.TODO(), &s3control.GetAccessPointPolicyStatusForObjectLambdaInput{
		AccountId: aws.String(accountID),
		Name:      aws.String(name),
	})
	if s3ControlResourceNotFound(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, g.skipOptional("S3 Control Object Lambda access point policy status for "+name, err, "aws_s3control_object_lambda_access_point_policy")
	}
	if statusOutput == nil || statusOutput.PolicyStatus == nil {
		return "", false, nil
	}
	return policy, true, nil
}

func (g *S3ControlGenerator) getAccessGrantsInstanceResourcePolicy(svc *s3controlSDKReader, accountID string) (string, bool, error) {
	if accountID == "" {
		return "", false, nil
	}
	policyOutput, err := svc.GetAccessGrantsInstanceResourcePolicy(context.TODO(), &s3control.GetAccessGrantsInstanceResourcePolicyInput{
		AccountId: aws.String(accountID),
	})
	if s3ControlResourceNotFound(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, g.skipOptional(fmt.Sprintf("S3 Control Access Grants instance resource policy for %q", accountID), err, "aws_s3control_access_grants_instance_resource_policy")
	}
	if policyOutput == nil {
		return "", false, nil
	}
	policy := StringValue(policyOutput.Policy)
	if policy == "" {
		return "", false, nil
	}
	return policy, true, nil
}

func s3ControlAccessPointImportID(accountID, accessPointName, accessPointARN string) string {
	if s3ControlARNService(accessPointARN) == "s3-outposts" {
		return accessPointARN
	}
	return strings.Join([]string{accountID, accessPointName}, s3ControlAccessPointIDSeparator)
}

func s3ControlAccessPointImportIDFromARN(accessPointARN string) (string, bool) {
	parsedARN, err := arn.Parse(accessPointARN)
	if err != nil {
		return "", false
	}
	switch parsedARN.Service {
	case "s3", "s3express":
		accessPointName := strings.TrimPrefix(parsedARN.Resource, "accesspoint/")
		if accessPointName == parsedARN.Resource || parsedARN.AccountID == "" || accessPointName == "" {
			return "", false
		}
		return s3ControlAccessPointImportID(parsedARN.AccountID, accessPointName, accessPointARN), true
	case "s3-outposts":
		return accessPointARN, true
	default:
		return "", false
	}
}

func s3ControlObjectLambdaAccessPointImportID(accountID, accessPointName string) string {
	return strings.Join([]string{accountID, accessPointName}, s3ControlAccessPointIDSeparator)
}

func s3ControlCommaImportID(parts ...string) string {
	return strings.Join(parts, s3ControlCommaIDSeparator)
}

func s3ControlColonImportID(parts ...string) string {
	return strings.Join(parts, s3ControlAccessPointIDSeparator)
}

func s3ControlAccessPointAPIName(accessPointName, accessPointARN string) string {
	if s3ControlARNService(accessPointARN) == "s3-outposts" {
		return accessPointARN
	}
	return accessPointName
}

func s3ControlARNService(value string) string {
	parsedARN, err := arn.Parse(value)
	if err != nil {
		return ""
	}
	return parsedARN.Service
}

func s3ControlObjectLambdaAccessPointImportable(configuration *s3control.GetAccessPointConfigurationForObjectLambdaOutput) bool {
	if configuration == nil || configuration.Configuration == nil {
		return false
	}
	return StringValue(configuration.Configuration.SupportingAccessPoint) != "" &&
		len(configuration.Configuration.TransformationConfigurations) > 0
}

func s3ControlObjectLambdaAccessPointReadable(accessPoint *s3control.GetAccessPointForObjectLambdaOutput) bool {
	return accessPoint != nil && accessPoint.Alias != nil
}

func s3ControlMultiRegionAccessPointImportable(accessPoint s3controltypes.MultiRegionAccessPointReport) bool {
	switch accessPoint.Status {
	case s3controltypes.MultiRegionAccessPointStatusReady,
		s3controltypes.MultiRegionAccessPointStatusInconsistentAcrossRegions:
		return true
	default:
		return false
	}
}

func s3ControlMultiRegionAccessPointOperationOption(options *s3control.Options) {
	options.Region = s3ControlMultiRegionAccessPointRegion
}

func s3ControlShouldLoadAccountGlobalResources(region string) bool {
	return region == NoRegion || region == MainRegionPublicPartition
}

func s3ControlResourceName(parts ...string) string {
	var name strings.Builder
	for _, part := range parts {
		if part == "" {
			continue
		}
		if name.Len() > 0 {
			name.WriteString("_")
		}
		name.WriteString(strconv.Itoa(len(part)))
		name.WriteString("_")
		name.WriteString(part)
	}
	return name.String()
}

func s3ControlResourceNotFound(err error) bool {
	if err == nil {
		return false
	}
	var notFound *s3controltypes.NotFoundException
	if errors.As(err, &notFound) {
		return true
	}
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	switch apiErr.ErrorCode() {
	case "NoSuchAccessGrant",
		"NoSuchAccessGrantsInstance",
		"NoSuchAccessGrantsLocation",
		"AccessGrantsInstanceResourcePolicyNotExists",
		"AccessGrantsInstanceNotExistsError",
		"NoSuchAccessPoint",
		"NoSuchAccessPointPolicy",
		"NoSuchBucket",
		"NoSuchPublicAccessBlockConfiguration",
		"NotFound",
		"NotFoundException",
		"ResourceNotFoundException":
		return true
	default:
		return false
	}
}

func s3ControlDirectoryBucketPolicyStatusUnsupported(err error) bool {
	if err == nil {
		return false
	}
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	switch apiErr.ErrorCode() {
	case "MethodNotAllowed", "UnknownError":
		return true
	default:
		return false
	}
}

func s3ControlSplitAccessPointPolicyIDs(resources []terraformutils.Resource) map[string]bool {
	ids := map[string]bool{}
	for _, resource := range resources {
		if resource.InstanceInfo == nil || resource.InstanceInfo.Type != s3ControlAccessPointPolicyResourceType {
			continue
		}
		if resource.InstanceState == nil || resource.InstanceState.ID == "" {
			continue
		}
		ids[resource.InstanceState.ID] = true
		if resource.InstanceState.Attributes != nil {
			if id, ok := s3ControlAccessPointImportIDFromARN(resource.InstanceState.Attributes["access_point_arn"]); ok {
				ids[id] = true
			}
		}
	}
	return ids
}

// escapeS3ControlPolicy keeps the exact text, which the provider compares. A
// heredoc would add a line break.
func escapeS3ControlPolicy(g *S3ControlGenerator, resource *terraformutils.Resource) {
	if resource == nil || resource.Item == nil {
		return
	}
	policy, ok := resource.Item["policy"].(string)
	if !ok || policy == "" {
		return
	}
	resource.Item["policy"] = g.escapeAwsInterpolation(policy)
}
