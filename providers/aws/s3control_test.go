// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3control"
	s3controltypes "github.com/aws/aws-sdk-go-v2/service/s3control/types"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const (
	testS3ControlAccountID      = "123456789012"
	testS3ControlAccessPointARN = "arn:aws:s3:us-east-1:123456789012:accesspoint/core-ap"
)

func TestS3ControlAccessPointImportIDs(t *testing.T) {
	outpostsARN := "arn:aws:s3-outposts:us-east-1:123456789012:outpost/op-1234567890123456/accesspoint/core-ap"
	tests := []struct {
		name string
		got  string
		want string
	}{
		{
			name: "access point",
			got:  s3ControlAccessPointImportID(testS3ControlAccountID, "core-ap", testS3ControlAccessPointARN),
			want: "123456789012:core-ap",
		},
		{
			name: "outposts access point",
			got:  s3ControlAccessPointImportID(testS3ControlAccountID, "core-ap", outpostsARN),
			want: outpostsARN,
		},
		{
			name: "object lambda access point",
			got:  s3ControlObjectLambdaAccessPointImportID(testS3ControlAccountID, "core-olap"),
			want: "123456789012:core-olap",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Fatalf("import ID = %q, want %q", tt.got, tt.want)
			}
		})
	}
}

func TestS3ControlAccessPointAPIName(t *testing.T) {
	outpostsARN := "arn:aws:s3-outposts:us-east-1:123456789012:outpost/op-1234567890123456/accesspoint/core-ap"
	if got := s3ControlAccessPointAPIName("core-ap", testS3ControlAccessPointARN); got != "core-ap" {
		t.Fatalf("regular access point API name = %q, want %q", got, "core-ap")
	}
	if got := s3ControlAccessPointAPIName("core-ap", outpostsARN); got != outpostsARN {
		t.Fatalf("outposts access point API name = %q, want %q", got, outpostsARN)
	}
}

func TestNewS3ControlAccessPointResource(t *testing.T) {
	resource, ok := newS3ControlAccessPointResource(testS3ControlAccountID, &s3control.GetAccessPointOutput{
		AccessPointArn:  aws.String(testS3ControlAccessPointARN),
		Bucket:          aws.String("core-bucket"),
		BucketAccountId: aws.String(testS3ControlAccountID),
		Name:            aws.String("core-ap"),
	})
	assertS3ControlResourceAttributes(t, resource, ok, s3ControlAccessPointResourceType, "123456789012:core-ap",
		[]string{"access_point", testS3ControlAccountID, "core-ap", testS3ControlAccessPointARN},
		map[string]string{
			"account_id":        testS3ControlAccountID,
			"bucket":            "core-bucket",
			"bucket_account_id": testS3ControlAccountID,
			"name":              "core-ap",
		})

	if _, ok := newS3ControlAccessPointResource("", &s3control.GetAccessPointOutput{
		Bucket: aws.String("core-bucket"),
		Name:   aws.String("core-ap"),
	}); ok {
		t.Fatal("access point with empty account ID should be skipped")
	}
	if _, ok := newS3ControlAccessPointResource(testS3ControlAccountID, &s3control.GetAccessPointOutput{
		Name: aws.String("core-ap"),
	}); ok {
		t.Fatal("access point with empty bucket should be skipped")
	}
	if _, ok := newS3ControlAccessPointResource(testS3ControlAccountID, &s3control.GetAccessPointOutput{
		Bucket: aws.String("core-bucket"),
	}); ok {
		t.Fatal("access point with empty name should be skipped")
	}
	if _, ok := newS3ControlAccessPointResource(testS3ControlAccountID, nil); ok {
		t.Fatal("nil access point should be skipped")
	}
}

