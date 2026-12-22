// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/terraformutils"
)

func securityJSONResponse(status int, body string) (*http.Response, error) {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/x-amz-json-1.1"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil
}

func TestKmsDiscoveryOwnership(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		key, alias   bool
	}{
		{"single region", `"KeyState":"Enabled"`, true, true},
		{"disabled", `"KeyState":"Disabled"`, true, true},
		{"primary", `"KeyState":"Enabled","MultiRegion":true,"MultiRegionConfiguration":{"MultiRegionKeyType":"PRIMARY"}`, true, true},
		{"replica", `"KeyState":"Enabled","MultiRegion":true,"MultiRegionConfiguration":{"MultiRegionKeyType":"REPLICA"}`, false, true},
		{"external", `"KeyState":"Enabled","Origin":"EXTERNAL"`, false, true},
		{"deleting", `"KeyState":"PendingDeletion"`, false, false},
		{"creating", `"KeyState":"Creating"`, false, false},
		{"pending import", `"KeyState":"PendingImport","Origin":"EXTERNAL"`, false, true},
		{"disconnected CloudHSM store", `"KeyState":"Unavailable","Origin":"AWS_CLOUDHSM"`, true, true},
		{"disconnected external store", `"KeyState":"Unavailable","Origin":"EXTERNAL_KEY_STORE"`, true, true},
		{"changing primary", `"KeyState":"Updating","MultiRegion":true,"MultiRegionConfiguration":{"MultiRegionKeyType":"PRIMARY"}`, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			describes := 0
			service := discoveryService(func(r *http.Request) (*http.Response, error) {
				switch op := r.Header.Get("X-Amz-Target"); op {
				case "TrentService.ListKeys":
					return securityJSONResponse(200, `{"Keys":[{"KeyId":"other"},{"KeyId":"chosen"}]}`)
				case "TrentService.DescribeKey":
					describes++
					var request struct{ KeyID string }
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.KeyID != "chosen" {
						t.Fatalf("unexpected key: %v, %v", request, err)
					}
					return securityJSONResponse(200, `{"KeyMetadata":{"KeyId":"chosen","KeyManager":"CUSTOMER",`+tc.fields+`}}`)
				case "TrentService.ListAliases":
					return securityJSONResponse(200, `{"Aliases":[{"TargetKeyId":"other","AliasName":"alias/other"},{"TargetKeyId":"chosen","AliasName":"alias/team/fixture"}]}`)
				default:
					t.Fatalf("unexpected sibling discovery: %s", op)
					return nil, nil
				}
			})
			g := KmsGenerator{AWSService: service}
			if err := g.ParseFilters([]string{"kms_key=chosen", "kms_alias=alias/team/fixture"}); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, resource := range g.Resources {
				ids = append(ids, resource.InstanceInfo.Type+":"+resource.InstanceState.ID)
			}
			if describes != 1 || slices.Contains(ids, "aws_kms_key:chosen") != tc.key || slices.Contains(ids, "aws_kms_alias:alias/team/fixture") != tc.alias {
				t.Fatalf("DescribeKey calls = %d, resources = %v", describes, ids)
			}
		})
	}
}

func TestKmsKeyWithoutRotationPeriod(t *testing.T) {
	for _, period := range []string{"0", "180"} {
		r := terraformutils.NewResource("key", "key", "aws_kms_key", "aws", map[string]string{"rotation_period_in_days": period}, nil, nil)
		r.Item = map[string]any{"rotation_period_in_days": period}
		g := KmsGenerator{}
		g.Resources = []terraformutils.Resource{r}
		if err := g.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		if _, ok := r.Item["rotation_period_in_days"]; ok != (period != "0") {
			t.Errorf("period %s: invalid or lost rotation configuration: %v", period, r.Item)
		}
	}
}

