// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"testing"

	securityhubtypes "github.com/aws/aws-sdk-go-v2/service/securityhub/types"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const privateDenial = "User: arn:aws:iam::123456789012:user/private is not authorized to perform: example:List"

func TestAWSSkipOptional(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(io.Discard) })
	for _, tc := range []struct {
		name string
		err  error
		skip bool
	}{
		{"success", nil, true},
		{"unsupported in region", &smithy.GenericAPIError{Code: "UnsupportedOperationException", Message: privateDenial}, true},
		{"not found", &smithy.GenericAPIError{Code: "ResourceNotFoundException"}, true},
		{"rejected parameter", &smithy.GenericAPIError{Code: "ValidationException", Fault: smithy.FaultClient}, false},
		{"unknown value", &smithy.GenericAPIError{Code: "ValidationException", Message: "1 validation error detected: Value 'NEW_OS' at 'operatingSystem' failed to satisfy constraint: Member must satisfy enum value set: [WINDOWS]"}, true},
		{"no subscription", &smithy.GenericAPIError{Code: "SubscriptionRequiredException"}, true},
		{"deleted pipeline", &smithy.GenericAPIError{Code: "PipelineDeletedException"}, true},
		{"missing policy", &smithy.GenericAPIError{Code: "NoSuchAccessPointPolicy"}, true},
		{"unknown code", &smithy.GenericAPIError{Code: "SomethingNewException"}, false},
		{"operation timeout", &smithy.GenericAPIError{Code: "OperationTimeoutException"}, false},
		{"request timeout", &smithy.GenericAPIError{Code: "RequestTimeoutException"}, false},
		{"S3 throttling", &smithy.GenericAPIError{Code: "SlowDown"}, false},
		{"table throttling", &smithy.GenericAPIError{Code: "ProvisionedThroughputExceededException"}, false},
		{"expired request", &smithy.GenericAPIError{Code: "RequestExpired"}, false},
		{"bad signature", &smithy.GenericAPIError{Code: "InvalidSignatureException"}, false},
		{"KMS denial", &smithy.GenericAPIError{Code: "KMSAccessDeniedException"}, false},
		{"organization denial elsewhere", &smithy.GenericAPIError{Code: "OrganizationAccessDeniedException"}, false},
		{"IAM denial", &smithy.GenericAPIError{Code: "AccessDeniedException", Message: privateDenial}, false},
		{"EC2 denial", &smithy.GenericAPIError{Code: "UnauthorizedOperation"}, false},
		{"Query API denial", &smithy.GenericAPIError{Code: "AuthorizationError"}, false},
		{"throttled", &smithy.GenericAPIError{Code: "ThrottlingException"}, false},
		{"server fault", &smithy.GenericAPIError{Code: "InternalFailure", Fault: smithy.FaultServer}, false},
		{"connection", errors.New("dial tcp: i/o timeout"), false},
	} {
		if err := awsSkipOptional("test resources", tc.err); (err == nil) != tc.skip || (err != nil && !errors.Is(err, tc.err)) {
			t.Errorf("%s: error = %v, want skip %t", tc.name, err, tc.skip)
		}
	}
	if strings.Contains(logs.String(), privateDenial) || !strings.Contains(logs.String(), "UnsupportedOperationException") {
		t.Errorf("skip log leaked the response or lost its code: %q", logs.String())
	}
	err := importreport.ProviderFailure("resource discovery", awsSkipOptional("test resources",
		&smithy.GenericAPIError{Code: "AccessDeniedException", Message: privateDenial}))
	if strings.Contains(err.Error(), "private") || !strings.Contains(err.Error(), "AWS denied access to test resources") {
		t.Errorf("reported denial = %q", err)
	}
}