func TestNewS3ControlOutpostsAccessPointResource(t *testing.T) {
	outpostsARN := "arn:aws:s3-outposts:us-east-1:123456789012:outpost/op-1234567890123456/accesspoint/core-ap"
	resource, ok := newS3ControlAccessPointResource(testS3ControlAccountID, &s3control.GetAccessPointOutput{
		AccessPointArn: aws.String(outpostsARN),
		Bucket:         aws.String("arn:aws:s3-outposts:us-east-1:123456789012:outpost/op-1234567890123456/bucket/core-bucket"),
		Name:           aws.String("core-ap"),
	})
	assertS3ControlResourceAttributes(t, resource, ok, s3ControlAccessPointResourceType, outpostsARN,
		[]string{"access_point", testS3ControlAccountID, "core-ap", outpostsARN},
		map[string]string{
			"account_id": testS3ControlAccountID,
			"bucket":     "arn:aws:s3-outposts:us-east-1:123456789012:outpost/op-1234567890123456/bucket/core-bucket",
			"name":       "core-ap",
		})
}

func TestNewS3ControlAccessPointPolicyResource(t *testing.T) {
	policy := `{"Version":"2012-10-17"}`
	resource, ok := newS3ControlAccessPointPolicyResource(testS3ControlAccountID, "core-ap", testS3ControlAccessPointARN, policy)
	assertS3ControlResourceAttributes(t, resource, ok, s3ControlAccessPointPolicyResourceType, testS3ControlAccessPointARN,
		[]string{"access_point_policy", testS3ControlAccountID, "core-ap", testS3ControlAccessPointARN},
		map[string]string{
			"access_point_arn": testS3ControlAccessPointARN,
			"policy":           policy,
		})

	if _, ok := newS3ControlAccessPointPolicyResource("", "core-ap", testS3ControlAccessPointARN, policy); ok {
		t.Fatal("policy with empty account ID should be skipped")
	}
	if _, ok := newS3ControlAccessPointPolicyResource(testS3ControlAccountID, "", testS3ControlAccessPointARN, policy); ok {
		t.Fatal("policy with empty access point name should be skipped")
	}
	if _, ok := newS3ControlAccessPointPolicyResource(testS3ControlAccountID, "core-ap", "", policy); ok {
		t.Fatal("policy with empty access point ARN should be skipped")
	}
	if _, ok := newS3ControlAccessPointPolicyResource(testS3ControlAccountID, "core-ap", testS3ControlAccessPointARN, ""); ok {
		t.Fatal("policy with empty policy body should be skipped")
	}
}

func TestNewS3ControlObjectLambdaAccessPointResource(t *testing.T) {
	configuration := testS3ControlObjectLambdaConfiguration()
	objectLambdaARN := "arn:aws:s3-object-lambda:us-east-1:123456789012:accesspoint/core-olap"
	resource, ok := newS3ControlObjectLambdaAccessPointResource(testS3ControlAccountID, s3controltypes.ObjectLambdaAccessPoint{
		Name:                       aws.String("core-olap"),
		ObjectLambdaAccessPointArn: aws.String(objectLambdaARN),
	}, configuration)
	assertS3ControlResourceAttributes(t, resource, ok, s3ControlObjectLambdaAccessPointResourceType, "123456789012:core-olap",
		[]string{"object_lambda_access_point", testS3ControlAccountID, "core-olap", objectLambdaARN},
		map[string]string{
			"account_id": testS3ControlAccountID,
			"name":       "core-olap",
		})

	if _, ok := newS3ControlObjectLambdaAccessPointResource("", s3controltypes.ObjectLambdaAccessPoint{Name: aws.String("core-olap")}, configuration); ok {
		t.Fatal("object lambda access point with empty account ID should be skipped")
	}
	if _, ok := newS3ControlObjectLambdaAccessPointResource(testS3ControlAccountID, s3controltypes.ObjectLambdaAccessPoint{}, configuration); ok {
		t.Fatal("object lambda access point with empty name should be skipped")
	}
	if _, ok := newS3ControlObjectLambdaAccessPointResource(testS3ControlAccountID, s3controltypes.ObjectLambdaAccessPoint{Name: aws.String("core-olap")}, nil); ok {
		t.Fatal("object lambda access point with empty configuration should be skipped")
	}
}

