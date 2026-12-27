// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"

	securityhubtypes "github.com/aws/aws-sdk-go-v2/service/securityhub/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const privateDenial = "User: arn:aws:iam::123456789012:user/private is not authorized to perform: example:List"

func awsAnswer(status int, code, message string) error {
	return &smithy.OperationError{ServiceID: "Example", OperationName: "ListExamples", Err: &smithyhttp.ResponseError{
		Response: &smithyhttp.Response{Response: &http.Response{StatusCode: status}},
		Err:      &smithy.GenericAPIError{Code: code, Message: message},
	}}
}

func TestAWSSkipOptional(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(io.Discard) })
	const absent, skipped, fatal = "absent", "skipped", "fatal"
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"success", nil, absent},
		{"not found", awsAnswer(400, "ResourceNotFoundException", ""), absent},
		{"deleted pipeline", awsAnswer(400, "PipelineDeletedException", ""), absent},
		{"missing policy", awsAnswer(404, "NoSuchAccessPointPolicy", ""), absent},
		{"no Access Grants", awsAnswer(404, "AccessGrantsInstanceNotExistsError", ""), absent},
		{"no Access Grants policy", awsAnswer(404, "AccessGrantsInstanceResourcePolicyNotExists", ""), absent},
		{"unsupported in region", awsAnswer(400, "UnsupportedOperationException", privateDenial), skipped},
		{"no subscription", awsAnswer(403, "SubscriptionRequiredException", ""), skipped},
		{"member account", awsAnswer(400, "OrganizationAccessDeniedException", ""), skipped},
		{"rejected parameter", awsAnswer(400, "ValidationException", ""), skipped},
		{"unknown rejection", awsAnswer(400, "SomethingNewException", ""), skipped},
		{"disabled operation", awsAnswer(400, "AccessDeniedException", "ListExamples operation is currently disabled."), skipped},
		{"another disabled operation", awsAnswer(400, "AccessDeniedException", "GetOther operation is currently disabled."), fatal},
		{"IAM denial", awsAnswer(400, "AccessDeniedException", privateDenial), fatal},
		{"EC2 denial", awsAnswer(403, "UnauthorizedOperation", ""), fatal},
		{"Query API denial", awsAnswer(403, "AuthorizationError", ""), fatal},
		{"unnamed denial", awsAnswer(403, "SomethingNewException", ""), fatal},
		{"KMS denial", awsAnswer(400, "KMSAccessDeniedException", ""), fatal},
		{"throttled", awsAnswer(400, "ThrottlingException", ""), fatal},
		{"throttled by status", awsAnswer(429, "SomethingNewException", ""), fatal},
		{"S3 throttling", awsAnswer(400, "SlowDown", ""), fatal},
		{"table throttling", awsAnswer(400, "ProvisionedThroughputExceededException", ""), fatal},
		{"operation timeout", awsAnswer(400, "OperationTimeoutException", ""), fatal},
		{"request timeout", awsAnswer(400, "RequestTimeout", ""), fatal},
		{"expired request", awsAnswer(400, "RequestExpired", ""), fatal},
		{"expired token", awsAnswer(400, "ExpiredTokenException", ""), fatal},
		{"bad signature", awsAnswer(400, "InvalidSignatureException", ""), fatal},
		{"unknown client", awsAnswer(400, "UnrecognizedClientException", ""), fatal},
		{"clock", awsAnswer(400, "RequestTimeTooSkewed", ""), fatal},
		{"server fault", awsAnswer(500, "SomethingNewException", ""), fatal},
		{"no response", &smithy.GenericAPIError{Code: "SomethingNewException"}, fatal},
		{"canceled", context.Canceled, fatal},
		{"connection", errors.New("dial tcp: i/o timeout"), fatal},
	} {
		logs.Reset()
		err := (&AWSService{}).skipOptional("test resources", tc.err, "aws_example")
		got := absent
		if err != nil {
			got = fatal
		} else if logs.Len() != 0 {
			got = skipped
		}
		if got != tc.want || err != nil && !errors.Is(err, tc.err) {
			t.Errorf("%s: %s, %v; want %s", tc.name, got, err, tc.want)
		}
		if strings.Contains(logs.String(), "private") ||
			got == skipped && !strings.Contains(logs.String(), "Skipping test resources: AWS rejected ListExamples with ") {
			t.Errorf("%s: log = %q", tc.name, logs.String())
		}
		// Selecting the type makes every answer except absence an error.
		selected := &AWSService{}
		selected.Filter = []terraformutils.ResourceFilter{{ServiceName: "example", FieldPath: "id", AcceptableValues: []string{"x"}}}
		if err := selected.skipOptional("test resources", tc.err, "aws_example"); (err == nil) != (tc.want == absent) {
			t.Errorf("%s: selected type returned %v", tc.name, err)
		}
		if err := selected.skipOptional("test resources", tc.err, "aws_other"); (err == nil) != (tc.want != fatal) {
			t.Errorf("%s: another selected type returned %v", tc.name, err)
		}
	}
	err := importreport.ProviderFailure("resource discovery",
		(&AWSService{}).skipOptional("test resources", awsAnswer(400, "AccessDeniedException", privateDenial)))
	if strings.Contains(err.Error(), "private") || !strings.Contains(err.Error(), "AWS denied access to test resources") {
		t.Errorf("reported denial = %q", err)
	}
}