// These services used to log and drop any failure of their optional types.
func TestOptionalLoadersStopOnDenial(t *testing.T) {
	denied := &smithy.GenericAPIError{Code: "AccessDeniedException", Message: privateDenial}
	unsupported := &smithy.GenericAPIError{Code: "UnsupportedOperationException"}
	for name, build := range map[string]func(AWSService) (*AWSService, func(func() error) error){
		"app_runner": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &AppRunnerGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.getOptionalAppRunnerResources(appRunnerOptionalResourceLoader{"x", f})
			}
		},
		"appsync": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &AppSyncGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.loadOptionalResources([]appSyncOptionalResourceLoader{{"x", f}})
			}
		},
		"athena": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &AthenaGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.loadOptionalResources([]athenaOptionalResourceLoader{{"x", f}})
			}
		},
		"backup": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &BackupGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.loadOptionalResources([]backupOptionalResourceLoader{{name: "x", load: f}})
			}
		},
		"chime": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &ChimeGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.getOptionalChimeResources(chimeOptionalResourceLoader{"x", f})
			}
		},
		"cognito": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &CognitoGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.loadOptionalResources([]cognitoOptionalResourceLoader{{name: "x", load: f}})
			}
		},
		"config": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &ConfigGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.loadOptionalResources([]configOptionalResourceLoader{{"x", f}})
			}
		},
		"connect": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &ConnectGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.getOptionalConnectResources(connectOptionalResourceLoader{"x", f})
			}
		},
		"docdb": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &DocDBGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.loadOptionalResources([]docDBOptionalResourceLoader{{"x", f}})
			}
		},
		"ecr": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &EcrGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.getOptionalRegistryResources(ecrOptionalResourceLoader{"x", f})
			}
		},
		"globalaccelerator": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &GlobalAcceleratorGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.loadOptionalResources([]globalAcceleratorOptionalResourceLoader{{"x", f}})
			}
		},
		"glue": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &GlueGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.loadOptionalResources([]glueOptionalResourceLoader{{"x", f}})
			}
		},
		"kinesis": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &KinesisGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.loadOptionalResources([]kinesisOptionalResourceLoader{{"x", f}})
			}
		},
		"lakeformation": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &LakeFormationGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.loadOptionalResources([]lakeFormationOptionalResourceLoader{{"x", f}})
			}
		},
		"notifications": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &NotificationsGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.getOptionalNotificationsResources(notificationsOptionalResourceLoader{"x", f})
			}
		},
		"ssm": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &SsmGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.loadOptionalResources([]ssmOptionalResourceLoader{{"x", f}})
			}
		},
	} {
		service, run := build(discoveryService(func(*http.Request) (*http.Response, error) {
			return discoveryXML(200, discoveryIdentity)
		}))
		if err := run(func() error { return denied }); !errors.Is(err, denied) {
			t.Errorf("%s: denial returned %v", name, err)
		}
		if err := run(func() error { return unsupported }); err != nil {
			t.Errorf("%s: unsupported feature returned %v", name, err)
		}
		if err := run(func() error {
			config, err := service.generateConfig()
			if err != nil {
				return err
			}
			if _, err := service.getAccountNumber(config); err != nil {
				t.Errorf("%s: first request failed: %v", name, err)
			}
			return unsupported
		}); !errors.Is(err, unsupported) {
			t.Errorf("%s: failure after a successful request returned %v", name, err)
		}
		if err := run(func() error {
			service.Resources = append(service.Resources, terraformutils.Resource{})
			return unsupported
		}); !errors.Is(err, unsupported) {
			t.Errorf("%s: failure after adding a resource returned %v", name, err)
		}
	}
}

func TestEcrRepositoryPolicyDenial(t *testing.T) {
	for _, operation := range []string{"GetRepositoryPolicy", "GetLifecyclePolicy", ""} {
		service := discoveryService(func(r *http.Request) (*http.Response, error) {
			target := r.Header.Get("X-Amz-Target")
			status, body := 400, ""
			switch {
			case strings.HasSuffix(target, ".DescribeRepositories"):
				status, body = 200, `{"repositories":[{"repositoryName":"app","registryId":"123456789012"}]}`
			case operation != "" && strings.HasSuffix(target, "."+operation):
				body = `{"__type":"AccessDeniedException","message":"` + privateDenial + `"}`
			case strings.HasSuffix(target, ".GetRepositoryPolicy"):
				body = `{"__type":"RepositoryPolicyNotFoundException"}`
			case strings.HasSuffix(target, ".GetLifecyclePolicy"):
				body = `{"__type":"LifecyclePolicyNotFoundException"}`
			default:
				body = `{"__type":"UnsupportedOperationException"}`
			}
			resp, err := discoveryXML(status, body)
			resp.Header.Set("Content-Type", "application/x-amz-json-1.1")
			return resp, err
		})
		g := &EcrGenerator{AWSService: service}
		err := g.InitResources()
		if operation == "" {
			if err != nil || len(g.Resources) != 1 {
				t.Errorf("repository without policies = %v, %v", g.Resources, err)
			}
		} else if !awsDenied(err) {
			t.Errorf("%s denial returned %v", operation, err)
		}
	}
}