func TestNewS3ControlObjectLambdaAccessPointPolicyResource(t *testing.T) {
	policy := `{"Version":"2012-10-17"}`
	resource, ok := newS3ControlObjectLambdaAccessPointPolicyResource(testS3ControlAccountID, "core-olap", policy)
	assertS3ControlResourceAttributes(t, resource, ok, s3ControlObjectLambdaAccessPointPolicyResourceType, "123456789012:core-olap",
		[]string{"object_lambda_access_point_policy", testS3ControlAccountID, "core-olap"},
		map[string]string{
			"account_id": testS3ControlAccountID,
			"name":       "core-olap",
			"policy":     policy,
		})

	if _, ok := newS3ControlObjectLambdaAccessPointPolicyResource("", "core-olap", policy); ok {
		t.Fatal("object lambda policy with empty account ID should be skipped")
	}
	if _, ok := newS3ControlObjectLambdaAccessPointPolicyResource(testS3ControlAccountID, "", policy); ok {
		t.Fatal("object lambda policy with empty name should be skipped")
	}
	if _, ok := newS3ControlObjectLambdaAccessPointPolicyResource(testS3ControlAccountID, "core-olap", ""); ok {
		t.Fatal("object lambda policy with empty policy body should be skipped")
	}
}

func TestS3AccountPublicAccessRejectsAmbiguousSettings(t *testing.T) {
	for _, value := range []bool{true, false} {
		config := &s3controltypes.PublicAccessBlockConfiguration{
			BlockPublicAcls: &value, BlockPublicPolicy: &value, IgnorePublicAcls: &value, RestrictPublicBuckets: &value,
		}
		if _, ok := newS3AccountPublicAccessBlockResource(testS3ControlAccountID, config); ok {
			t.Fatalf("organization-level setting %t claimed as local", value)
		}
		config.BlockPublicPolicy = aws.Bool(!value)
		config.BlockPublicAcls = nil
		if _, ok := newS3AccountPublicAccessBlockResource(testS3ControlAccountID, config); ok {
			t.Fatal("incomplete settings claimed as local")
		}
	}
}

func TestS3AccountPublicAccessReportsUnprovenOwnership(t *testing.T) {
	const effective = `<PublicAccessBlockConfiguration>
		<BlockPublicAcls>true</BlockPublicAcls><BlockPublicPolicy>true</BlockPublicPolicy>
		<IgnorePublicAcls>true</IgnorePublicAcls><RestrictPublicBuckets>true</RestrictPublicBuckets>
	</PublicAccessBlockConfiguration>`
	for _, filter := range []string{"", "s3_account_public_access_block=123456789012", "Type=s3_account_public_access_block;Name=account_id;Value=123456789012"} {
		t.Run(filter, func(t *testing.T) {
			logs := captureDiscoveryLog(t)
			g := &S3ControlGenerator{AWSService: discoveryAnswers(func(operation, _ string) (int, string) {
				if operation == "/v20180820/configuration/publicAccessBlock" {
					return 200, effective
				}
				return 200, ""
			})}
			if filter != "" {
				if err := g.ParseFilters([]string{filter}); err != nil {
					t.Fatal(err)
				}
			}
			skips := &importreport.Skips{}
			g.CollectSkips(skips)
			err := g.InitResources()
			if (err != nil) != (filter != "") || len(g.Resources) != 0 {
				t.Fatalf("resources: %v, error: %v", g.Resources, err)
			}
			want := importreport.Skip{Reason: importreport.ReasonOperatorInput, Type: "aws_s3_account_public_access_block", Objects: 1}
			if rows := skips.All(); err == nil && !slices.Equal(rows, []importreport.Skip{want}) || err != nil && importreport.ReasonFor(err, "") != want.Reason {
				t.Errorf("counted %v, error %v", rows, err)
			}
			message := logs.String()
			if err != nil {
				message = err.Error()
			}
			if !strings.Contains(message, "Organizations policy") || !strings.Contains(message, "without destroying") {
				t.Fatalf("missing migration warning: %s", message)
			}
		})
	}
}

