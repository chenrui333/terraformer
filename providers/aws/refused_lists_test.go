// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	"github.com/aws/aws-sdk-go-v2/service/guardduty"
	"github.com/aws/aws-sdk-go-v2/service/securityhub"
	"github.com/aws/aws-sdk-go-v2/service/vpclattice"
	"github.com/aws/smithy-go"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// refusals answers requests by "path?token". A code in front of a body makes
// it an error.
func refusals(t *testing.T, answers map[string]string) (AWSService, aws.Config, *importreport.Skips) {
	t.Helper()
	service := discoveryService(func(r *http.Request) (*http.Response, error) {
		key := r.URL.Path + "?" + r.URL.Query().Get("nextToken") + r.URL.Query().Get("NextToken")
		if target := r.Header.Get("X-Amz-Target"); target != "" {
			key = target[strings.LastIndexByte(target, '.')+1:]
		}
		answer, ok := answers[key]
		if !ok {
			t.Errorf("unexpected request %q", key)
		}
		response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}}
		if code, body, refused := strings.Cut(answer, "{"); refused && code != "" {
			response.StatusCode = http.StatusBadRequest
			response.Header.Set("X-Amzn-ErrorType", code)
			answer = `{"__type":"` + code + `",` + body
		}
		response.Body = io.NopCloser(strings.NewReader(answer))
		return response, nil
	})
	config, err := service.generateConfig()
	if err != nil {
		t.Fatal(err)
	}
	skips := &importreport.Skips{}
	service.CollectSkips(skips)
	return service, config, skips
}