func TestSecurityHubOrganizationDenial(t *testing.T) {
	message := "User is not authorized to perform: securityhub:ListOrganizationAdminAccounts"
	denied := &securityhubtypes.AccessDeniedException{Message: &message}
	if !awsIAMDenied(denied) || awsIAMDenied(&smithy.GenericAPIError{Code: "AccessDeniedException", Message: "not subscribed"}) {
		t.Fatal("cannot tell a policy denial from a service refusal")
	}
	for filter, fails := range map[string]bool{"": false, "securityhub_insight": false, "securityhub_organization_configuration": false, "securityhub_organization_admin_account": true} {
		g := &SecurityhubGenerator{}
		if filter != "" {
			g.Filter = []terraformutils.ResourceFilter{{ServiceName: filter, FieldPath: "id", AcceptableValues: []string{"x"}}}
		}
		if err := g.skipOrganizationSettings(denied); (err != nil) != fails {
			t.Errorf("filter %q: error = %v", filter, err)
		}
	}
}

const discoveryIdentity = `<GetCallerIdentityResponse><GetCallerIdentityResult><Account>123456789012</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`

func TestAWSUnavailableCodesBelongToOneAPI(t *testing.T) {
	for name, codes := range awsUnavailableCodes {
		for _, code := range codes {
			err := &smithy.GenericAPIError{Code: code}
			if awsSkipOptional(name, err) != nil || awsSkipOptional("another API", err) == nil {
				t.Errorf("%s must be unavailable for %s only", code, name)
			}
		}
	}
	// The names must be the ones the services pass.
	unavailable := func(code string) func() error {
		return func() error { return &smithy.GenericAPIError{Code: code} }
	}
	if err := (&ConfigGenerator{}).loadOptionalResources([]configOptionalResourceLoader{
		{"organization config rules", unavailable("OrganizationAccessDeniedException")},
	}); err != nil {
		t.Error(err)
	}
	if err := (&BackupGenerator{}).loadOptionalResources([]backupOptionalResourceLoader{
		{name: "global settings", load: unavailable("InvalidRequestException")},
	}); err != nil {
		t.Error(err)
	}
}

func TestAWSNoRegionalEndpoint(t *testing.T) {
	lookup := awsLookupHost
	t.Cleanup(func() { awsLookupHost = lookup })
	missing := func(host string) error {
		return &smithy.OperationError{ServiceID: "Example", Err: &net.DNSError{Name: host, IsNotFound: true}}
	}
	for _, tc := range []struct {
		name   string
		err    error
		online bool
		skip   bool
	}{
		{"no endpoint", missing("chime.eu-west-9.amazonaws.com"), true, true},
		{"resolver finds nothing", missing("chime.eu-west-9.amazonaws.com"), false, false},
		{"custom endpoint", missing("aws.internal.example"), true, false},
		{"resolver failure", &net.DNSError{Name: "chime.eu-west-9.amazonaws.com", IsTimeout: true}, true, false},
	} {
		awsLookupHost = func(_ context.Context, host string) ([]string, error) {
			if host != "sts.eu-west-9.amazonaws.com" {
				t.Errorf("looked up %q", host)
			}
			if !tc.online {
				return nil, &net.DNSError{Name: host, IsNotFound: true}
			}
			return []string{"192.0.2.1"}, nil
		}
		if err := awsSkipOptional("test resources", tc.err); (err == nil) != tc.skip {
			t.Errorf("%s: error = %v, want skip %t", tc.name, err, tc.skip)
		}
	}
}

