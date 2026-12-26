// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

// Each list must send the token it received, reject one it has already seen,
// and report a failure after the first page instead of returning that page.
func TestDiscoveryReadsEveryPage(t *testing.T) {
	const (
		stackSet = `<Summaries><member><StackSetId>set:1</StackSetId><StackSetName>set</StackSetName></member></Summaries>`
		roots    = `{"Roots":[{"Id":"r-root"}]}`
	)
	identity := func(kind string) string {
		return `<Identities><member>` + kind + `.%s</member></Identities>`
	}
	type discovery interface {
		InitResources() error
		GetResources() []terraformutils.Resource
	}
	budgets := func(s AWSService) discovery { return &BudgetsGenerator{AWSService: s} }
	stacks := func(s AWSService) discovery { return &CloudFormationGenerator{AWSService: s} }
	dx := func(s AWSService) discovery { return &DirectConnectGenerator{AWSService: s} }
	emr := func(s AWSService) discovery { return &EmrGenerator{AWSService: s} }
	eni := func(s AWSService) discovery { return &EniGenerator{AWSService: s} }
	iot := func(s AWSService) discovery { return &IotGenerator{AWSService: s} }
	organization := func(s AWSService) discovery { return &OrganizationGenerator{AWSService: s} }
	ses := func(s AWSService) discovery { return &SesGenerator{AWSService: s} }
	swf := func(s AWSService) discovery { return &SWFGenerator{AWSService: s} }
	workspaces := func(s AWSService) discovery { return &WorkspacesGenerator{AWSService: s} }

	// A page holds one object with the ID in place of %s. Services name the
	// continuation token differently.
	for _, tc := range []struct {
		service                      func(AWSService) discovery
		operation, kind, page, token string
		others                       map[string]string
	}{
		{budgets, "DescribeBudgets", "aws_budgets_budget", `"Budgets":[{"BudgetName":"%s"}]`, "NextToken", nil},
		{stacks, "ListStacks", "aws_cloudformation_stack", `<StackSummaries><member><StackId>%[1]s</StackId><StackName>%[1]s</StackName></member></StackSummaries>`, "NextToken", nil},
		{stacks, "ListStackSets", "aws_cloudformation_stack_set", `<Summaries><member><StackSetId>%[1]s</StackSetId><StackSetName>%[1]s</StackSetName></member></Summaries>`, "NextToken", nil},
		{stacks, "ListStackInstances", "aws_cloudformation_stack_set_instance", `<Summaries><member><StackSetId>set:1</StackSetId><Account>%s</Account><Region>us-east-1</Region></member></Summaries>`, "NextToken", map[string]string{"ListStackSets": stackSet}},
		{dx, "DescribeConnections", "aws_dx_connection", `"connections":[{"connectionId":"%s"}]`, "nextToken", nil},
		{dx, "DescribeDirectConnectGateways", "aws_dx_gateway", `"directConnectGateways":[{"directConnectGatewayId":"%s"}]`, "nextToken", nil},
		{dx, "DescribeLags", "aws_dx_lag", `"lags":[{"lagId":"%s"}]`, "nextToken", nil},
		{dx, "DescribeVirtualInterfaces", "aws_dx_private_virtual_interface", `"virtualInterfaces":[{"virtualInterfaceId":"%s","virtualInterfaceType":"private"}]`, "nextToken", nil},
		{dx, "DescribeDirectConnectGatewayAssociations", "aws_dx_gateway_association", `"directConnectGatewayAssociations":[{"directConnectGatewayId":"gw","associationId":"a","associatedGateway":{"id":"%s"}}]`, "nextToken", map[string]string{"DescribeDirectConnectGateways": `{"directConnectGateways":[{"directConnectGatewayId":"gw"}]}`}},
		{emr, "ListClusters", "aws_emr_cluster", `"Clusters":[{"Id":"%[1]s","Name":"%[1]s"}]`, "Marker", nil},
		{emr, "ListSecurityConfigurations", "aws_emr_security_configuration", `"SecurityConfigurations":[{"Name":"%s"}]`, "Marker", nil},
		{eni, "DescribeNetworkInterfaces", "aws_network_interface", `<networkInterfaceSet><item><networkInterfaceId>%s</networkInterfaceId></item></networkInterfaceSet>`, "nextToken", nil},
		{iot, "/thing-types", "aws_iot_thing_type", `"thingTypes":[{"thingTypeName":"%s"}]`, "nextToken", nil},
		{iot, "/things", "aws_iot_thing", `"things":[{"thingName":"%s"}]`, "nextToken", nil},
		{iot, "/rules", "aws_iot_topic_rule", `"rules":[{"ruleName":"%s"}]`, "nextToken", nil},
		{iot, "/role-aliases", "aws_iot_role_alias", `"roleAliases":["%s"]`, "nextMarker", nil},
		{organization, "ListAccountsForParent", "aws_organizations_account", `"Accounts":[{"Id":"%[1]s","Name":"%[1]s"}]`, "NextToken", map[string]string{"ListRoots": roots}},
		{organization, "ListPolicies", "aws_organizations_policy", `"Policies":[{"Id":"%[1]s","Name":"%[1]s"}]`, "NextToken", nil},
		{organization, "ListTargetsForPolicy", "aws_organizations_policy_attachment", `"Targets":[{"TargetId":"%s"}]`, "NextToken", map[string]string{"ListPolicies": `{"Policies":[{"Id":"p-1","Name":"deny"}]}`}},
		{ses, "ListIdentities", "aws_ses_domain_identity", identity("Domain"), "NextToken", nil},
		{ses, "ListIdentities", "aws_ses_email_identity", identity("EmailAddress"), "NextToken", nil},
		{ses, "ListTemplates", "aws_ses_template", `<TemplatesMetadata><member><Name>%s</Name></member></TemplatesMetadata>`, "NextToken", nil},
		{ses, "ListConfigurationSets", "aws_ses_configuration_set", `<ConfigurationSets><member><Name>%s</Name></member></ConfigurationSets>`, "NextToken", nil},
		{ses, "ListReceiptRuleSets", "aws_ses_receipt_rule_set", `<RuleSets><member><Name>%s</Name></member></RuleSets>`, "NextToken", nil},
		{workspaces, "DescribeWorkspaceDirectories", "aws_workspaces_directory", `"Directories":[{"DirectoryId":"%s"}]`, "NextToken", nil},
		{workspaces, "DescribeWorkspaces", "aws_workspaces_workspace", `"Workspaces":[{"WorkspaceId":"%s"}]`, "NextToken", nil},
		{workspaces, "DescribeIpGroups", "aws_workspaces_ip_group", `"Result":[{"groupId":"%s"}]`, "NextToken", nil},
		{swf, "ListDomains", "aws_swf_domain", `"domainInfos":[{"name":"%s"}]`, "nextPageToken", nil},
	} {
		// An identity list also takes a type: page through one type at a time.
		identityType, _, _ := strings.Cut(strings.TrimPrefix(tc.page, "<Identities><member>"), ".")
		if tc.operation != "ListIdentities" {
			identityType = ""
		}
		for _, second := range []string{"last", "repeated", "failed"} {
			t.Run(tc.kind+"/"+second, func(t *testing.T) {
				calls := 0
				g := tc.service(discoveryService(func(r *http.Request) (*http.Response, error) {
					var body []byte
					if r.Body != nil {
						body, _ = io.ReadAll(r.Body)
					}
					request := r.URL.RawQuery + string(body)
					_, operation, cbor := strings.Cut(r.URL.Path, "/operation/")
					if !cbor {
						operation = arnLastSegment(r.Header.Get("X-Amz-Target"), ".")
					}
					query := false
					if operation == "" {
						operation = r.URL.Path
						if _, action, ok := strings.Cut(request, "Action="); ok {
							operation, _, _ = strings.Cut(action, "&")
							query = true
						}
					}
					text := tc.others[operation]
					if operation == "DescribeOrganization" {
						text = `{"Organization":{"Id":"o-example"}}`
					}
					if operation == tc.operation && strings.Contains(request, identityType) {
						calls++
						id, next := "first", "page-2"
						if calls > 1 {
							if !strings.Contains(request, "page-2") {
								t.Errorf("request %d has no token: %s", calls, request)
							}
							id = "second"
							if second == "last" {
								next = ""
							}
							if second == "failed" || calls > 3 {
								return nil, errors.New("connection reset")
							}
						}
						text = fmt.Sprintf(tc.page, id)
						if query {
							text += fmt.Sprintf("<%[1]s>%[2]s</%[1]s>", tc.token, next)
						} else {
							text = fmt.Sprintf(`{%s,%q:%q}`, text, tc.token, next)
						}
					}
					switch {
					case operation == "GetCallerIdentity":
						text = discoveryIdentity
					case operation == "DescribeNetworkInterfaces":
						text = "<DescribeNetworkInterfacesResponse>" + text + "</DescribeNetworkInterfacesResponse>"
					case query:
						text = fmt.Sprintf("<%[1]sResponse><%[1]sResult>%[2]s</%[1]sResult></%[1]sResponse>", operation, text)
					case text == "":
						text = "{}"
					}
					if cbor {
						return discoveryCBOR(t, text)
					}
					response, err := discoveryXML(200, text)
					if !query {
						response.Header.Set("Content-Type", "application/json")
					}
					return response, err
				}))
				err := g.InitResources()
				switch ids := awsResourceIDs(g.GetResources(), tc.kind); second {
				case "last":
					if err != nil || len(ids) != 2 || !strings.Contains(ids[0], "first") || !strings.Contains(ids[1], "second") {
						t.Errorf("found %q, %v; want both pages", ids, err)
					}
				case "repeated":
					if err == nil || !strings.Contains(err.Error(), "repeated continuation token") {
						t.Errorf("error = %v, want a repeated token", err)
					}
				case "failed":
					if err == nil || !strings.Contains(err.Error(), "connection reset") {
						t.Errorf("error = %v, want the failure of the second page", err)
					}
				}
			})
		}
	}
}