func TestS3AccessPointRejectsIncompleteDiscovery(t *testing.T) {
	const path = "/v20180820/accesspoint"
	for _, failure := range []string{"denied", "cycle"} {
		calls := 0
		g := &S3ControlGenerator{AWSService: discoveryAnswers(func(operation, query string) (int, string) {
			calls++
			if operation != path || calls > 2 {
				t.Fatalf("unexpected request %s %s", operation, query)
			}
			if calls == 2 {
				if query != "nextToken=again" {
					t.Fatalf("missing continuation token: %s", query)
				}
				if failure == "denied" {
					return 403, "<ErrorResponse><Error><Code>AccessDenied</Code></Error></ErrorResponse>"
				}
			}
			return 200, "<ListAccessPointsResult><NextToken>again</NextToken></ListAccessPointsResult>"
		})}
		if err := g.ParseFilters([]string{"Type=s3_access_point;Name=account_id;Value=" + testS3ControlAccountID}); err != nil {
			t.Fatal(err)
		}
		if err := g.InitResources(); err == nil || calls != 2 {
			t.Errorf("%s: %d calls, error %v", failure, calls, err)
		}
	}
}

func TestS3AccessPointWithoutVerifiableBucketOwner(t *testing.T) {
	checkDiscoverySkip(t, "s3_access_point", "123456789012:core-ap", func(t *testing.T, filter string) error {
		g := S3ControlGenerator{AWSService: discoveryAnswers(func(operation, _ string) (int, string) {
			switch operation {
			case "/v20180820/accesspoint":
				return 200, `<ListAccessPointsResult><AccessPointList><AccessPoint><Name>core-ap</Name><AccessPointArn>` + testS3ControlAccessPointARN + `</AccessPointArn></AccessPoint></AccessPointList></ListAccessPointsResult>`
			case "/v20180820/accesspoint/core-ap":
				return 200, `<GetAccessPointResult><Name>core-ap</Name><AccessPointArn>` + testS3ControlAccessPointARN + `</AccessPointArn><Bucket>shared</Bucket></GetAccessPointResult>`
			default:
				t.Fatalf("unexpected request %s", operation)
				return 0, ""
			}
		})}
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		err := g.InitResources()
		assertResourceIDs(t, g.Resources)
		return err
	})
}

func TestS3AccessPointIDOnSharedBucket(t *testing.T) {
	g := &S3ControlGenerator{AWSService: discoveryAnswers(func(operation, _ string) (int, string) {
		if operation == "/v20180820/accesspoint/core-ap/policy" {
			return 404, "<ErrorResponse><Error><Code>NoSuchAccessPointPolicy</Code></Error></ErrorResponse>"
		}
		if operation != "/v20180820/accesspoint/core-ap" {
			t.Fatalf("unexpected request %s", operation)
		}
		return 200, `<GetAccessPointResult><Name>core-ap</Name><AccessPointArn>` + testS3ControlAccessPointARN + `</AccessPointArn>
			<Bucket>shared</Bucket><BucketAccountId>210987654321</BucketAccountId></GetAccessPointResult>`
	})}
	if err := g.ParseFilters([]string{"Type=s3_access_point;Name=id;Value='123456789012:core-ap'"}); err != nil {
		t.Fatal(err)
	}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	assertResourceIDs(t, g.Resources, "aws_s3_access_point 123456789012:core-ap")
	if got := g.Resources[0].InstanceState.Attributes["bucket_account_id"]; got != "210987654321" {
		t.Fatalf("lost bucket owner: %q", got)
	}
}

