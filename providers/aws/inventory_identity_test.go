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

func identityFixture(t *testing.T, kind string, handle discoveryHTTPClient) inventory.Collection {
	t.Helper()
	cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, inventoryIdentity)
		}
		return handle(r)
	})
	region := cfg.Region
	if strings.HasPrefix(kind, "aws_iam_") {
		region = "global"
	}
	s, err := scanInventory(t.Context(), cfg, region, []string{kind})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(s)
	if err != nil || strings.Contains(string(b), "not-for-output") {
		t.Fatal("unsafe inventory output")
	}
	return s.Collections[0]
}

func identityJSON(status int, body string) (*http.Response, error) {
	resp, err := discoveryXML(status, body)
	resp.Header.Set("Content-Type", "application/x-amz-json-1.1")
	return resp, err
}

func TestInventoryIdentityAttachments(t *testing.T) {
	const policy = "arn:aws:iam::aws:policy/service-role/Example"
	for _, entity := range []string{"Role", "User", "Group"} {
		t.Run(entity, func(t *testing.T) {
			kind := strings.ToLower(entity)
			calls := 0
			c := identityFixture(t, "aws_iam_"+kind+"_policy_attachment", func(r *http.Request) (*http.Response, error) {
				calls++
				action := r.FormValue("Action")
				if r.FormValue("PolicyUsageFilter") != "PermissionsPolicy" {
					t.Fatal("included boundaries")
				}
				switch calls {
				case 1:
					if action != "ListPolicies" || r.FormValue("OnlyAttached") != "true" {
						t.Fatal(action)
					}
					return iamDiscoveryResponse(action, `<Policies><member><Arn>`+policy+`</Arn></member></Policies><IsTruncated>true</IsTruncated><Marker>outer</Marker>`)
				case 2, 3:
					if action != "ListEntitiesForPolicy" || r.FormValue("EntityFilter") != entity || r.FormValue("PolicyArn") != policy {
						t.Fatal("unscoped entity read")
					}
					list := "Policy" + entity + "s"
					if calls == 2 {
						return iamDiscoveryResponse(action, "<"+list+"/><IsTruncated>true</IsTruncated><Marker>inner</Marker>")
					}
					if r.FormValue("Marker") != "inner" {
						t.Fatal("lost entity marker")
					}
					return iamDiscoveryResponse(action, "<"+list+"><member><"+entity+"Name>App</"+entity+"Name></member></"+list+">")
				default:
					if calls != 4 || action != "ListPolicies" || r.FormValue("Marker") != "outer" {
						t.Fatal("lost policy marker")
					}
					return iamDiscoveryResponse(action, `<Policies/>`)
				}
			})
			if c.Status != inventory.Complete || calls != 4 || len(c.Resources) != 1 {
				t.Fatal(c)
			}
			r := c.Resources[0]
			if r.ID != "App/"+policy || r.Ownership != "unknown" || r.Config[kind] != "App" || len(r.Links) != 2 || r.Links[0].ID != policy || r.Links[1].Type != "aws_iam_"+kind || r.Links[1].ID != "App" || r.Links[1].Region != "global" {
				t.Fatal(r)
			}
		})
	}
}

