// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/smithy-go"
)

func iamDiscoveryResponse(action, result string) (*http.Response, error) {
	return discoveryXML(200, fmt.Sprintf("<%[1]sResponse><%[1]sResult>%[2]s</%[1]sResult></%[1]sResponse>", action, result))
}

func iamDiscoveryError(status int, code string) (*http.Response, error) {
	return discoveryXML(status, "<ErrorResponse><Error><Code>"+code+"</Code><Message>test</Message></Error></ErrorResponse>")
}

func TestIamDiscoveryReturnsPageErrors(t *testing.T) {
	for _, tc := range []struct{ parent, action string }{
		{"Role", "ListRolePolicies"}, {"Role", "ListAttachedRolePolicies"},
		{"Group", "ListGroupPolicies"}, {"Group", "ListAttachedGroupPolicies"},
		{"User", "ListUserPolicies"}, {"User", "ListAttachedUserPolicies"},
		{"User", "ListGroupsForUser"}, {"User", "ListAccessKeys"},
		{"", "ListUsers"}, {"", "ListAccountAliases"},
	} {
		for _, failPage := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s/page%d", tc.action, failPage), func(t *testing.T) {
				calls := 0
				service := discoveryService(func(r *http.Request) (*http.Response, error) {
					action := r.FormValue("Action")
					if action == tc.action {
						calls++
						if calls > failPage {
							t.Fatalf("retried failed page with marker %q", r.FormValue("Marker"))
						}
						if calls < failPage {
							return iamDiscoveryResponse(action, "<IsTruncated>true</IsTruncated><Marker>next</Marker>")
						}
						if calls == 2 && r.FormValue("Marker") != "next" {
							t.Fatal("did not advance to second page")
						}
						return iamDiscoveryError(403, "AccessDenied")
					}
					if action == "List"+tc.parent+"s" && r.FormValue("PathPrefix") == "" {
						return iamDiscoveryResponse(action, fmt.Sprintf("<%[1]ss><member><%[1]sName>example</%[1]sName></member></%[1]ss>", tc.parent))
					}
					return iamDiscoveryResponse(action, "")
				})
				facade := AwsFacade{service: &IamGenerator{AWSService: service}}
				err := facade.InitResources()
				var apiErr smithy.APIError
				if calls != failPage || !errors.As(err, &apiErr) || apiErr.ErrorCode() != "AccessDenied" ||
					!strings.Contains(err.Error(), tc.action) || (tc.parent != "" && !strings.Contains(err.Error(), "example")) {
					t.Fatalf("calls = %d, error = %v; want page %d denial with operation and parent", calls, err, failPage)
				}
			})
		}
	}
}

func TestIamDiscoverySkipsStaleParent(t *testing.T) {
	stale := false
	service := discoveryService(func(r *http.Request) (*http.Response, error) {
		action := r.FormValue("Action")
		switch action {
		case "ListRoles":
			if r.FormValue("PathPrefix") == "" {
				return iamDiscoveryResponse(action, "<Roles><member><RoleName>gone</RoleName></member><member><RoleName>live</RoleName></member></Roles>")
			}
		case "ListRolePolicies":
			return iamDiscoveryResponse(action, "<PolicyNames><member>read</member></PolicyNames>")
		case "ListAttachedRolePolicies":
			if r.FormValue("RoleName") == "gone" {
				if stale {
					t.Fatal("retried missing role")
				}
				stale = true
				return iamDiscoveryError(404, "NoSuchEntity")
			}
		case "GetAccountPasswordPolicy":
			return iamDiscoveryError(404, "NoSuchEntity")
		}
		return iamDiscoveryResponse(action, "")
	})
	g := &IamGenerator{AWSService: service}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 2 || g.Resources[0].InstanceState.ID != "live" || g.Resources[1].InstanceState.ID != "live:read" {
		t.Fatalf("expected only live role and inline policy, got %#v", g.Resources)
	}
}

func TestIamDiscoveryRejectsInvalidMarkers(t *testing.T) {
	for _, marker := range []string{"", "repeated"} {
		t.Run("marker="+marker, func(t *testing.T) {
			calls := 0
			service := discoveryService(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls > 2 {
					t.Fatal("requested another page without making progress")
				}
				return iamDiscoveryResponse(r.FormValue("Action"), "<IsTruncated>true</IsTruncated><Marker>"+marker+"</Marker>")
			})
			if err := (&IamGenerator{AWSService: service}).InitResources(); err == nil || !strings.Contains(err.Error(), "ListUsers") {
				t.Fatalf("expected ListUsers pagination error, got %v", err)
			}
		})
	}
}