func TestSkipOptionalStopsWhenCredentialsCannotRefresh(t *testing.T) {
	for _, code := range []string{"ExpiredTokenException", "InvalidIdentityToken", "ValidationError", "InvalidGrantException", "ResourceNotFoundException"} {
		refresh := fmt.Errorf("get identity: get credentials: %w", awsAnswer(400, code, "private response"))
		err := &smithy.OperationError{ServiceID: "Glue", OperationName: "GetClassifiers", Err: refresh}
		if got := (&AWSService{}).skipOptional("test resources", err); !errors.Is(got, err) {
			t.Errorf("%s: skipped a failed refresh: %v", code, got)
		}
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
				return g.getOptionalAppRunnerResources(appRunnerOptionalResourceLoader{name: "x", load: f})
			}
		},
		"appsync": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &AppSyncGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.loadOptionalResources([]appSyncOptionalResourceLoader{{name: "x", load: f}})
			}
		},
		"athena": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &AthenaGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.loadOptionalResources([]athenaOptionalResourceLoader{{name: "x", load: f}})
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
				return g.getOptionalChimeResources(chimeOptionalResourceLoader{name: "x", load: f})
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
				return g.loadOptionalResources([]configOptionalResourceLoader{{name: "x", load: f}})
			}
		},
		"connect": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &ConnectGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.getOptionalConnectResources(connectOptionalResourceLoader{name: "x", load: f})
			}
		},
		"docdb": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &DocDBGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.loadOptionalResources([]docDBOptionalResourceLoader{{name: "x", load: f}})
			}
		},
		"ecr": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &EcrGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.getOptionalRegistryResources(ecrOptionalResourceLoader{name: "x", load: f})
			}
		},
		"globalaccelerator": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &GlobalAcceleratorGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.loadOptionalResources([]globalAcceleratorOptionalResourceLoader{{name: "x", load: f}})
			}
		},
		"glue": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &GlueGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.loadOptionalResources([]glueOptionalResourceLoader{{name: "x", load: f}})
			}
		},
		"kinesis": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &KinesisGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.loadOptionalResources([]kinesisOptionalResourceLoader{{name: "x", load: f}})
			}
		},
		"lakeformation": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &LakeFormationGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.loadOptionalResources([]lakeFormationOptionalResourceLoader{{name: "x", load: f}})
			}
		},
		"notifications": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &NotificationsGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.getOptionalNotificationsResources(notificationsOptionalResourceLoader{name: "x", load: f})
			}
		},
		"ssm": func(s AWSService) (*AWSService, func(func() error) error) {
			g := &SsmGenerator{AWSService: s}
			return &g.AWSService, func(f func() error) error {
				return g.loadOptionalResources([]ssmOptionalResourceLoader{{name: "x", load: f}})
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
		if err := g.skipOrganizationSettings(denied, 0); (err != nil) != fails {
			t.Errorf("filter %q: error = %v", filter, err)
		}
	}
}

