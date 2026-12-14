// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"errors"
	"fmt"
	"net/http"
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