func TestIamDiscoveryScopesPolicyReads(t *testing.T) {
	const local = "arn:aws-us-gov:iam::123456789012:policy/team/ReadOnly"
	for _, tc := range []struct {
		name    string
		filters []string
		want    []string
	}{
		{"parent only", []string{"aws_iam_group=other"}, []string{"other"}},
		{"parent and child", []string{"iam_group=other", "aws_iam_group_policy_attachment='team/" + local + "'"}, []string{"other", "team/" + local}},
		{"child field", []string{"Type=iam_group_policy;Name=group;Value=team"}, []string{"team:read"}},
		{"two roles", []string{"iam_role_policy='missing:read':'team:read'"}, []string{"team:read"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := discoveryService(func(r *http.Request) (*http.Response, error) {
				action := r.FormValue("Action")
				switch action {
				case "ListGroups":
					return iamDiscoveryResponse(action, "<Groups><member><GroupName>other</GroupName></member><member><GroupName>team</GroupName></member></Groups>")
				case "ListRoles":
					if r.FormValue("PathPrefix") == "" {
						return iamDiscoveryResponse(action, "<Roles><member><RoleName>missing</RoleName></member><member><RoleName>team</RoleName></member></Roles>")
					}
				case "ListAttachedGroupPolicies":
					if r.FormValue("GroupName") == "team" && slices.Contains(tc.want, "team/"+local) {
						return iamDiscoveryResponse(action, "<AttachedPolicies><member><PolicyName>ReadOnly</PolicyName><PolicyArn>"+local+"</PolicyArn></member></AttachedPolicies>")
					}
				case "ListRolePolicies", "ListGroupPolicies":
					if r.FormValue("RoleName") == "missing" {
						return iamDiscoveryError(404, "NoSuchEntity")
					}
					if (r.FormValue("GroupName") == "team" || r.FormValue("RoleName") == "team") && slices.Contains(tc.want, "team:read") {
						return iamDiscoveryResponse(action, "<PolicyNames><member>read</member></PolicyNames>")
					}
				}
				t.Fatalf("unexpected IAM request: %v", r.Form)
				return nil, nil
			})
			g := &IamGenerator{AWSService: service}
			if err := g.ParseFilters(tc.filters); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); err != nil {
				t.Fatal(err)
			}
			g.InitialCleanup()
			for i := range g.Resources {
				if g.Resources[i].InstanceInfo.Type == "aws_iam_group_policy" {
					g.Resources[i].InstanceState.Attributes["group"] = "team"
				}
			}
			g.PostRefreshCleanup()
			var got []string
			for _, resource := range g.Resources {
				got = append(got, resource.InstanceState.ID)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %v; want %v", got, tc.want)
			}
		})
	}
}

func TestIamAttachmentOwnerCollisions(t *testing.T) {
	for _, tc := range []struct{ principal, partition string }{
		{"Role", "aws"}, {"User", "aws"}, {"Role", "aws-us-gov"}, {"User", "aws-cn"},
	} {
		t.Run(tc.principal+" "+tc.partition, func(t *testing.T) {
			principal := tc.principal
			local := "arn:" + tc.partition + ":iam::123456789012:policy/team/ReadOnlyAccess"
			managed := "arn:" + tc.partition + ":iam::aws:policy/ReadOnlyAccess"
			service := discoveryService(func(r *http.Request) (*http.Response, error) {
				action := r.FormValue("Action")
				switch action {
				case "List" + principal + "s":
					return iamDiscoveryResponse(action, fmt.Sprintf("<%[1]ss><member><%[1]sName>team</%[1]sName></member></%[1]ss>", principal))
				case "ListAttached" + principal + "Policies":
					return iamDiscoveryResponse(action, `<AttachedPolicies>
						<member><PolicyName>ReadOnlyAccess</PolicyName><PolicyArn>`+local+`</PolicyArn></member>
						<member><PolicyName>ReadOnlyAccess</PolicyName><PolicyArn>`+managed+`</PolicyArn></member>
						<member><PolicyName>Other</PolicyName><PolicyArn>arn:aws:iam::123456789012:policy/Other</PolicyArn></member>
					</AttachedPolicies>`)
				default:
					t.Fatalf("unexpected action %s", action)
					return nil, nil
				}
			})
			g := &IamGenerator{AWSService: service}
			field := strings.ToLower(principal)
			if err := g.ParseFilters([]string{"Type=iam_" + field + "_policy_attachment;Name=" + field + ";Value=team"}); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); err != nil {
				t.Fatal(err)
			}
			g.PostRefreshCleanup()
			if len(g.Resources) != 3 || g.Resources[0].InstanceInfo.Id == g.Resources[1].InstanceInfo.Id ||
				g.Resources[0].InstanceState.ID != "team/"+local || g.Resources[1].InstanceState.ID != "team/"+managed ||
				g.Resources[1].ResourceName != "tfer--team_ReadOnlyAccess" || g.Resources[2].ResourceName != "tfer--team_Other" {
				t.Fatalf("lost distinct attachment owners: %v", g.Resources)
			}
		})
	}
}