// The first page of a scan proves that the type is available, so a later
// failure must stop the import even with a code that would allow a skip.
func TestOptionalScansStopAfterFirstPage(t *testing.T) {
	args := map[string]interface{}{"region": "us-east-1"}
	for _, tc := range []struct {
		scan   string // last part of X-Amz-Target, or the end of the path
		build  func(AWSService) terraformutils.ServiceGenerator
		parent map[string]string
	}{
		{"/workgroups", func(s AWSService) terraformutils.ServiceGenerator { return &AthenaGenerator{AWSService: s} }, nil},
		{"/data-catalogs", func(s AWSService) terraformutils.ServiceGenerator { return &AthenaGenerator{AWSService: s} }, nil},
		{"/named-queries", func(s AWSService) terraformutils.ServiceGenerator { return &AthenaGenerator{AWSService: s} }, nil},
		{"/workgroups/primary/prepared-statements", func(s AWSService) terraformutils.ServiceGenerator { return &AthenaGenerator{AWSService: s} },
			map[string]string{"/workgroups": `{"WorkGroups":[{"Name":"primary","State":"ENABLED"}]}`}},
		{"/audit/frameworks", func(s AWSService) terraformutils.ServiceGenerator { return &BackupGenerator{AWSService: s} }, nil},
		{"/plans/plan/selections", func(s AWSService) terraformutils.ServiceGenerator { return &BackupGenerator{AWSService: s} },
			map[string]string{"/backup/plans": `{"BackupPlansList":[{"BackupPlanId":"plan","BackupPlanName":"plan"}]}`}},
		{"/restore-testing/plans/plan/selections", func(s AWSService) terraformutils.ServiceGenerator { return &BackupGenerator{AWSService: s} },
			map[string]string{"/restore-testing/plans": `{"RestoreTestingPlans":[{"RestoreTestingPlanName":"plan"}]}`}},
		{"DescribeEnvironmentMemberships", func(s AWSService) terraformutils.ServiceGenerator { return &Cloud9Generator{AWSService: s} }, map[string]string{
			"ListEnvironments":          `{"environmentIds":["env"]}`,
			"DescribeEnvironmentStatus": `{"status":"ready"}`,
			"DescribeEnvironments":      `{"environments":[{"id":"env","type":"ec2","lifecycle":{"status":"CREATED"}}]}`,
		}},
		{"ListEventDataStores", func(s AWSService) terraformutils.ServiceGenerator { return &CloudTrailGenerator{AWSService: s} }, nil},
		{"DescribeConfigurationAggregators", func(s AWSService) terraformutils.ServiceGenerator { return &ConfigGenerator{AWSService: s} }, nil},
		{"DescribeOrganizationConfigRules", func(s AWSService) terraformutils.ServiceGenerator { return &ConfigGenerator{AWSService: s} }, nil},
		{"/instance/one/storage-configs", func(s AWSService) terraformutils.ServiceGenerator { return &ConnectGenerator{AWSService: s} },
			map[string]string{"/instance": `{"InstanceSummaryList":[{"Id":"one","InstanceAlias":"one","InstanceStatus":"ACTIVE"}]}`}},
		{"ListTestGridProjects", func(s AWSService) terraformutils.ServiceGenerator { return &DeviceFarmGenerator{AWSService: s} }, nil},
		{"ListInstanceProfiles", func(s AWSService) terraformutils.ServiceGenerator { return &DeviceFarmGenerator{AWSService: s} }, nil},
		{"ListDevicePools", func(s AWSService) terraformutils.ServiceGenerator { return &DeviceFarmGenerator{AWSService: s} }, deviceFarmParent},
		{"ListNetworkProfiles", func(s AWSService) terraformutils.ServiceGenerator { return &DeviceFarmGenerator{AWSService: s} }, deviceFarmParent},
		{"ListUploads", func(s AWSService) terraformutils.ServiceGenerator {
			s.Filter = []terraformutils.ResourceFilter{{ServiceName: "devicefarm_upload", FieldPath: "id", AcceptableValues: []string{"x"}}}
			return &DeviceFarmGenerator{AWSService: s}
		}, deviceFarmParent},
		{"ListCustomRoutingAccelerators", func(s AWSService) terraformutils.ServiceGenerator { return &GlobalAcceleratorGenerator{AWSService: s} }, nil},
		{"GetClassifiers", func(s AWSService) terraformutils.ServiceGenerator { return &GlueGenerator{AWSService: s} }, nil},
		{"GetPartitionIndexes", func(s AWSService) terraformutils.ServiceGenerator { return &GlueGenerator{AWSService: s} }, map[string]string{
			"GetDatabases": `{"DatabaseList":[{"Name":"db"}]}`,
			"GetTables":    `{"TableList":[{"Name":"table"}]}`,
		}},
		{"/ListLFTags", func(s AWSService) terraformutils.ServiceGenerator { return &LakeFormationGenerator{AWSService: s} }, nil},
		{"/prod/multiplexes", func(s AWSService) terraformutils.ServiceGenerator { return &MediaLiveGenerator{AWSService: s} }, nil},
		{"/prod/multiplexes/one/programs", func(s AWSService) terraformutils.ServiceGenerator { return &MediaLiveGenerator{AWSService: s} },
			map[string]string{"/prod/multiplexes": `{"multiplexes":[{"id":"one","name":"one","state":"IDLE"}]}`}},
		{"ListFirewallRules", func(s AWSService) terraformutils.ServiceGenerator { return &Route53ResolverGenerator{AWSService: s} }, map[string]string{
			"ListFirewallRuleGroups": `{"FirewallRuleGroups":[{"Id":"group","Name":"group"}]}`,
			"GetFirewallRuleGroup":   `{"FirewallRuleGroup":{"Id":"group","Name":"group","Status":"COMPLETE"}}`,
		}},
		{"ListDocuments", func(s AWSService) terraformutils.ServiceGenerator { return &SsmGenerator{AWSService: s} }, nil},
		{"DescribeMaintenanceWindowTargets", func(s AWSService) terraformutils.ServiceGenerator { return &SsmGenerator{AWSService: s} }, ssmParent},
		{"DescribeMaintenanceWindowTasks", func(s AWSService) terraformutils.ServiceGenerator { return &SsmGenerator{AWSService: s} }, ssmParent},
		{"/v20180820/accessgrantsinstance/grants", func(s AWSService) terraformutils.ServiceGenerator { return &S3ControlGenerator{AWSService: s} }, nil},
		{"/storagelens", func(s AWSService) terraformutils.ServiceGenerator { return &S3ControlGenerator{AWSService: s} }, nil},
		{"/mrap/instances", func(s AWSService) terraformutils.ServiceGenerator { return &S3ControlGenerator{AWSService: s} }, nil},
	} {
		for _, failFirst := range []bool{true, false} {
			pages := 0
			service := discoveryService(func(r *http.Request) (*http.Response, error) {
				var body []byte
				if r.Body != nil {
					body, _ = io.ReadAll(r.Body)
				}
				if strings.HasPrefix(r.URL.Host, "sts.") {
					return discoveryXML(200, discoveryIdentity)
				}
				xml := strings.HasPrefix(r.URL.Path, "/v20180820/")
				operation := arnLastSegment(r.Header.Get("X-Amz-Target"), ".")
				matches := func(name string) bool {
					return operation == name || operation == "" && strings.HasSuffix(strings.TrimSuffix(r.URL.Path, "/"), name)
				}
				status, answer := 200, "{}"
				if xml {
					answer = "<Result/>"
				}
				for name, page := range tc.parent {
					if matches(name) {
						answer = page
					}
				}
				if matches(tc.scan) {
					pages++
					next := strings.Contains(string(body)+r.URL.RawQuery, "page-two")
					switch {
					case !failFirst && !next && xml:
						answer = "<Result><NextToken>page-two</NextToken></Result>"
					case !failFirst && !next:
						answer = `{"NextToken":"page-two","nextToken":"page-two"}`
					case xml:
						status, answer = 400, "<ErrorResponse><Error><Code>UnsupportedOperation</Code></Error></ErrorResponse>"
					default:
						status, answer = 400, `{"__type":"UnsupportedOperationException"}`
					}
				}
				resp, err := discoveryXML(status, answer)
				if !xml {
					resp.Header.Set("Content-Type", "application/x-amz-json-1.1")
				}
				if status != 200 {
					resp.Header.Set("X-Amzn-ErrorType", "UnsupportedOperationException")
				}
				return resp, err
			})
			service.Args = args
			err := tc.build(service).InitResources()
			// The instance is read before its grants, so even their first page
			// comes after a success.
			if tc.scan == "/v20180820/accessgrantsinstance/grants" {
				if !awsUnsupported(err) || pages == 0 {
					t.Errorf("%s: failed page returned %v after %d requests", tc.scan, err, pages)
				}
				continue
			}
			if failFirst && (err != nil || pages == 0) {
				t.Errorf("%s: unsupported first page returned %v after %d requests", tc.scan, err, pages)
			}
			if !failFirst && (!awsUnsupported(err) || pages < 2) {
				t.Errorf("%s: failed second page returned %v after %d requests", tc.scan, err, pages)
			}
		}
	}
}

