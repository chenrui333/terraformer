//go:build !tfm_select || !tfm_aws || !tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

const ecrInventoryRepo = `{"registryId":"123456789012","repositoryName":"team/api__v1--test","repositoryArn":"arn:aws:ecr:us-east-1:123456789012:repository/team/api__v1--test","imageTagMutability":"IMMUTABLE","imageScanningConfiguration":{"scanOnPush":false},"encryptionConfiguration":{"encryptionType":"KMS","kmsKey":"arn:aws:kms:us-east-1:123456789012:key/12345678-1234-1234-1234-123456789012"},"imageTagMutabilityExclusionFilters":[{"filter":"private-response"}]}`

func TestInventoryECR(t *testing.T) {
	for _, kind := range []string{"aws_ecr_repository", "aws_ecr_lifecycle_policy"} {
		t.Run(kind, func(t *testing.T) {
			c := computeFixture(t, kind, func(r *http.Request) (*http.Response, error) {
				var req struct{ RegistryID, RepositoryName, NextToken string }
				if json.NewDecoder(r.Body).Decode(&req) != nil || req.RegistryID != "123456789012" {
					t.Fatal("missing registry scope")
				}
				switch arnLastSegment(r.Header.Get("X-Amz-Target"), ".") {
				case "DescribeRepositories":
					if req.NextToken == "more" {
						return discoveryXML(200, `{"repositories":[`+ecrInventoryRepo+`]}`)
					}
					return discoveryXML(200, `{"repositories":[],"nextToken":"more"}`)
				case "GetLifecyclePolicy":
					if kind == "aws_ecr_lifecycle_policy" && req.RepositoryName == "team/api__v1--test" {
						return discoveryXML(200, `{"registryId":"123456789012","repositoryName":"team/api__v1--test","lifecyclePolicyText":"{\"rules\":[{\"rulePriority\":1,\"description\":\"private-response\"},{\"rulePriority\":2}]}"}`)
					}
				}
				t.Fatal("unexpected ECR operation or parent")
				return nil, nil
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].ID != "team/api__v1--test" {
				t.Fatal(c)
			}
			item := c.Resources[0]
			if kind == "aws_ecr_repository" {
				if item.Config["scan_on_push"] != "false" || item.Config["image_tag_mutability"] != "IMMUTABLE" || item.Config["encryption_type"] != "KMS" || !slices.Contains(item.Links, inventory.Link{Relation: "encryption_key", Type: "aws_kms_key", ID: "12345678-1234-1234-1234-123456789012", Account: "123456789012", Region: "us-east-1"}) {
					t.Fatal(item)
				}
			} else if item.Config["rule_count"] != "2" || !slices.Contains(item.Links, inventory.Link{Relation: "repository", Type: "aws_ecr_repository", ID: item.ID}) {
				t.Fatal(item)
			}
		})
	}
}

func TestInventoryECRRejectsForeignKeyScope(t *testing.T) {
	for _, scope := range []string{"arn:aws-cn:kms:us-east-1:", "arn:aws:kms:us-west-2:"} {
		c := computeFixture(t, "aws_ecr_repository", func(*http.Request) (*http.Response, error) {
			repo := strings.Replace(ecrInventoryRepo, "arn:aws:kms:us-east-1:", scope, 1)
			return discoveryXML(200, `{"repositories":[`+repo+`]}`)
		})
		if c.Status != inventory.Incomplete || len(c.Resources) != 0 {
			t.Fatalf("accepted KMS scope %s: %+v", scope, c)
		}
	}
}

func TestInventoryECRLifecycleAbsence(t *testing.T) {
	for _, tc := range []struct{ mode, want string }{
		{"LifecyclePolicyNotFoundException", inventory.Complete},
		{"RepositoryNotFoundException", inventory.Incomplete},
		{"AccessDeniedException", inventory.Incomplete},
		{"wrong-repository", inventory.Incomplete},
		{"bad-document", inventory.Incomplete},
		{"wrong-partition", inventory.Incomplete},
		{"repeated-repository", inventory.Incomplete},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			c := computeFixture(t, "aws_ecr_lifecycle_policy", func(r *http.Request) (*http.Response, error) {
				switch arnLastSegment(r.Header.Get("X-Amz-Target"), ".") {
				case "DescribeRepositories":
					switch tc.mode {
					case "wrong-partition":
						return discoveryXML(200, `{"repositories":[{"registryId":"123456789012","repositoryName":"app","repositoryArn":"arn:aws-cn:ecr:us-east-1:123456789012:repository/app"}]}`)
					case "repeated-repository":
						return discoveryXML(200, `{"repositories":[`+ecrInventoryRepo+`,`+ecrInventoryRepo+`]}`)
					}
					return discoveryXML(200, `{"repositories":[`+ecrInventoryRepo+`]}`)
				case "GetLifecyclePolicy":
					switch tc.mode {
					case "wrong-partition":
						t.Fatal("read an unverified parent")
					case "wrong-repository":
						return discoveryXML(200, `{"registryId":"123456789012","repositoryName":"other","lifecyclePolicyText":"{\"rules\":[{\"rulePriority\":1}]}"}`)
					case "bad-document":
						return discoveryXML(200, `{"registryId":"123456789012","repositoryName":"team/api__v1--test","lifecyclePolicyText":"private-response"}`)
					case "repeated-repository":
						return discoveryXML(400, `{"__type":"LifecyclePolicyNotFoundException"}`)
					}
					return discoveryXML(400, `{"__type":"`+tc.mode+`","message":"private-response"}`)
				}
				t.Fatal("unexpected ECR operation")
				return nil, nil
			})
			if c.Status != tc.want || len(c.Resources) != 0 || c.Permission != "" {
				t.Fatal(c)
			}
		})
	}
}
