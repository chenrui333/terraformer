// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"bytes"
	"errors"
	"io"
	"log"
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
		{"rejected parameter", &smithy.GenericAPIError{Code: "ValidationException", Fault: smithy.FaultClient}, true},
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
	for name, run := range map[string]func(func() error) error{
		"app_runner": func(f func() error) error {
			return (&AppRunnerGenerator{}).getOptionalAppRunnerResources(appRunnerOptionalResourceLoader{"x", f})
		},
		"appsync": func(f func() error) error {
			return (&AppSyncGenerator{}).loadOptionalResources([]appSyncOptionalResourceLoader{{"x", f}})
		},
		"athena": func(f func() error) error {
			return (&AthenaGenerator{}).loadOptionalResources([]athenaOptionalResourceLoader{{"x", f}})
		},
		"backup": func(f func() error) error {
			return (&BackupGenerator{}).loadOptionalResources([]backupOptionalResourceLoader{{name: "x", load: f}})
		},
		"chime": func(f func() error) error {
			return (&ChimeGenerator{}).getOptionalChimeResources(chimeOptionalResourceLoader{"x", f})
		},
		"cognito": func(f func() error) error {
			return (&CognitoGenerator{}).loadOptionalResources([]cognitoOptionalResourceLoader{{name: "x", load: f}})
		},
		"config": func(f func() error) error {
			return (&ConfigGenerator{}).loadOptionalResources([]configOptionalResourceLoader{{"x", f}})
		},
		"connect": func(f func() error) error {
			return (&ConnectGenerator{}).getOptionalConnectResources(connectOptionalResourceLoader{"x", f})
		},
		"docdb": func(f func() error) error {
			return (&DocDBGenerator{}).loadOptionalResources([]docDBOptionalResourceLoader{{"x", f}})
		},
		"ecr": func(f func() error) error {
			return (&EcrGenerator{}).getOptionalRegistryResources(ecrOptionalResourceLoader{"x", f})
		},
		"globalaccelerator": func(f func() error) error {
			return (&GlobalAcceleratorGenerator{}).loadOptionalResources([]globalAcceleratorOptionalResourceLoader{{"x", f}})
		},
		"glue": func(f func() error) error {
			return (&GlueGenerator{}).loadOptionalResources([]glueOptionalResourceLoader{{"x", f}})
		},
		"kinesis": func(f func() error) error {
			return (&KinesisGenerator{}).loadOptionalResources([]kinesisOptionalResourceLoader{{"x", f}})
		},
		"lakeformation": func(f func() error) error {
			return (&LakeFormationGenerator{}).loadOptionalResources([]lakeFormationOptionalResourceLoader{{"x", f}})
		},
		"notifications": func(f func() error) error {
			return (&NotificationsGenerator{}).getOptionalNotificationsResources(notificationsOptionalResourceLoader{"x", f})
		},
		"ssm": func(f func() error) error {
			return (&SsmGenerator{}).loadOptionalResources([]ssmOptionalResourceLoader{{"x", f}})
		},
	} {
		if err := run(func() error { return denied }); !errors.Is(err, denied) {
			t.Errorf("%s: denial returned %v", name, err)
		}
		if err := run(func() error { return unsupported }); err != nil {
			t.Errorf("%s: unsupported feature returned %v", name, err)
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
	for filter, fails := range map[string]bool{"": false, "securityhub_insight": false, "securityhub_organization_admin_account": true} {
		g := &SecurityhubGenerator{}
		if filter != "" {
			g.Filter = []terraformutils.ResourceFilter{{ServiceName: filter, FieldPath: "id", AcceptableValues: []string{"x"}}}
		}
		if err := g.skipOrganizationSettings(denied); (err != nil) != fails {
			t.Errorf("filter %q: error = %v", filter, err)
		}
	}
}
