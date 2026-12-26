// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestInventoryIdentityRoleTrust(t *testing.T) {
	const issuer = "arn:aws:iam::123456789012:oidc-provider/issuer.example/id/abc"
	const role = "arn:aws:iam::111111111111:role/team/Remote"
	const policy = `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"sts:AssumeRole","Principal":{"AWS":"` + role + `"},"Condition":{"StringEquals":{"sts:ExternalId":"not-for-output%"}}},{"Effect":"Allow","Action":"sts:AssumeRoleWithWebIdentity","Principal":{"Federated":"` + issuer + `"}},{"Effect":"Deny","Principal":{"AWS":"arn:aws:iam::123456789012:role/not-for-output"}}]}`
	for _, doc := range []string{policy, url.PathEscape(policy)} {
		c := identityFixture(t, "aws_iam_role", func(r *http.Request) (*http.Response, error) {
			if r.FormValue("Action") != "ListRoles" {
				t.Fatal("unexpected permission")
			}
			return iamDiscoveryResponse("ListRoles", `<Roles><member><Arn>arn:aws:iam::123456789012:role/App</Arn><RoleName>App</RoleName><Path>/</Path><AssumeRolePolicyDocument>`+doc+`</AssumeRolePolicyDocument></member></Roles>`)
		})
		if c.Status != inventory.Complete || len(c.Resources) != 1 {
			t.Fatal(c)
		}
		r := c.Resources[0]
		if !slices.Equal(r.Dependencies, []string{role, issuer}) || !slices.Equal(r.Links, []inventory.Link{
			{Type: "aws_iam_openid_connect_provider", ID: issuer, Region: "global", Account: "123456789012", Relation: "trust_principal"},
			{Type: "aws_iam_role", ID: "Remote", Region: "global", Account: "111111111111", Relation: "trust_principal"},
		}) {
			t.Fatal(r)
		}
	}
}

func TestInventoryIdentityRDSManagedSecrets(t *testing.T) {
	const prefix = "arn:aws:secretsmanager:us-east-1:123456789012:secret:"
	const cluster = "rds!cluster-033d7456-2c96-450d-9d48-f5de3025e51c"
	const instance = "rds!db-838327a6-1b13-47f3-a968-22709b9fe721"
	c := identityFixture(t, "aws_secretsmanager_secret", func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.Header.Get("X-Amz-Target"), ".ListSecrets") {
			t.Fatal("expected only secret metadata")
		}
		return identityJSON(200, `{"SecretList":[
			{"ARN":"`+prefix+cluster+`-xmJRDx","Name":"`+cluster+`","OwningService":"rds"},
			{"ARN":"`+prefix+instance+`-xy123Z","Name":"`+instance+`"},
			{"ARN":"`+prefix+`user/app-abc123","Name":"user/app"}
		]}`)
	})
	if c.Status != inventory.Complete || len(c.Resources) != 3 {
		t.Fatal(c)
	}
	for i, id := range []string{cluster + "-xmJRDx", instance + "-xy123Z", "user/app-abc123"} {
		want := "external"
		if i == 2 {
			want = "account"
		}
		if r := c.Resources[i]; r.ID != prefix+id || r.Ownership != want {
			t.Fatal(r)
		}
	}
}

func TestInventoryIdentitySecretRelationships(t *testing.T) {
	const secret = "arn:aws:secretsmanager:us-east-1:123456789012:secret:app/key-abc123"
	calls := 0
	c := identityFixture(t, "aws_secretsmanager_secret", func(r *http.Request) (*http.Response, error) {
		calls++
		var input struct {
			NextToken              string
			IncludePlannedDeletion bool
		}
		if !strings.HasSuffix(r.Header.Get("X-Amz-Target"), ".ListSecrets") || json.NewDecoder(r.Body).Decode(&input) != nil || !input.IncludePlannedDeletion {
			t.Fatal("unexpected secret read")
		}
		if calls == 1 {
			return identityJSON(200, `{"SecretList":[],"NextToken":"more"}`)
		}
		if calls != 2 || input.NextToken != "more" {
			t.Fatal("lost secret cursor")
		}
		return identityJSON(200, `{"SecretList":[{"ARN":"`+secret+`","Name":"app/key","PrimaryRegion":"us-west-2","KmsKeyId":"alias/app","RotationLambdaARN":"arn:aws:lambda:us-east-1:111111111111:function:Rotate","ExternalSecretRotationRoleArn":"arn:aws:iam::123456789012:role/team/App","ExternalSecretRotationMetadata":[{"Key":"not-for-output","Value":"not-for-output"}],"SecretVersionsToStages":{"not-for-output":["not-for-output"]}}]}`)
	})
	if c.Status != inventory.Complete || len(c.Resources) != 1 {
		t.Fatal(c)
	}
	r := c.Resources[0]
	if r.Ownership != "external" || !slices.Equal(r.Evidence, []string{"regional-replica"}) || !slices.Equal(r.Links, []inventory.Link{
		{Relation: "encryption_key", Type: "aws_kms_alias", ID: "alias/app"},
		{Relation: "primary_secret", Type: c.Type, ID: strings.Replace(secret, "us-east-1", "us-west-2", 1), Region: "us-west-2"},
		{Relation: "rotation_function", Type: "aws_lambda_function", ID: "Rotate", Account: "111111111111", Region: "us-east-1"},
		{Relation: "rotation_role", Type: "aws_iam_role", ID: "App", Account: "123456789012", Region: "global"},
	}) {
		t.Fatal(r)
	}
}

