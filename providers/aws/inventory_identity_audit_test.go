// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestInventoryIdentityAmbiguousTrust(t *testing.T) {
	for _, doc := range []string{
		`{"Statement":{"Effect":"Deny","Effect":"Allow","Principal":"*"}}`,
		`{"Statement":{"Effect":"Allow","Principal":"*","principal":{"AWS":"not-for-output"}}}`,
		`{"Statement":{"Effect":"Allow","Principal":"*"},"Statement":{"Effect":"Allow","Principal":{"AWS":"not-for-output"}}}`,
	} {
		ids, err := trustedPrincipals(doc)
		if err == nil || len(ids) != 0 {
			t.Fatal("ambiguous policy yielded trust evidence")
		}
	}
}

func TestInventoryIdentityDeniedPolicyContinues(t *testing.T) {
	const prefix = "arn:aws:iam::123456789012:policy/"
	c := identityFixture(t, "aws_iam_role_policy_attachment", func(r *http.Request) (*http.Response, error) {
		action := r.FormValue("Action")
		if action == "ListPolicies" {
			return iamDiscoveryResponse(action, `<Policies><member><Arn>`+prefix+`A</Arn></member><member><Arn>`+prefix+`B</Arn></member></Policies>`)
		}
		if r.FormValue("PolicyArn") == prefix+"A" {
			return iamDiscoveryError(403, "AccessDenied")
		}
		return iamDiscoveryResponse(action, `<PolicyRoles><member><RoleName>Web</RoleName></member></PolicyRoles>`)
	})
	if c.Status != inventory.Incomplete || c.Permission != "" || len(c.Resources) != 1 || c.Resources[0].ID != "Web/"+prefix+"B" {
		t.Fatal(c)
	}
}

func TestInventoryIdentityInvalidOwnership(t *testing.T) {
	for _, tc := range []struct{ kind, body string }{
		{"aws_kms_alias", `{"Aliases":[{"AliasArn":"arn:aws:kms:us-east-1:123456789012:alias/app","AliasName":"alias/app"}]}`},
		{"aws_ssm_parameter", `{"Parameters":[{"Name":"app","Type":"String","ARN":"arn:aws-cn:ssm:us-east-1:123456789012:parameter/app"}]}`},
		{"aws_iam_openid_connect_provider", `<OpenIDConnectProviderList><member><Arn>arn:aws-cn:iam::123456789012:oidc-provider/issuer.example</Arn></member></OpenIDConnectProviderList>`},
		{"aws_iam_instance_profile", `<InstanceProfiles><member><InstanceProfileName>Web</InstanceProfileName><Arn>arn:aws:iam::123456789012:instance-profile/Web</Arn><Path>/</Path><Roles><member><RoleName>App</RoleName><Arn>arn:aws:iam::111111111111:role/App</Arn></member></Roles></member></InstanceProfiles>`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := identityFixture(t, tc.kind, func(r *http.Request) (*http.Response, error) {
				if strings.HasPrefix(tc.kind, "aws_iam_") {
					return iamDiscoveryResponse(r.FormValue("Action"), tc.body)
				}
				return identityJSON(200, tc.body)
			})
			if c.Status != inventory.Incomplete || len(c.Resources) != 0 {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryIdentityManagerEvidence(t *testing.T) {
	for _, tc := range []struct{ id, manager string }{
		{identityKeyID, "FUTURE"}, {"mrk-0123456789abcdef0123456789abcdef", "CUSTOMER"},
	} {
		t.Run(tc.manager, func(t *testing.T) {
			arn := "arn:aws:kms:us-east-1:123456789012:key/" + tc.id
			c := identityFixture(t, "aws_kms_key", func(r *http.Request) (*http.Response, error) {
				if r.Header.Get("X-Amz-Target") == "TrentService.ListKeys" {
					return identityJSON(200, `{"Keys":[{"KeyId":"`+tc.id+`","KeyArn":"`+arn+`"}]}`)
				}
				return identityJSON(200, `{"KeyMetadata":{"KeyId":"`+tc.id+`","Arn":"`+arn+`","AWSAccountId":"123456789012","KeyManager":"`+tc.manager+`"}}`)
			})
			if len(c.Resources) != 1 || c.Resources[0].Ownership != "unknown" || tc.manager == "FUTURE" && c.Status != inventory.Incomplete {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryIdentityOverlappingCertificateManager(t *testing.T) {
	const id = "arn:aws:acm:us-east-1:123456789012:certificate/" + identityKeyID
	c := identityFixture(t, "aws_acm_certificate", func(r *http.Request) (*http.Response, error) {
		var input struct{ RootHierarchyTypes []string }
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Fatal(err)
		}
		if len(input.RootHierarchyTypes) == 0 {
			return identityJSON(200, `{"CertificateSummaryList":[{"CertificateArn":"`+id+`"}]}`)
		}
		return identityJSON(200, `{"CertificateSummaryList":[{"CertificateArn":"`+id+`","ManagedBy":"CLOUDFRONT"}]}`)
	})
	if len(c.Resources) != 1 || c.Resources[0].Ownership != "external" || !slices.Contains(c.Resources[0].Evidence, "provider-managed") {
		t.Fatal(c)
	}
}

func TestInventoryIdentityDuplicatePages(t *testing.T) {
	calls := 0
	c := identityFixture(t, "aws_ssm_parameter", func(r *http.Request) (*http.Response, error) {
		calls++
		var input struct{ NextToken string }
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Fatal(err)
		}
		if calls > 2 || calls == 2 && input.NextToken != "again" {
			t.Fatal("lost or repeated parameter cursor")
		}
		return identityJSON(200, `{"Parameters":[{"Name":"app","Type":"String"}],"NextToken":"again"}`)
	})
	if calls != 2 || c.Status != inventory.Incomplete || len(c.Resources) != 1 || c.Resources[0].ID != "app" {
		t.Fatal(c)
	}
}