const discoveryIdentity = `<GetCallerIdentityResponse><GetCallerIdentityResult><Account>123456789012</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`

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
		if err := (&AWSService{}).skipOptional("test resources", tc.err); (err == nil) != tc.skip {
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
			if tc.scan == "ListUploads" && failFirst {
				if err == nil {
					t.Error("uploads are read only when selected, so a rejection must fail")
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

// discoveryAnswers serves one service. The operation is the last part of
// X-Amz-Target, or the path for REST services. An empty answer is an empty list.
func discoveryAnswers(answer func(operation, request string) (int, string)) AWSService {
	service := discoveryService(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, discoveryIdentity)
		}
		var body []byte
		if r.Body != nil {
			body, _ = io.ReadAll(r.Body)
		}
		operation := arnLastSegment(r.Header.Get("X-Amz-Target"), ".")
		if operation == "" {
			operation = r.URL.Path
		}
		status, text := answer(operation, r.URL.RawQuery+string(body))
		xml := strings.HasPrefix(r.URL.Path, "/v20180820/")
		if text == "" {
			text = "{}"
			if xml {
				text = "<Result/>"
			}
		}
		resp, err := discoveryXML(status, text)
		if !xml {
			resp.Header.Set("Content-Type", "application/x-amz-json-1.1")
		}
		return resp, err
	})
	service.Args = map[string]interface{}{"region": "us-east-1"}
	return service
}

// Error bodies are from recordings in aws/aws-emulator-evaluation-suite.
func TestS3ControlWithoutAccessGrants(t *testing.T) {
	const noInstance = `<ErrorResponse><Error><Code>AccessGrantsInstanceNotExistsError</Code><Message>Access Grants Instance does not exist</Message></Error></ErrorResponse>`
	const noPolicy = `<ErrorResponse><Error><Code>AccessGrantsInstanceResourcePolicyNotExists</Code></Error></ErrorResponse>`
	const instance = `<ListAccessGrantsInstancesResult><AccessGrantsInstancesList><AccessGrantsInstance><AccessGrantsInstanceId>default</AccessGrantsInstanceId>` +
		`<AccessGrantsInstanceArn>arn:aws:s3:us-east-1:123456789012:access-grants/default</AccessGrantsInstanceArn></AccessGrantsInstance></AccessGrantsInstancesList></ListAccessGrantsInstancesResult>`
	for _, exists := range []bool{false, true} {
		g := &S3ControlGenerator{AWSService: discoveryAnswers(func(operation, _ string) (int, string) {
			switch {
			case strings.HasSuffix(operation, "/accessgrantsinstances") && exists:
				return 200, instance
			case strings.HasSuffix(operation, "/accessgrantsinstance/resourcepolicy") && exists:
				return 404, noPolicy
			case strings.Contains(operation, "/accessgrantsinstance/") && !exists:
				return 404, noInstance
			}
			return 200, ""
		})}
		want := 0 // An empty effective block does not establish account ownership.
		if exists {
			want = 1
		}
		if err := g.InitResources(); err != nil || len(g.Resources) != want {
			t.Errorf("instance %t: resources = %d, error = %v", exists, len(g.Resources), err)
		}
	}
}