func TestNewS3ControlStorageReleaseResources(t *testing.T) {
	accountPublicAccessBlock, ok := newS3AccountPublicAccessBlockResource(testS3ControlAccountID, &s3controltypes.PublicAccessBlockConfiguration{
		BlockPublicAcls: aws.Bool(true), BlockPublicPolicy: aws.Bool(false), IgnorePublicAcls: aws.Bool(true), RestrictPublicBuckets: aws.Bool(false),
	})
	assertS3ControlResourceAttributes(t, accountPublicAccessBlock, ok, s3AccountPublicAccessBlockResourceType, testS3ControlAccountID,
		[]string{"account_public_access_block", testS3ControlAccountID},
		map[string]string{"account_id": testS3ControlAccountID})

	instance, ok := newS3ControlAccessGrantsInstanceResource(testS3ControlAccountID, s3controltypes.ListAccessGrantsInstanceEntry{
		AccessGrantsInstanceId: aws.String("default"),
	})
	assertS3ControlResourceAttributes(t, instance, ok, s3ControlAccessGrantsInstanceResourceType, testS3ControlAccountID,
		[]string{"access_grants_instance", testS3ControlAccountID, "default"},
		map[string]string{"account_id": testS3ControlAccountID})
	assertAwsFrameworkResourcePreserveIDAfterRefresh(t, instance)

	policyBody := `{"Version":"2012-10-17"}`
	resourcePolicy, ok := newS3ControlAccessGrantsInstanceResourcePolicyResource(testS3ControlAccountID, policyBody)
	assertS3ControlResourceAttributes(t, resourcePolicy, ok, s3ControlAccessGrantsInstanceResourcePolicyType, testS3ControlAccountID,
		[]string{"access_grants_instance_resource_policy", testS3ControlAccountID},
		map[string]string{"account_id": testS3ControlAccountID, "policy": policyBody})
	assertAwsFrameworkResourcePreserveIDAfterRefresh(t, resourcePolicy)

	location, ok := newS3ControlAccessGrantsLocationResource(testS3ControlAccountID, s3controltypes.ListAccessGrantsLocationsEntry{
		AccessGrantsLocationId: aws.String("default"),
		IAMRoleArn:             aws.String("arn:aws:iam::123456789012:role/access-grants"),
		LocationScope:          aws.String("s3://"),
	})
	assertS3ControlResourceAttributes(t, location, ok, s3ControlAccessGrantsLocationResourceType, "123456789012,default",
		[]string{"access_grants_location", testS3ControlAccountID, "default"},
		map[string]string{
			"access_grants_location_id": "default",
			"account_id":                testS3ControlAccountID,
			"iam_role_arn":              "arn:aws:iam::123456789012:role/access-grants",
			"location_scope":            "s3://",
		})
	assertAwsFrameworkResourcePreserveIDAfterRefresh(t, location)

	grant, ok := newS3ControlAccessGrantResource(testS3ControlAccountID, s3controltypes.ListAccessGrantEntry{
		AccessGrantId:          aws.String("grant-123"),
		AccessGrantsLocationId: aws.String("default"),
		Grantee: &s3controltypes.Grantee{
			GranteeIdentifier: aws.String("arn:aws:iam::123456789012:role/app"),
			GranteeType:       s3controltypes.GranteeTypeIam,
		},
		Permission: s3controltypes.PermissionRead,
	})
	assertS3ControlResourceAttributes(t, grant, ok, s3ControlAccessGrantResourceType, "123456789012,grant-123",
		[]string{"access_grant", testS3ControlAccountID, "grant-123"},
		map[string]string{
			"access_grant_id":           "grant-123",
			"access_grants_location_id": "default",
			"account_id":                testS3ControlAccountID,
			"permission":                "READ",
		})
	assertAwsFrameworkResourcePreserveIDAfterRefresh(t, grant)

	mrap, ok := newS3ControlMultiRegionAccessPointResource(testS3ControlAccountID, s3controltypes.MultiRegionAccessPointReport{
		Name:   aws.String("global-assets"),
		Status: s3controltypes.MultiRegionAccessPointStatusReady,
	})
	assertS3ControlResourceAttributes(t, mrap, ok, s3ControlMultiRegionAccessPointResourceType, "123456789012:global-assets",
		[]string{"multi_region_access_point", testS3ControlAccountID, "global-assets"},
		map[string]string{"account_id": testS3ControlAccountID})

	storageLens, ok := newS3ControlStorageLensConfigurationResource(testS3ControlAccountID, s3controltypes.ListStorageLensConfigurationEntry{
		Id: aws.String("org-lens"),
	})
	assertS3ControlResourceAttributes(t, storageLens, ok, s3ControlStorageLensConfigurationResourceType, "123456789012:org-lens",
		[]string{"storage_lens_configuration", testS3ControlAccountID, "org-lens"},
		map[string]string{"account_id": testS3ControlAccountID, "config_id": "org-lens"})
}