func TestKmsGrantFilterReadsOnlyItsKey(t *testing.T) {
	const arn = "arn:aws:kms:us-east-1:123456789012:key/"
	for _, tc := range []struct{ name, state, prefix, filter string }{
		{"bare", "Enabled", "", "kms_grant='K1:G1'"},
		{"ARN", "Enabled", arn, "kms_grant='" + arn + "K1:G1'"},
		{"key", "Enabled", arn, "Type=kms_grant;Name=key_id;Value='" + arn + "K1'"},
		{"disconnected", "Unavailable", arn, "kms_grant='" + arn + "K1:G1'"},
		{"pending import", "PendingImport", arn, "kms_grant='" + arn + "K1:G1'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := discoveryService(func(r *http.Request) (*http.Response, error) {
				op := strings.TrimPrefix(r.Header.Get("X-Amz-Target"), "TrentService.")
				if op == "ListKeys" {
					return securityJSONResponse(200, `{"Keys":[{"KeyId":"K2"},{"KeyId":"K1"}]}`)
				}
				var request struct{ KeyID string }
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.KeyID != "K1" {
					t.Errorf("%s read an unrelated key: %v, %v", op, request, err)
					return securityJSONResponse(403, `{"__type":"AccessDeniedException"}`)
				}
				switch op {
				case "DescribeKey":
					return securityJSONResponse(200, `{"KeyMetadata":{"KeyId":"K1","KeyManager":"CUSTOMER","KeyState":"`+tc.state+`"}}`)
				case "ListGrants":
					return securityJSONResponse(200, `{"Grants":[{"KeyId":"`+tc.prefix+`K1","GrantId":"G1"}]}`)
				}
				return nil, fmt.Errorf("unexpected operation %s", op)
			})
			g := KmsGenerator{AWSService: service}
			if err := g.ParseFilters([]string{tc.filter}); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); err != nil {
				t.Fatal(err)
			}
			g.InitialCleanup()
			if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != tc.prefix+"K1:G1" {
				t.Fatalf("wrong grants: %v", g.Resources)
			}
		})
	}
}

func TestKmsDeniedOrStaleKey(t *testing.T) {
	for _, failed := range []string{"DescribeKey", "ListGrants", "stale"} {
		t.Run(failed, func(t *testing.T) {
			service := discoveryService(func(r *http.Request) (*http.Response, error) {
				op := strings.TrimPrefix(r.Header.Get("X-Amz-Target"), "TrentService.")
				if op == failed {
					return securityJSONResponse(403, `{"__type":"AccessDeniedException","message":"denied"}`)
				}
				switch op {
				case "ListKeys":
					return securityJSONResponse(200, `{"Keys":[{"KeyId":"gone"},{"KeyId":"active"}]}`)
				case "DescribeKey":
					var request struct{ KeyID string }
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
						t.Fatal(err)
					}
					if request.KeyID == "gone" {
						return securityJSONResponse(400, `{"__type":"NotFoundException"}`)
					}
					return securityJSONResponse(200, `{"KeyMetadata":{"KeyId":"active","KeyManager":"CUSTOMER","KeyState":"Enabled"}}`)
				case "ListGrants":
					return securityJSONResponse(200, `{"Grants":[{"KeyId":"arn:aws:kms:us-east-1:123456789012:key/active","GrantId":"grant"}]}`)
				case "ListAliases":
					return securityJSONResponse(200, `{}`)
				default:
					return nil, fmt.Errorf("unexpected operation %s", op)
				}
			})
			g := KmsGenerator{AWSService: service}
			err := g.InitResources()
			if failed != "stale" {
				var apiErr smithy.APIError
				if !errors.As(err, &apiErr) || apiErr.ErrorCode() != "AccessDeniedException" {
					t.Fatalf("lost discovery denial: %v", err)
				}
				return
			}
			if err != nil || len(g.Resources) != 2 || g.Resources[0].InstanceState.ID != "active" ||
				g.Resources[1].InstanceState.ID != "arn:aws:kms:us-east-1:123456789012:key/active:grant" {
				t.Fatalf("unexpected inventory after stale key: %v, %v", g.Resources, err)
			}
		})
	}
}