// The first request of a list may be refused, and is reported. A later refusal
// means that the list is incomplete.
func TestRefusedListsAreReported(t *testing.T) {
	const (
		members    = `BadRequestException{"message":"only the administrator account can list members"}`
		admins     = `BadRequestException{"message":"the organization management account must do this"}`
		plans      = `BadRequestException{"message":"malware protection is not supported"}`
		invalid    = `ValidationException{"message":"not supported for this resource"}`
		unknown    = `ValidationException{"message":"unknown operation","reason":"unknownOperation"}`
		denied     = `AccessDeniedException{"message":"not authorized to perform this action"}`
		hub        = `InvalidAccessException{"Message":"Account is not subscribed to AWS Security Hub"}`
		noDaemons  = `UnsupportedFeatureException{"message":"not in this region"}`
		network    = "sn-1"
		networkARN = "arn:aws:vpc-lattice:us-east-1:123456789012:servicenetwork/sn-1"
	)
	guardDuty := func(load func(*GuardDutyGenerator, *guarddutySDKReader) error) func(AWSService, aws.Config) error {
		return func(service AWSService, config aws.Config) error {
			return load(&GuardDutyGenerator{AWSService: service}, (*guarddutySDKReader)(guardduty.NewFromConfig(config)))
		}
	}
	lattice := func(load func(*VPCLatticeGenerator, *vpclattice.Client) error) func(AWSService, aws.Config) error {
		return func(service AWSService, config aws.Config) error {
			return load(&VPCLatticeGenerator{AWSService: service}, vpclattice.NewFromConfig(config))
		}
	}
	securityHub := func(service AWSService, config aws.Config) error {
		g := &SecurityhubGenerator{AWSService: service}
		return g.addMembers((*securityhubSDKReader)(securityhub.NewFromConfig(config)), "123456789012")
	}
	loadMembers := guardDuty(func(g *GuardDutyGenerator, svc *guarddutySDKReader) error { return g.loadMembers(svc, "d") })
	loadAdmins := guardDuty((*GuardDutyGenerator).loadOrganizationAdminAccounts)
	loadPlans := guardDuty((*GuardDutyGenerator).loadMalwareProtectionPlans)
	loadLogs := lattice(func(g *VPCLatticeGenerator, svc *vpclattice.Client) error {
		return g.loadVPCLatticeAccessLogSubscriptions(svc, network)
	})
	loadAuth := lattice(func(g *VPCLatticeGenerator, svc *vpclattice.Client) error {
		return g.loadVPCLatticeAuthPolicy(svc, network)
	})
	loadPolicy := lattice(func(g *VPCLatticeGenerator, svc *vpclattice.Client) error {
		return g.loadVPCLatticeResourcePolicy(svc, networkARN)
	})
	loadSettings := guardDuty(func(g *GuardDutyGenerator, svc *guarddutySDKReader) error {
		return g.loadOrganizationConfiguration(svc, "d")
	})
	loadDaemons := func(service AWSService, config aws.Config) error {
		g := &EcsGenerator{AWSService: service}
		return g.addECSDaemons((*ecsSDKReader)(ecs.NewFromConfig(config)), ecsClusterReference{arn: "arn:aws:ecs:us-east-1:123456789012:cluster/c", name: "c"}, nil)
	}
	for _, tc := range []struct {
		name    string
		load    func(AWSService, aws.Config) error
		answers map[string]string
		reason  importreport.Reason // empty if the import must fail
		skipped string
	}{
		{"members", loadMembers, map[string]string{"/detector/d/member?": members}, importreport.ReasonUnavailable, "aws_guardduty_member"},
		{"later members", loadMembers, map[string]string{"/detector/d/member?": `{"members":[],"nextToken":"2"}`, "/detector/d/member?2": members}, "", ""},
		{"administrators", loadAdmins, map[string]string{"/admin?": admins}, importreport.ReasonUnavailable, "aws_guardduty_organization_admin_account"},
		{"later administrators", loadAdmins, map[string]string{"/admin?": `{"adminAccounts":[],"nextToken":"2"}`, "/admin?2": admins}, "", ""},
		{"listed plan", loadPlans, map[string]string{"/malware-protection-plan?": `{"malwareProtectionPlans":[{"malwareProtectionPlanId":"p"}]}`, "/malware-protection-plan/p?": plans}, "", ""},
		{"Security Hub members", securityHub, map[string]string{"/members?": hub}, importreport.ReasonUnavailable, "aws_securityhub_member"},
		{"later Security Hub members", securityHub, map[string]string{"/members?": `{"Members":[{"AccountId":"210987654321"}],"NextToken":"2"}`, "/members?2": hub}, "", ""},
		{"access logs", loadLogs, map[string]string{"/accesslogsubscriptions?": invalid}, importreport.ReasonIncompleteDiscovery, "aws_vpclattice_access_log_subscription"},
		{"later access logs", loadLogs, map[string]string{"/accesslogsubscriptions?": `{"items":[],"nextToken":"2"}`, "/accesslogsubscriptions?2": invalid}, "", ""},
		{"auth policy of an unknown operation", loadAuth, map[string]string{"/authpolicy/sn-1?": unknown}, importreport.ReasonUnavailable, "aws_vpclattice_auth_policy"},
		{"resource policy of an unknown operation", loadPolicy, map[string]string{"/resourcepolicy/" + networkARN + "?": unknown}, importreport.ReasonUnavailable, "aws_vpclattice_resource_policy"},
		{"denied auth policy", loadAuth, map[string]string{"/authpolicy/sn-1?": denied}, "", ""},
		{"denied resource policy", loadPolicy, map[string]string{"/resourcepolicy/" + networkARN + "?": denied}, "", ""},
		{"organization settings", loadSettings, map[string]string{"/detector/d/admin?": admins}, importreport.ReasonUnavailable, "aws_guardduty_organization_configuration"},
		{"denied organization settings", loadSettings, map[string]string{"/detector/d/admin?": denied}, "", ""},
		{"daemons", loadDaemons, map[string]string{"ListDaemons": noDaemons}, importreport.ReasonUnavailable, "aws_ecs_daemon"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, config, skips := refusals(t, tc.answers)
			err := tc.load(service, config)
			var want []importreport.Skip
			if tc.reason != "" {
				want = []importreport.Skip{{Reason: tc.reason, Type: tc.skipped, Lists: 1}}
			}
			if (err != nil) != (want == nil) || !slices.Equal(skips.All(), want) {
				t.Errorf("got %v and skips %v, want %v", err, skips.All(), want)
			}
		})
	}
}

// The API reference does not say how VPC Lattice answers for an object without
// a policy, so an answer that may mean that must not mark the import incomplete.
func TestVPCLatticeObjectWithoutPolicy(t *testing.T) {
	for _, answer := range []string{
		`{}`,
		`ResourceNotFoundException{"message":"no policy"}`,
		`ValidationException{"message":"no policy","reason":"other"}`,
	} {
		service, config, skips := refusals(t, map[string]string{"/authpolicy/sn-1?": answer, "/resourcepolicy/arn?": answer})
		g := &VPCLatticeGenerator{AWSService: service}
		svc := vpclattice.NewFromConfig(config)
		if err := errors.Join(g.loadVPCLatticeAuthPolicy(svc, "sn-1"), g.loadVPCLatticeResourcePolicy(svc, "arn")); err != nil || len(skips.All()) != 0 || len(g.Resources) != 0 {
			t.Errorf("%s: got %d resources, skips %v and %v, want nothing", answer, len(g.Resources), skips.All(), err)
		}
	}
}