func TestGlueOptionalAnswers(t *testing.T) {
	const denied = `{"__type":"AccessDeniedException","Message":"User: arn:aws:iam::123456789012:user/private is not authorized to perform: glue:GetDevEndpoints"}`
	const unsupportedTable = `{"__type":"InvalidInputException","Message":"Request Validation Failed: Unsupported Table type (Service: glue; Status Code: 400; Error Code: InvalidInputException; Request ID: 000068f5-23c7-5f62-c9c4-b6e97f44317f; Proxy: null)"}`
	for _, tc := range []struct {
		name, operation, answer, filter string
		fails                           bool
	}{
		{"plain table", "GetTableOptimizer", unsupportedTable, "", false},
		{"plain table, optimizers selected", "GetTableOptimizer", unsupportedTable, "glue_catalog_table_optimizer", false},
		{"dev endpoints disabled", "GetDevEndpoints", `{"__type":"AccessDeniedException","Message":"GetDevEndpoints operation is currently disabled."}`, "", false},
		{"dev endpoints disabled, selected", "GetDevEndpoints", `{"__type":"AccessDeniedException","Message":"GetDevEndpoints operation is currently disabled."}`, "glue_dev_endpoint", true},
		{"dev endpoints denied", "GetDevEndpoints", denied, "", true},
		{"resource link", "GetPartitionIndexes", `{"__type":"InvalidInputException","Message":"private"}`, "", false},
		{"resource link, indexes selected", "GetPartitionIndexes", `{"__type":"InvalidInputException","Message":"private"}`, "glue_partition_index", true},
	} {
		g := &GlueGenerator{AWSService: discoveryAnswers(func(operation, _ string) (int, string) {
			switch operation {
			case tc.operation:
				return 400, tc.answer
			case "GetDatabases":
				return 200, `{"DatabaseList":[{"Name":"db"}]}`
			case "GetTables":
				return 200, `{"TableList":[{"Name":"one"},{"Name":"two"}]}`
			}
			return 200, ""
		})}
		if tc.filter != "" {
			g.Filter = []terraformutils.ResourceFilter{{ServiceName: tc.filter, FieldPath: "id", AcceptableValues: []string{"x"}}}
		}
		err := g.InitResources()
		tables := 0
		for _, resource := range g.Resources {
			if resource.InstanceInfo.Type == "aws_glue_catalog_table" {
				tables++
			}
		}
		if (err != nil) != tc.fails || !tc.fails && tables != 2 {
			t.Errorf("%s: %d tables, error = %v, want failure %t", tc.name, tables, err, tc.fails)
		}
	}
}

// One rejected object or type must not stop or hide the others.
func TestRejectedObjectsDoNotHideOthers(t *testing.T) {
	const rejected = `{"__type":"InvalidRequestException","message":"private"}`
	for _, tc := range []struct {
		name  string
		build func(AWSService) terraformutils.ServiceGenerator
		// answer returns ok false to reject the request.
		answer func(operation, request string) (string, bool)
		want   []string
	}{
		{"Connect storage type", func(s AWSService) terraformutils.ServiceGenerator { return &ConnectGenerator{AWSService: s} },
			func(operation, request string) (string, bool) {
				switch {
				case operation == "/instance":
					return `{"InstanceSummaryList":[{"Id":"one","InstanceAlias":"one","InstanceStatus":"ACTIVE"}]}`, true
				case strings.HasSuffix(operation, "/storage-configs"):
					return `{"StorageConfigs":[{"AssociationId":"a","StorageType":"S3","S3Config":{"BucketName":"b","BucketPrefix":"p"}}]}`, strings.Contains(request, "CALL_RECORDINGS")
				}
				return "", true
			}, []string{"aws_connect_instance_storage_config"}},
		{"Connect traffic distribution group", func(s AWSService) terraformutils.ServiceGenerator { return &ConnectGenerator{AWSService: s} },
			func(operation, request string) (string, bool) {
				switch operation {
				case "/instance":
					return `{"InstanceSummaryList":[{"Id":"one","InstanceAlias":"one","InstanceStatus":"ACTIVE"}]}`, true
				case "/traffic-distribution-groups":
					return `{"TrafficDistributionGroupSummaryList":[{"Id":"g","Arn":"arn:aws:connect:us-east-1:123456789012:traffic-distribution-group/g","Status":"ACTIVE"}]}`, true
				case "/phone-number/list":
					return "", !strings.Contains(request, "traffic-distribution-group/g")
				}
				return "", true
			}, nil},
		{"Athena Spark workgroup and capacity", func(s AWSService) terraformutils.ServiceGenerator { return &AthenaGenerator{AWSService: s} },
			func(operation, _ string) (string, bool) {
				switch operation {
				case "/workgroups":
					return `{"WorkGroups":[{"Name":"spark","State":"ENABLED"},{"Name":"sql","State":"ENABLED"}]}`, true
				case "/workgroups/sql/prepared-statements":
					return `{"PreparedStatements":[{"StatementName":"s"}]}`, true
				case "/workgroups/spark/prepared-statements", "/capacity-reservations":
					return "", false
				}
				return "", true
			}, []string{"aws_athena_prepared_statement", "aws_athena_workgroup", "aws_athena_workgroup"}},
		{"SSM operating system", func(s AWSService) terraformutils.ServiceGenerator { return &SsmGenerator{AWSService: s} },
			func(operation, request string) (string, bool) {
				if operation == "GetDefaultPatchBaseline" {
					return `{"BaselineId":"pb-1","OperatingSystem":"UBUNTU"}`, strings.Contains(request, "UBUNTU")
				}
				return "", true
			}, []string{"aws_ssm_default_patch_baseline"}},
		{"ECR repository policy", func(s AWSService) terraformutils.ServiceGenerator { return &EcrGenerator{AWSService: s} },
			func(operation, request string) (string, bool) {
				switch operation {
				case "DescribeRepositories":
					return `{"repositories":[{"repositoryName":"one","registryId":"1"},{"repositoryName":"two","registryId":"1"}]}`, true
				case "GetRepositoryPolicy":
					return `{"policyText":"{}"}`, strings.Contains(request, "two")
				}
				return "", true
			}, []string{"aws_ecr_repository", "aws_ecr_repository", "aws_ecr_repository_policy"}},
	} {
		rejections := 0
		g := tc.build(discoveryAnswers(func(operation, request string) (int, string) {
			answer, ok := tc.answer(operation, request)
			if !ok {
				rejections++
				return 400, rejected
			}
			return 200, answer
		}))
		err := g.InitResources()
		var got []string
		for _, resource := range g.GetResources() {
			if tc.want != nil && resource.InstanceInfo.Type != "aws_connect_instance" {
				got = append(got, resource.InstanceInfo.Type)
			}
		}
		slices.Sort(got)
		if err != nil || rejections == 0 || !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v after %d rejections, error = %v; want %v", tc.name, got, rejections, err, tc.want)
		}
	}
}