var deviceFarmParent = map[string]string{"ListProjects": `{"projects":[{"arn":"arn:aws:devicefarm:us-west-2:123456789012:project:one","name":"one"}]}`}

var ssmParent = map[string]string{"DescribeMaintenanceWindows": `{"WindowIdentities":[{"WindowId":"mw-1","Name":"one"}]}`}

// A repository can be deleted between the list and the reads of its policies.
func TestEcrDeletedRepository(t *testing.T) {
	for _, operation := range []string{"GetRepositoryPolicy", "GetLifecyclePolicy"} {
		g := &EcrGenerator{AWSService: discoveryService(func(r *http.Request) (*http.Response, error) {
			body, _ := io.ReadAll(r.Body)
			var answer string
			status := 200
			switch target := arnLastSegment(r.Header.Get("X-Amz-Target"), "."); {
			case target == "DescribeRepositories":
				answer = `{"repositories":[{"repositoryName":"gone","registryId":"1"},{"repositoryName":"kept","registryId":"1"}]}`
			case target == operation && strings.Contains(string(body), "gone"):
				status, answer = 400, `{"__type":"RepositoryNotFoundException"}`
			case target == "GetRepositoryPolicy":
				answer = `{"policyText":"{}"}`
			case target == "GetLifecyclePolicy":
				answer = `{"lifecyclePolicyText":"{}"}`
			default:
				status, answer = 400, `{"__type":"UnsupportedOperationException"}`
			}
			resp, err := discoveryXML(status, answer)
			resp.Header.Set("Content-Type", "application/x-amz-json-1.1")
			return resp, err
		})}
		if err := g.InitResources(); err != nil || len(g.Resources) != 3 {
			t.Errorf("%s: resources = %v, error = %v", operation, g.Resources, err)
		}
		for _, resource := range g.Resources {
			if resource.InstanceState.ID != "kept" {
				t.Errorf("%s kept deleted repository %v", operation, resource.InstanceState.ID)
			}
		}
	}
}