func TestIamGroupAttachmentAddressesPreserveDistinctPolicyPaths(t *testing.T) {
	const arn = "arn:aws:iam::123456789012:policy/"
	service := discoveryService(func(r *http.Request) (*http.Response, error) {
		action := r.FormValue("Action")
		switch action {
		case "ListGroups":
			return iamDiscoveryResponse(action, "<Groups><member><GroupName>auditors</GroupName></member></Groups>")
		case "ListAttachedGroupPolicies":
			return iamDiscoveryResponse(action, `<AttachedPolicies>
				<member><PolicyName>ReadOnlyAccess</PolicyName><PolicyArn>arn:aws:iam::aws:policy/ReadOnlyAccess</PolicyArn></member>
				<member><PolicyName>ReadOnlyAccess</PolicyName><PolicyArn>`+arn+`team/ReadOnlyAccess</PolicyArn></member>
				<member><PolicyName>team-002F-ReadOnlyAccess</PolicyName><PolicyArn>`+arn+`team-002F-ReadOnlyAccess</PolicyArn></member>
				</AttachedPolicies>`)
		default:
			t.Fatalf("unexpected IAM request: %v", r.Form)
			return nil, nil
		}
	})
	g := &IamGenerator{AWSService: service}
	if err := g.ParseFilters([]string{"Type=iam_group_policy_attachment;Name=group;Value=auditors"}); err != nil {
		t.Fatal(err)
	}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	g.PostRefreshCleanup()
	addresses := map[string]string{}
	for _, r := range g.Resources {
		addresses[r.InstanceInfo.Id] = r.InstanceState.ID
	}
	if len(addresses) != 3 || addresses["aws_iam_group_policy_attachment.tfer--auditors_ReadOnlyAccess"] != "auditors/arn:aws:iam::aws:policy/ReadOnlyAccess" {
		t.Fatalf("expected three distinct attachments preserving the AWS-managed address, got %v", addresses)
	}
}

func TestIamAccessKeyReferencesOnlyRetainedUsers(t *testing.T) {
	for _, includeUser := range []bool{false, true} {
		service := discoveryService(func(r *http.Request) (*http.Response, error) {
			action := r.FormValue("Action")
			switch action {
			case "ListUsers":
				return iamDiscoveryResponse(action, "<Users><member><UserName>reader</UserName><UserId>example</UserId></member></Users>")
			case "ListAccessKeys":
				return iamDiscoveryResponse(action, "<AccessKeyMetadata><member><AccessKeyId>key</AccessKeyId></member></AccessKeyMetadata>")
			default:
				t.Fatalf("unexpected IAM request: %v", r.Form)
				return nil, nil
			}
		})
		g := &IamGenerator{AWSService: service}
		filters := []string{"iam_access_key=key"}
		if includeUser {
			filters = append(filters, "iam_user=reader")
		}
		if err := g.ParseFilters(filters); err != nil {
			t.Fatal(err)
		}
		if err := g.InitResources(); err != nil {
			t.Fatal(err)
		}
		g.InitialCleanup()
		key := &g.Resources[len(g.Resources)-1]
		key.Item = map[string]interface{}{}
		if err := g.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		deps, ok := key.Item["depends_on"].([]string)
		if ok != includeUser || (ok && !slices.Equal(deps, []string{g.Resources[0].InstanceInfo.Id})) {
			t.Fatalf("includeUser=%t, dependencies = %v", includeUser, key.Item["depends_on"])
		}
	}
}