// Children cannot be found without their parent, so selecting a child makes a
// rejected parent list an error.
func TestSelectedChildNeedsItsParent(t *testing.T) {
	for _, tc := range []struct {
		parent, child string
		build         func(AWSService) terraformutils.ServiceGenerator
	}{
		{"/workgroups", "athena_prepared_statement", func(s AWSService) terraformutils.ServiceGenerator { return &AthenaGenerator{AWSService: s} }},
		{"/workgroups", "athena_named_query", func(s AWSService) terraformutils.ServiceGenerator { return &AthenaGenerator{AWSService: s} }},
		{"/accessgrantsinstances", "s3control_access_grants_instance_resource_policy", func(s AWSService) terraformutils.ServiceGenerator { return &S3ControlGenerator{AWSService: s} }},
		{"/prod/multiplexes", "medialive_multiplex_program", func(s AWSService) terraformutils.ServiceGenerator { return &MediaLiveGenerator{AWSService: s} }},
		{"DescribeMaintenanceWindows", "ssm_maintenance_window_task", func(s AWSService) terraformutils.ServiceGenerator { return &SsmGenerator{AWSService: s} }},
	} {
		for _, selected := range []bool{false, true} {
			service := discoveryAnswers(func(operation, _ string) (int, string) {
				switch {
				case !strings.HasSuffix(operation, tc.parent):
					return 200, ""
				case strings.HasPrefix(operation, "/v20180820/"):
					return 400, "<ErrorResponse><Error><Code>InvalidRequest</Code></Error></ErrorResponse>"
				default:
					return 400, `{"__type":"InvalidRequestException"}`
				}
			})
			if selected {
				service.Filter = []terraformutils.ResourceFilter{{ServiceName: tc.child, FieldPath: "id", AcceptableValues: []string{"x"}}}
			}
			if err := tc.build(service).InitResources(); (err != nil) != selected {
				t.Errorf("%s rejected, %s selected %t: error = %v", tc.parent, tc.child, selected, err)
			}
		}
	}
}