func TestMalwareProtectionPlansOfRegionWithoutThem(t *testing.T) {
	refused := map[string]string{
		"/admin?":                   `{}`,
		"/malware-protection-plan?": `BadRequestException{"message":"malware protection is not supported"}`,
		"/detector?":                `{"detectorIds":[]}`,
	}
	service, _, skips := refusals(t, refused)
	g := &GuardDutyGenerator{AWSService: service}
	want := []importreport.Skip{{Reason: importreport.ReasonUnavailable, Type: "aws_guardduty_malware_protection_plan", Lists: 1}}
	if err := g.InitResources(); err != nil || !slices.Equal(skips.All(), want) {
		t.Errorf("got %v and skips %v, want %v", err, skips.All(), want)
	}
}

func TestDisabledSecurityHubIsReported(t *testing.T) {
	service := discoveryService(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/standards/get" {
			response, err := discoveryXML(http.StatusUnauthorized, `{"Message":"Account 123456789012 is not subscribed to AWS Security Hub"}`)
			response.Header.Set("X-Amzn-ErrorType", "InvalidAccessException")
			return response, err
		}
		return discoveryXML(http.StatusOK, `<GetCallerIdentityResponse><GetCallerIdentityResult><Account>123456789012</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`)
	})
	var skips importreport.Skips
	g := &SecurityhubGenerator{AWSService: service}
	g.CollectSkips(&skips)
	want := []importreport.Skip{{Reason: importreport.ReasonUnavailable, Type: "aws_securityhub_account", Lists: 1}}
	if err := g.InitResources(); err != nil || !slices.Equal(skips.All(), want) {
		t.Errorf("got skips %v and %v, want %v", skips.All(), err, want)
	}
}

func TestUnknownDynamoDBOperationIsReported(t *testing.T) {
	service := discoveryService(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("X-Amz-Target") == "" {
			return discoveryXML(http.StatusOK, `<GetCallerIdentityResponse><GetCallerIdentityResult><Account>123456789012</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`)
		}
		status, body := http.StatusOK, `{}`
		if strings.HasSuffix(r.Header.Get("X-Amz-Target"), ".ListGlobalTables") {
			status, body = http.StatusBadRequest, `{"__type":"com.amazon.coral.service#UnknownOperationException"}`
		}
		response, err := discoveryXML(status, body)
		response.Header.Set("Content-Type", "application/x-amz-json-1.0")
		return response, err
	})
	var skips importreport.Skips
	g := &DynamoDbGenerator{AWSService: service}
	g.CollectSkips(&skips)
	want := []importreport.Skip{{Reason: importreport.ReasonUnavailable, Type: "aws_dynamodb_global_table", Lists: 1}}
	if err := g.InitResources(); err != nil || !slices.Equal(skips.All(), want) {
		t.Errorf("got %v and skips %v, want %v", err, skips.All(), want)
	}
}

func TestOptionalPageIsReported(t *testing.T) {
	unavailable := &smithy.GenericAPIError{Code: "InvalidAction"}
	var skips importreport.Skips
	var g RDSGenerator
	g.CollectSkips(&skips)
	if err := g.optionalPageError(unavailable, false, "aws_rds_cluster_endpoint"); err == nil || len(skips.All()) != 0 {
		t.Errorf("later page: got %v and skips %v, want an error", err, skips.All())
	}
	want := []importreport.Skip{{Reason: importreport.ReasonUnavailable, Type: "aws_rds_cluster_endpoint", Lists: 1}}
	if err := g.optionalPageError(unavailable, true, "aws_rds_cluster_endpoint"); err != nil || !slices.Equal(skips.All(), want) {
		t.Errorf("first page: got %v and skips %v, want %v", err, skips.All(), want)
	}
	if err := g.ParseFilters([]string{"rds_cluster_endpoint=one"}); err != nil {
		t.Fatal(err)
	}
	if err := g.optionalPageError(unavailable, true, "aws_rds_cluster_endpoint"); err == nil {
		t.Error("ignored an unavailable type that a filter selects")
	}
}