func TestS3ControlAccessPointImportIDFromARN(t *testing.T) {
	outpostsARN := "arn:aws:s3-outposts:us-east-1:123456789012:outpost/op-1234567890123456/accesspoint/core-ap"
	tests := []struct {
		name string
		arn  string
		want string
		ok   bool
	}{
		{name: "regular access point", arn: testS3ControlAccessPointARN, want: "123456789012:core-ap", ok: true},
		{name: "s3 express access point", arn: "arn:aws:s3express:us-east-1:123456789012:accesspoint/core-ap", want: "123456789012:core-ap", ok: true},
		{name: "outposts access point", arn: outpostsARN, want: outpostsARN, ok: true},
		{name: "invalid arn", arn: "not-an-arn", ok: false},
		{name: "wrong service", arn: "arn:aws:sqs:us-east-1:123456789012:queue/core", ok: false},
		{name: "wrong resource", arn: "arn:aws:s3:us-east-1:123456789012:bucket/core", ok: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := s3ControlAccessPointImportIDFromARN(tt.arn)
			if ok != tt.ok {
				t.Fatalf("ok = %t, want %t", ok, tt.ok)
			}
			if got != tt.want {
				t.Fatalf("import ID = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestS3ControlObjectLambdaAccessPointImportable(t *testing.T) {
	tests := []struct {
		name          string
		configuration *s3control.GetAccessPointConfigurationForObjectLambdaOutput
		want          bool
	}{
		{name: "valid", configuration: testS3ControlObjectLambdaConfiguration(), want: true},
		{name: "nil output", want: false},
		{name: "nil configuration", configuration: &s3control.GetAccessPointConfigurationForObjectLambdaOutput{}, want: false},
		{name: "empty supporting access point", configuration: &s3control.GetAccessPointConfigurationForObjectLambdaOutput{
			Configuration: &s3controltypes.ObjectLambdaConfiguration{
				TransformationConfigurations: []s3controltypes.ObjectLambdaTransformationConfiguration{{}},
			},
		}, want: false},
		{name: "empty transformations", configuration: &s3control.GetAccessPointConfigurationForObjectLambdaOutput{
			Configuration: &s3controltypes.ObjectLambdaConfiguration{
				SupportingAccessPoint: aws.String(testS3ControlAccessPointARN),
			},
		}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := s3ControlObjectLambdaAccessPointImportable(tt.configuration); got != tt.want {
				t.Fatalf("importable = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestS3ControlObjectLambdaAccessPointReadable(t *testing.T) {
	tests := []struct {
		name        string
		accessPoint *s3control.GetAccessPointForObjectLambdaOutput
		want        bool
	}{
		{name: "valid", accessPoint: &s3control.GetAccessPointForObjectLambdaOutput{Alias: &s3controltypes.ObjectLambdaAccessPointAlias{}}, want: true},
		{name: "nil output", want: false},
		{name: "nil alias", accessPoint: &s3control.GetAccessPointForObjectLambdaOutput{}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := s3ControlObjectLambdaAccessPointReadable(tt.accessPoint); got != tt.want {
				t.Fatalf("readable = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestS3ControlMultiRegionAccessPointImportable(t *testing.T) {
	tests := []struct {
		name   string
		status s3controltypes.MultiRegionAccessPointStatus
		want   bool
	}{
		{name: "ready", status: s3controltypes.MultiRegionAccessPointStatusReady, want: true},
		{name: "inconsistent", status: s3controltypes.MultiRegionAccessPointStatusInconsistentAcrossRegions, want: true},
		{name: "creating", status: s3controltypes.MultiRegionAccessPointStatusCreating, want: false},
		{name: "deleting", status: s3controltypes.MultiRegionAccessPointStatusDeleting, want: false},
		{name: "empty", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := s3ControlMultiRegionAccessPointImportable(s3controltypes.MultiRegionAccessPointReport{Status: tt.status}); got != tt.want {
				t.Fatalf("importable = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestS3ControlMultiRegionAccessPointOperationOption(t *testing.T) {
	options := &s3control.Options{Region: "eu-central-1"}
	s3ControlMultiRegionAccessPointOperationOption(options)
	if options.Region != s3ControlMultiRegionAccessPointRegion {
		t.Fatalf("Region = %q, want %q", options.Region, s3ControlMultiRegionAccessPointRegion)
	}
}

func TestS3ControlShouldLoadAccountGlobalResources(t *testing.T) {
	tests := []struct {
		name   string
		region string
		want   bool
	}{
		{name: "default import", region: NoRegion, want: true},
		{name: "canonical public partition region", region: MainRegionPublicPartition, want: true},
		{name: "global sentinel", region: GlobalRegion, want: false},
		{name: "mrap control plane region", region: s3ControlMultiRegionAccessPointRegion, want: false},
		{name: "other regional import", region: "eu-central-1", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := s3ControlShouldLoadAccountGlobalResources(tt.region); got != tt.want {
				t.Fatalf("s3ControlShouldLoadAccountGlobalResources(%q) = %t, want %t", tt.region, got, tt.want)
			}
		})
	}
}

func TestS3ControlResourceNameAvoidsSanitizedCollisions(t *testing.T) {
	left := terraformutils.TfSanitize(s3ControlResourceName("access_point", testS3ControlAccountID, "a_b", "c"))
	right := terraformutils.TfSanitize(s3ControlResourceName("access_point", testS3ControlAccountID, "a", "b_c"))
	if left == right {
		t.Fatalf("resource names collide: %q", left)
	}
}

func TestS3ControlResourceNotFound(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", want: false},
		{name: "typed not found", err: &s3controltypes.NotFoundException{}, want: true},
		{name: "no such access grant", err: &smithy.GenericAPIError{Code: "NoSuchAccessGrant"}, want: true},
		{name: "no such access grants instance", err: &smithy.GenericAPIError{Code: "NoSuchAccessGrantsInstance"}, want: true},
		{name: "no such access point", err: &smithy.GenericAPIError{Code: "NoSuchAccessPoint"}, want: true},
		{name: "no account public access block", err: &smithy.GenericAPIError{Code: "NoSuchPublicAccessBlockConfiguration"}, want: true},
		{name: "no such policy", err: &smithy.GenericAPIError{Code: "NoSuchAccessPointPolicy"}, want: true},
		{name: "wrapped not found", err: errors.Join(errors.New("lookup failed"), &s3controltypes.NotFoundException{}), want: true},
		{name: "access denied", err: &smithy.GenericAPIError{Code: "AccessDenied"}, want: false},
		{name: "generic", err: errors.New("boom"), want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := s3ControlResourceNotFound(tt.err); got != tt.want {
				t.Fatalf("not found = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestS3ControlDirectoryBucketPolicyStatusUnsupported(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", want: false},
		{name: "method not allowed", err: &smithy.GenericAPIError{Code: "MethodNotAllowed"}, want: true},
		{name: "unknown error", err: &smithy.GenericAPIError{Code: "UnknownError"}, want: true},
		{name: "access denied", err: &smithy.GenericAPIError{Code: "AccessDenied"}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := s3ControlDirectoryBucketPolicyStatusUnsupported(tt.err); got != tt.want {
				t.Fatalf("unsupported = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestS3ControlPostConvertHookWrapsSplitPolicies(t *testing.T) {
	accessPoint, ok := newS3ControlAccessPointResource(testS3ControlAccountID, &s3control.GetAccessPointOutput{
		AccessPointArn:  aws.String(testS3ControlAccessPointARN),
		BucketAccountId: aws.String(testS3ControlAccountID),
		Bucket:          aws.String("core-bucket"),
		Name:            aws.String("core-ap"),
	})
	if !ok {
		t.Fatal("access point should be importable")
	}
	accessPoint.Item = map[string]interface{}{
		"name":   "core-ap",
		"policy": `{"Resource":"${aws:username}"}`,
	}
	accessPoint.InstanceState.Attributes["policy"] = `{"Resource":"${aws:username}"}`

	policyResource, ok := newS3ControlAccessPointPolicyResource(testS3ControlAccountID, "core-ap", testS3ControlAccessPointARN, `{"Resource":"${aws:username}"}`)
	if !ok {
		t.Fatal("access point policy should be importable")
	}
	policyResource.Item = map[string]interface{}{
		"policy": `{"Resource":"${aws:username}"}`,
	}

	generator := S3ControlGenerator{
		AWSService: AWSService{
			Service: terraformutils.Service{
				Resources: []terraformutils.Resource{accessPoint, policyResource},
			},
		},
	}
	if err := generator.PostConvertHook(); err != nil {
		t.Fatalf("PostConvertHook() error = %v", err)
	}
	if _, ok := generator.Resources[0].Item["policy"]; ok {
		t.Fatal("inline access point policy was not removed when split policy resource exists")
	}
	if _, ok := generator.Resources[0].InstanceState.Attributes["policy"]; ok {
		t.Fatal("inline access point policy flatmap attribute was not removed")
	}
	want := "<<POLICY\n{\"Resource\":\"$" + "$" + "{aws:username}\"}\nPOLICY"
	if got := generator.Resources[1].Item["policy"]; got != want {
		t.Fatalf("split policy = %q, want %q", got, want)
	}
}

func TestS3ControlSplitAccessPointPolicyIDsIncludesImportedARN(t *testing.T) {
	policyResource, ok := newS3ControlAccessPointPolicyResource(testS3ControlAccountID, "core-ap", testS3ControlAccessPointARN, "{\"Version\":\"2012-10-17\"}")
	if !ok {
		t.Fatal("access point policy should be importable")
	}

	ids := s3ControlSplitAccessPointPolicyIDs([]terraformutils.Resource{policyResource})
	if !ids[testS3ControlAccessPointARN] {
		t.Fatalf("split policy IDs did not include policy import ARN: %#v", ids)
	}
	if !ids["123456789012:core-ap"] {
		t.Fatalf("split policy IDs did not include provider read ID derived from access_point_arn: %#v", ids)
	}
}

func assertS3ControlResourceAttributes(t *testing.T, resource terraformutils.Resource, ok bool, resourceType, resourceID string, nameParts []string, attributes map[string]string) {
	t.Helper()
	if !ok {
		t.Fatal("resource was skipped")
	}
	if resource.InstanceInfo.Type != resourceType {
		t.Fatalf("resource type = %q, want %q", resource.InstanceInfo.Type, resourceType)
	}
	if resource.InstanceState.ID != resourceID {
		t.Fatalf("resource ID = %q, want %q", resource.InstanceState.ID, resourceID)
	}
	for name, want := range attributes {
		if got := resource.InstanceState.Attributes[name]; got != want {
			t.Fatalf("attribute %q = %q, want %q", name, got, want)
		}
	}
	wantName := terraformutils.TfSanitize(s3ControlResourceName(nameParts...))
	if resource.ResourceName != wantName {
		t.Fatalf("resource name = %q, want %q", resource.ResourceName, wantName)
	}
}

func testS3ControlObjectLambdaConfiguration() *s3control.GetAccessPointConfigurationForObjectLambdaOutput {
	return &s3control.GetAccessPointConfigurationForObjectLambdaOutput{
		Configuration: &s3controltypes.ObjectLambdaConfiguration{
			SupportingAccessPoint: aws.String(testS3ControlAccessPointARN),
			TransformationConfigurations: []s3controltypes.ObjectLambdaTransformationConfiguration{
				{},
			},
		},
	}
}