func TestInventoryIdentityKMSReplica(t *testing.T) {
	const id = "mrk-0123456789abcdef0123456789abcdef"
	const key = "arn:aws:kms:us-east-1:123456789012:key/" + id
	for _, account := range []string{"123456789012", "111111111111"} {
		c := identityFixture(t, "aws_kms_key", func(r *http.Request) (*http.Response, error) {
			switch r.Header.Get("X-Amz-Target") {
			case "TrentService.ListKeys":
				return identityJSON(200, `{"Keys":[{"KeyArn":"`+key+`","KeyId":"`+id+`"}]}`)
			case "TrentService.DescribeKey":
				return identityJSON(200, `{"KeyMetadata":{"KeyId":"`+id+`","Arn":"`+key+`","AWSAccountId":"123456789012","KeyManager":"CUSTOMER","MultiRegion":true,"MultiRegionConfiguration":{"MultiRegionKeyType":"REPLICA","PrimaryKey":{"Region":"us-west-2","Arn":"arn:aws:kms:us-west-2:`+account+`:key/`+id+`"}}}}`)
			default:
				t.Fatal("unexpected KMS operation")
				return nil, nil
			}
		})
		if len(c.Resources) != 1 || c.Resources[0].Ownership != "unknown" {
			t.Fatal(c)
		}
		links := c.Resources[0].Links
		if account == "123456789012" {
			if c.Status != inventory.Complete || !slices.Equal(links, []inventory.Link{{Type: c.Type, ID: id, Region: "us-west-2", Relation: "primary_key"}}) {
				t.Fatal(c)
			}
		} else if c.Status != inventory.Incomplete || len(links) != 0 {
			t.Fatal(c)
		}
	}
}

func TestInventoryIdentitySecretControllers(t *testing.T) {
	const prefix = "arn:aws:secretsmanager:us-east-1:123456789012:secret:"
	for _, tc := range []struct {
		name, fields, ownership string
		evidence                []string
	}{
		{"tags not reported", ``, "account", []string{"caller-account"}},
		{"untagged", `,"Tags":[]`, "account", []string{"caller-account", inventory.TagsInspected}},
		{"other tags", `,"Tags":[{"Key":"team","Value":"not-for-output"}]`, "account", []string{"caller-account", inventory.TagsInspected}},
		{"External Secrets", `,"Tags":[{"Key":"managed-by","Value":"external-secrets"},{"Key":"team","Value":"not-for-output"}]`, "external", []string{"external-secrets-tag"}},
		{"CloudFormation", `,"Tags":[{"Key":"aws:cloudformation:stack-name","Value":"not-for-output"}]`, "external", []string{"cloudformation-stack-tag"}},
		{"owning service", `,"OwningService":"rds","Tags":[]`, "external", []string{"provider-managed"}},
		{"pending deletion", `,"DeletedDate":1767225600,"Tags":[]`, "unknown", []string{"pending-deletion"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := identityFixture(t, "aws_secretsmanager_secret", func(*http.Request) (*http.Response, error) {
				return identityJSON(200, `{"SecretList":[{"ARN":"`+prefix+`team/db-abc123","Name":"team/db"`+tc.fields+`}]}`)
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Ownership != tc.ownership || !slices.Equal(c.Resources[0].Evidence, tc.evidence) {
				t.Fatal(c)
			}
		})
	}
}