// A denial for an object outside the selected ARNs says nothing about them.
func TestKinesisReadsSelectedStreamsOnly(t *testing.T) {
	const prefix = "arn:aws:kinesis:us-east-1:123456789012:stream/"
	for _, tc := range []struct {
		filter, id string
		reads      string
	}{
		{"kinesis_stream_consumer", prefix + "payments/consumer/app:1", "payments summary"},
		{"kinesis_resource_policy", prefix + "payments", "payments summary, payments policy"},
		{"kinesis_resource_policy", prefix + "payments/consumer/app:1", "payments summary, app policy"},
		{"", prefix + "payments", "payments summary, payments policy"},
	} {
		var reads []string
		g := &KinesisGenerator{AWSService: discoveryService(func(r *http.Request) (*http.Response, error) {
			body, _ := io.ReadAll(r.Body)
			request, answer := string(body), "{}"
			switch arnLastSegment(r.Header.Get("X-Amz-Target"), ".") {
			case "ListStreams":
				answer = `{"StreamNames":["orders","payments"],"HasMoreStreams":false}`
			case "DescribeStreamSummary":
				name := "orders"
				if strings.Contains(request, "payments") {
					name = "payments"
				}
				reads = append(reads, name+" summary")
				answer = `{"StreamDescriptionSummary":{"StreamARN":"` + prefix + name + `"}}`
			case "ListStreamConsumers":
				answer = `{"Consumers":[{"ConsumerARN":"` + prefix + `payments/consumer/app:1","ConsumerName":"app","ConsumerStatus":"ACTIVE"}]}`
			case "GetResourcePolicy":
				name := "payments"
				if strings.Contains(request, "consumer/app") {
					name = "app"
				}
				reads = append(reads, name+" policy")
			}
			resp, err := discoveryXML(200, answer)
			resp.Header.Set("Content-Type", "application/x-amz-json-1.1")
			return resp, err
		})}
		g.Filter = []terraformutils.ResourceFilter{{ServiceName: tc.filter, FieldPath: "id", AcceptableValues: []string{tc.id}}}
		if err := g.InitResources(); err != nil || strings.Join(reads, ", ") != tc.reads {
			t.Errorf("%s=%s read %q, %v; want %q", tc.filter, tc.id, reads, err, tc.reads)
		}
	}
}