func TestIamRoleDoesNotOwnStandalonePolicies(t *testing.T) {
	service := discoveryService(func(r *http.Request) (*http.Response, error) {
		if r.FormValue("Action") != "ListRoles" || r.FormValue("PathPrefix") != "" {
			t.Fatalf("unexpected IAM request: %v", r.Form)
		}
		return iamDiscoveryResponse("ListRoles", "<Roles><member><RoleName>worker</RoleName></member></Roles>")
	})
	g := &IamGenerator{AWSService: service}
	if err := g.ParseFilters([]string{"iam_role=worker"}); err != nil {
		t.Fatal(err)
	}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	role := &g.Resources[0]
	role.Item = map[string]interface{}{
		"assume_role_policy":  `{"Condition":{"StringLike":{"id.example.test:sub":"team:${aws:PrincipalTag/team}:%{literal}"}}}`,
		"inline_policy":       []any{map[string]any{"name": "embedded"}},
		"managed_policy_arns": []string{"arn:aws:iam::aws:policy/ReadOnlyAccess"},
	}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if len(role.Item) != 1 || !strings.Contains(role.Item["assume_role_policy"].(string), `team:$${aws:PrincipalTag/team}:%%{literal}`) {
		t.Fatalf("role must own only trust policy: %v", role.Item)
	}
}

func TestIamOIDCIssuerAndTrustPolicy(t *testing.T) {
	const issuer = "id.example.test/tenant/prod"
	const arn = "arn:aws:iam::123456789012:oidc-provider/" + issuer
	g := IamGenerator{AWSService: discoveryService(func(*http.Request) (*http.Response, error) {
		return iamDiscoveryResponse("ListOpenIDConnectProviders", "<OpenIDConnectProviderList><member><Arn>"+arn+"</Arn></member></OpenIDConnectProviderList>")
	})}
	if err := g.ParseFilters([]string{"iam_openid_connect_provider='" + arn + "'"}); err != nil {
		t.Fatal(err)
	}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	g.InitialCleanup()
	if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != arn {
		t.Fatalf("lost issuer identity: %v", g.Resources)
	}
	for _, url := range []string{issuer, "https://" + issuer} {
		g.Resources[0].Item = map[string]any{"url": url}
		if err := g.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		if got := g.Resources[0].Item["url"]; got != "https://"+issuer {
			t.Fatalf("OIDC URL = %v", got)
		}
	}
}

func TestIamOpenIDConnectProviderName(t *testing.T) {
	tests := []struct {
		name        string
		providerARN string
		want        string
	}{
		{
			name:        "provider host",
			providerARN: "arn:aws:iam::123456789012:oidc-provider/token.actions.githubusercontent.com",
			want:        "token.actions.githubusercontent.com",
		},
		{
			name:        "provider path preserved",
			providerARN: "arn:aws:iam::123456789012:oidc-provider/example.com/team/prod",
			want:        "example.com/team/prod",
		},
		{
			name:        "fallback",
			providerARN: "arn:aws:iam::123456789012:saml-provider/example",
			want:        "example",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := iamOpenIDConnectProviderName(tt.providerARN)
			if got != tt.want {
				t.Fatalf("iamOpenIDConnectProviderName() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestIamResourceName(t *testing.T) {
	tests := []struct {
		name  string
		parts []string
		want  string
	}{
		{name: "filters empty parts", parts: []string{"", "oidc", "", "example.com"}, want: "oidc/example.com"},
		{name: "preserves segment boundaries", parts: []string{"oidc", "example.com/team", "prod"}, want: "oidc/example.com/team/prod"},
		{name: "fallback", parts: nil, want: "iam_resource"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := iamResourceName(tt.parts...)
			if got != tt.want {
				t.Fatalf("iamResourceName() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestIamServiceLinkedRoleResourceName(t *testing.T) {
	tests := []struct {
		roleName string
		want     string
	}{
		{roleName: "AWSServiceRoleForECS", want: "slr/AWSServiceRoleForECS"},
		{roleName: "AWSServiceRoleForElasticLoadBalancing", want: "slr/AWSServiceRoleForElasticLoadBalancing"},
	}
	for _, tt := range tests {
		got := iamResourceName("slr", tt.roleName)
		if got != tt.want {
			t.Fatalf("iamResourceName(slr, %q) = %q, want %q", tt.roleName, got, tt.want)
		}
	}
}

func TestIamResourceMissing(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "typed no such entity", err: &types.NoSuchEntityException{}, want: true},
		{name: "wrapped no such entity", err: fmt.Errorf("wrapped: %w", &types.NoSuchEntityException{}), want: true},
		{name: "api no such entity code", err: &smithy.GenericAPIError{Code: "NoSuchEntityException"}, want: true},
		{name: "other", err: errors.New("boom"), want: false},
		{name: "nil", err: nil, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := iamResourceMissing(tt.err)
			if got != tt.want {
				t.Fatalf("iamResourceMissing() = %v, want %v", got, tt.want)
			}
		})
	}
}