func TestInventoryIdentityIAM(t *testing.T) {
	const prefix = "arn:aws:iam::123456789012:"
	for _, tc := range []struct{ kind, action, body, id, ownership string }{
		{"aws_iam_policy", "ListPolicies", `<Policies><member><Arn>arn:aws:iam::aws:policy/Test</Arn><PolicyName>Test</PolicyName><Path>/</Path><Description>not-for-output</Description></member></Policies>`, "arn:aws:iam::aws:policy/Test", "external"},
		{"aws_iam_policy", "ListPolicies", `<Policies><member><Arn>` + prefix + `policy/team/Test</Arn><PolicyName>Test</PolicyName><Path>/team/</Path></member></Policies>`, prefix + "policy/team/Test", "account"},
		{"aws_iam_instance_profile", "ListInstanceProfiles", `<InstanceProfiles><member><InstanceProfileName>App</InstanceProfileName><Arn>` + prefix + `instance-profile/team/App</Arn><Path>/team/</Path><Roles><member><RoleName>Web</RoleName><AssumeRolePolicyDocument>not-for-output</AssumeRolePolicyDocument></member></Roles></member></InstanceProfiles>`, "App", "account"},
		{"aws_iam_openid_connect_provider", "ListOpenIDConnectProviders", `<OpenIDConnectProviderList><member><Arn>` + prefix + `oidc-provider/issuer.example/id/abc</Arn></member></OpenIDConnectProviderList>`, prefix + "oidc-provider/issuer.example/id/abc", "account"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := identityFixture(t, tc.kind, func(r *http.Request) (*http.Response, error) {
				if r.FormValue("Action") != tc.action {
					t.Fatal("unexpected IAM action")
				}
				return iamDiscoveryResponse(tc.action, tc.body)
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].ID != tc.id || c.Resources[0].Ownership != tc.ownership {
				t.Fatal(c)
			}
			if tc.kind == "aws_iam_instance_profile" && (len(c.Resources[0].Links) != 1 || c.Resources[0].Links[0].ID != "Web") {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryIdentityIAMFailures(t *testing.T) {
	for _, tc := range []struct{ mode, status string }{
		{"first", inventory.Denied}, {"nested", inventory.Incomplete}, {"missing", inventory.Incomplete}, {"marker", inventory.Incomplete},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			c := identityFixture(t, "aws_iam_role_policy_attachment", func(r *http.Request) (*http.Response, error) {
				action := r.FormValue("Action")
				if tc.mode == "first" || action == "ListEntitiesForPolicy" {
					return iamDiscoveryError(403, "AccessDenied")
				}
				if tc.mode == "missing" {
					return iamDiscoveryResponse(action, "")
				}
				if tc.mode == "marker" {
					return iamDiscoveryResponse(action, `<Policies/><IsTruncated>true</IsTruncated>`)
				}
				return iamDiscoveryResponse(action, `<Policies><member><Arn>arn:aws:iam::aws:policy/Test</Arn></member></Policies>`)
			})
			if c.Status != tc.status || tc.mode == "first" && c.Permission != "iam:ListPolicies" {
				t.Fatal(c)
			}
		})
	}
}

const identityKeyID = "aaaaaaaa-1111-2222-3333-bbbbbbbbbbbb"
const identityKeyARN = "arn:aws:kms:us-east-1:123456789012:key/" + identityKeyID

func TestInventoryIdentityRegionalMetadata(t *testing.T) {
	const secret = "arn:aws:secretsmanager:us-east-1:123456789012:secret:app/key-abc123"
	const cert = "arn:aws:acm:us-east-1:123456789012:certificate/" + identityKeyID
	for _, tc := range []struct{ kind, action, body, id, owner, target string }{
		{"aws_kms_alias", "ListAliases", `{"Aliases":[{"AliasArn":"arn:aws:kms:us-east-1:123456789012:alias/app","AliasName":"alias/app","TargetKeyId":"` + identityKeyID + `"}]}`, "alias/app", "account", identityKeyID},
		{"aws_kms_alias", "ListAliases", `{"Aliases":[{"AliasArn":"arn:aws:kms:us-east-1:123456789012:alias/aws/ssm","AliasName":"alias/aws/ssm"}]}`, "alias/aws/ssm", "external", ""},
		{"aws_secretsmanager_secret", "ListSecrets", `{"SecretList":[{"ARN":"` + secret + `","Name":"app/key","Description":"not-for-output","KmsKeyId":"` + identityKeyARN + `","OwningService":"not-for-output","Tags":[{"Key":"tag","Value":"not-for-output"}]}]}`, secret, "external", identityKeyID},
		{"aws_ssm_parameter", "DescribeParameters", `{"Parameters":[{"Name":"/app/key","Type":"SecureString","KeyId":"arn:aws:kms:us-west-1:111111111111:alias/app","Description":"not-for-output","AllowedPattern":"not-for-output"}]}`, "/app/key", "unknown", "alias/app"},
		{"aws_acm_certificate", "ListCertificates", `{"CertificateSummaryList":[{"CertificateArn":"` + cert + `","DomainName":"not-for-output","ManagedBy":"CLOUDFRONT","KeyAlgorithm":"RSA_2048","Status":"ISSUED"}]}`, cert, "external", ""},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := identityFixture(t, tc.kind, func(r *http.Request) (*http.Response, error) {
				if !strings.HasSuffix(r.Header.Get("X-Amz-Target"), "."+tc.action) {
					t.Fatal("unexpected payload read")
				}
				if tc.action == "ListCertificates" {
					var input struct{ Includes struct{ KeyTypes []string } }
					if json.NewDecoder(r.Body).Decode(&input) != nil || !strings.Contains(strings.Join(input.Includes.KeyTypes, ","), "EC_prime256v1") {
						t.Fatal("ACM default filter would miss EC keys")
					}
				}
				return identityJSON(200, tc.body)
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Ownership != tc.owner || c.Resources[0].ID != tc.id {
				t.Fatal(c)
			}
			links := c.Resources[0].Links
			if tc.target != "" && (len(links) != 1 || links[0].ID != tc.target) {
				t.Fatal(links)
			}
			if tc.kind == "aws_ssm_parameter" && (links[0].Type != "aws_kms_alias" || links[0].Account != "111111111111" || links[0].Region != "us-west-1") {
				t.Fatal(links)
			}
		})
	}
}

func TestInventoryIdentityCertificateQueries(t *testing.T) {
	const prefix = "arn:aws:acm:us-east-1:123456789012:certificate/"
	const acme = prefix + "11111111-1111-2222-3333-bbbbbbbbbbbb"
	const n2 = prefix + "22222222-1111-2222-3333-bbbbbbbbbbbb"
	for _, mode := range []string{"success", "denied", "empty-then-denied"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			c := identityFixture(t, "aws_acm_certificate", func(r *http.Request) (*http.Response, error) {
				calls++
				var input struct {
					CertificateKeyPairOrigins, RootHierarchyTypes []string
					NextToken                                     string
				}
				if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
					t.Fatal(err)
				}
				for _, origin := range []string{"AWS_MANAGED", "CUSTOMER_PROVIDED", "ACME"} {
					if !slices.Contains(input.CertificateKeyPairOrigins, origin) {
						t.Fatalf("missing %s", origin)
					}
				}
				if len(input.RootHierarchyTypes) == 0 {
					if calls != 1 {
						t.Fatal("unexpected default query")
					}
					if mode == "empty-then-denied" {
						return identityJSON(200, `{"CertificateSummaryList":[]}`)
					}
					return identityJSON(200, `{"CertificateSummaryList":[{"CertificateArn":"`+acme+`","CertificateKeyPairOrigin":"ACME"}]}`)
				}
				if !slices.Contains(input.RootHierarchyTypes, "N2_AMAZON_MANAGED") || !slices.Contains(input.RootHierarchyTypes, "N2_SFG2_AMAZON_MANAGED") {
					t.Fatal("missing N2 roots")
				}
				if mode != "success" {
					return identityJSON(403, `{"__type":"AccessDeniedException","message":"not-for-output"}`)
				}
				if calls == 2 && input.NextToken == "" {
					return identityJSON(200, `{"CertificateSummaryList":[{"CertificateArn":"`+acme+`"}],"NextToken":"more"}`)
				}
				if calls != 3 || input.NextToken != "more" {
					t.Fatal("lost N2 cursor")
				}
				return identityJSON(200, `{"CertificateSummaryList":[{"CertificateArn":"`+n2+`"}]}`)
			})
			if mode == "success" {
				if c.Status != inventory.Complete || len(c.Resources) != 2 || c.Resources[0].ID != acme || c.Resources[1].ID != n2 {
					t.Fatal(c)
				}
			} else if c.Status != inventory.Incomplete || calls != 2 || (mode == "denied" && len(c.Resources) != 1) {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryIdentityKeyVariants(t *testing.T) {
	const id = "mrk-0123456789abcdef0123456789abcdef"
	const keyARN = "arn:aws:kms:us-east-1:123456789012:key/" + id
	for _, tc := range []struct{ role, state, owner, evidence string }{
		{"PRIMARY", "Enabled", "account", "caller-account"},
		{"REPLICA", "Enabled", "unknown", "multi-region-replica"},
		{"REPLICA", "PendingDeletion", "unknown", "pending-deletion"},
		{"PRIMARY", "PendingReplicaDeletion", "unknown", "pending-deletion"},
		{"", "Enabled", "unknown", "multi-region-type-unknown"},
	} {
		t.Run(tc.role+"/"+tc.state, func(t *testing.T) {
			c := identityFixture(t, "aws_kms_key", func(r *http.Request) (*http.Response, error) {
				if r.Header.Get("X-Amz-Target") == "TrentService.ListKeys" {
					return identityJSON(200, `{"Keys":[{"KeyId":"`+id+`","KeyArn":"`+keyARN+`"}]}`)
				}
				if r.Header.Get("X-Amz-Target") != "TrentService.DescribeKey" {
					t.Fatal("unexpected KMS action")
				}
				return identityJSON(200, `{"KeyMetadata":{"KeyId":"`+id+`","Arn":"`+keyARN+`","AWSAccountId":"123456789012","KeyManager":"CUSTOMER","KeyState":"`+tc.state+`","MultiRegion":true,"MultiRegionConfiguration":{"MultiRegionKeyType":"`+tc.role+`"}}}`)
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 {
				t.Fatal(c)
			}
			key := c.Resources[0]
			if key.Ownership != tc.owner || !slices.Contains(key.Evidence, tc.evidence) || key.Config["multi_region_key_type"] != tc.role {
				t.Fatal(key)
			}
		})
	}
}

func TestInventoryIdentityScopeMismatch(t *testing.T) {
	for _, tc := range []struct{ kind, body string }{
		{"aws_kms_key", `{"Keys":[{"KeyId":"` + identityKeyID + `","KeyArn":"arn:aws:kms:us-west-1:123456789012:key/` + identityKeyID + `"}]}`},
		{"aws_secretsmanager_secret", `{"SecretList":[{"Name":"abc","ARN":"arn:aws:secretsmanager:us-east-1:111111111111:secret:abc-123abc"}]}`},
		{"aws_ssm_parameter", `{"Parameters":[{"Name":"abc","Type":"String","ARN":"arn:aws:ssm:us-east-1:123456789012:parameter/other"}]}`},
		{"aws_kms_alias", `{"Aliases":[{"AliasName":"alias/app","AliasArn":"arn:aws:kms:us-east-1:123456789012:alias/other"}]}`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			calls := 0
			c := identityFixture(t, tc.kind, func(*http.Request) (*http.Response, error) {
				calls++
				return identityJSON(200, tc.body)
			})
			if calls != 1 || c.Status != inventory.Incomplete || len(c.Resources) != 0 {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryIdentityKeyManager(t *testing.T) {
	for _, tc := range []struct{ manager, owner, status string }{
		{"AWS", "external", inventory.Complete}, {"CUSTOMER", "account", inventory.Complete}, {"denied", "unknown", inventory.Incomplete},
	} {
		t.Run(tc.manager, func(t *testing.T) {
			c := identityFixture(t, "aws_kms_key", func(r *http.Request) (*http.Response, error) {
				switch r.Header.Get("X-Amz-Target") {
				case "TrentService.ListKeys":
					return identityJSON(200, `{"Keys":[{"KeyId":"`+identityKeyID+`","KeyArn":"`+identityKeyARN+`"}]}`)
				case "TrentService.DescribeKey":
					if tc.manager == "denied" {
						return identityJSON(403, `{"__type":"AccessDeniedException","message":"not-for-output"}`)
					}
					return identityJSON(200, `{"KeyMetadata":{"KeyId":"`+identityKeyID+`","Arn":"`+identityKeyARN+`","AWSAccountId":"123456789012","KeyManager":"`+tc.manager+`","Description":"not-for-output"}}`)
				default:
					t.Fatal("unexpected KMS action")
					return nil, nil
				}
			})
			if c.Status != tc.status || len(c.Resources) != 1 || c.Resources[0].ID != identityKeyID || c.Resources[0].Ownership != tc.owner {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryIdentityRegionalDenials(t *testing.T) {
	for _, tc := range []struct{ kind, permission, first string }{
		{"aws_kms_alias", "kms:ListAliases", `{"Aliases":[],"Truncated":true,"NextMarker":"more"}`},
		{"aws_kms_key", "kms:ListKeys", `{"Keys":[],"Truncated":true,"NextMarker":"more"}`},
		{"aws_acm_certificate", "acm:ListCertificates", `{"CertificateSummaryList":[],"NextToken":"more"}`},
		{"aws_ssm_parameter", "ssm:DescribeParameters", `{"Parameters":[],"NextToken":"more"}`},
		{"aws_secretsmanager_secret", "secretsmanager:ListSecrets", `{"SecretList":[],"NextToken":"more"}`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			for _, deniedPage := range []int{1, 2} {
				calls := 0
				c := identityFixture(t, tc.kind, func(r *http.Request) (*http.Response, error) {
					calls++
					var input struct{ NextToken, Marker string }
					if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
						t.Fatal(err)
					}
					if calls > deniedPage || calls == 2 && input.NextToken != "more" && input.Marker != "more" {
						t.Fatal("unexpected cursor")
					}
					if calls == deniedPage {
						return identityJSON(403, `{"__type":"AccessDeniedException","message":"not-for-output"}`)
					}
					return identityJSON(200, tc.first)
				})
				if calls != deniedPage || len(c.Resources) != 0 {
					t.Fatal(c)
				}
				if deniedPage == 1 {
					if c.Status != inventory.Denied || c.Permission != tc.permission {
						t.Fatal(c)
					}
				} else if c.Status != inventory.Incomplete || c.Permission != "" {
					t.Fatal(c)
				}
			}
		})
	}
}

func TestInventoryIdentityParameterPages(t *testing.T) {
	for _, mode := range []string{"late", "repeat", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			c := identityFixture(t, "aws_ssm_parameter", func(r *http.Request) (*http.Response, error) {
				calls++
				if calls > 2 {
					t.Fatal("repeated page")
				}
				var input struct{ NextToken string }
				if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
					t.Fatal(err)
				}
				if calls == 2 && input.NextToken != "next" {
					t.Fatal("lost parameter cursor")
				}
				if calls == 1 || mode == "repeat" {
					return identityJSON(200, `{"Parameters":[],"NextToken":"next"}`)
				}
				if mode == "late" {
					return identityJSON(403, `{"__type":"AccessDeniedException","message":"not-for-output"}`)
				}
				return identityJSON(200, `{"Parameters":[{"Name":"/key","Type":"SecureString","KeyId":"not-for-output"}]}`)
			})
			if calls != 2 || c.Status != inventory.Incomplete {
				t.Fatal(c)
			}
		})
	}
}
