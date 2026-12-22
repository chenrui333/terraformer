// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

// Every service must reproduce the document AWS returned when Terraform
// evaluates the configuration, whatever policy variables it uses.
func TestPolicyVariablesSurviveConfiguration(t *testing.T) {
	document := map[string]any{"Version": "2012-10-17", "Statement": []any{map[string]any{"Resource": []any{
		"${aws:username}", "${aws:PrincipalTag/team}", "${aws:PrincipalTag/cost-center:unit.name}",
		"${aws:ResourceTag/Cost Center}", "${aws:username, 'anonymous'}", "${aws:PrincipalTag/team, 'a/b'}",
		"${*}", "${?}", "${$}", "${s3:prefix}", "${saml:sub}", "${ec2:SourceInstanceARN}",
		"${oidc.eks.us-west-2.amazonaws.com/id/EXAMPLE:sub}", "${accounts.example.test:443/oauth2:aud}",
		"a${aws:userid}b${aws:userid}", "cost$${aws:username}", "%{literal}", "100%", "$", "arn:aws:s3:::plain/*",
	}}}}
	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	policy := string(raw)

	for _, tt := range []struct {
		service terraformutils.ServiceGenerator
		field   string
		kinds   []string
	}{
		{&BackupGenerator{}, "policy", []string{"aws_backup_vault_policy"}},
		{&DynamoDbGenerator{}, "policy", []string{"aws_dynamodb_resource_policy"}},
		{&EcrGenerator{}, "policy", []string{"aws_ecr_repository_policy", "aws_ecr_lifecycle_policy", "aws_ecr_registry_policy"}},
		{&EcrPublicGenerator{}, "policy", []string{"aws_ecrpublic_repository_policy"}},
		{&EfsGenerator{}, "policy", []string{"aws_efs_file_system_policy"}},
		{&EsGenerator{}, "access_policies", []string{"aws_elasticsearch_domain"}},
		{&GlueGenerator{}, "policy", []string{"aws_glue_resource_policy"}},
		{&IamGenerator{}, "policy", []string{"aws_iam_policy", "aws_iam_user_policy", "aws_iam_group_policy", "aws_iam_role_policy"}},
		{&IamGenerator{}, "assume_role_policy", []string{"aws_iam_role"}},
		{&KinesisGenerator{}, "policy", []string{"aws_kinesis_resource_policy"}},
		{&KmsGenerator{}, "policy", []string{"aws_kms_key"}},
		{&MskGenerator{}, "policy", []string{"aws_msk_cluster_policy"}},
		{&OpenSearchGenerator{}, "access_policies", []string{"aws_opensearch_domain"}},
		{&OpenSearchGenerator{}, "access_policies", []string{"aws_opensearch_domain_policy"}},
		{&OpenSearchServerlessGenerator{}, "policy", []string{
			"aws_opensearchserverless_access_policy", "aws_opensearchserverless_security_policy", "aws_opensearchserverless_lifecycle_policy",
		}},
		{&OrganizationGenerator{}, "content", []string{"aws_organizations_policy"}},
		{&RedshiftServerlessGenerator{}, "policy", []string{"aws_redshiftserverless_resource_policy"}},
		{&S3Generator{}, "policy", []string{"aws_s3_bucket_policy"}},
		{&S3ControlGenerator{}, "policy", []string{
			"aws_s3control_access_grants_instance_resource_policy", "aws_s3control_access_point_policy",
			"aws_s3control_object_lambda_access_point_policy",
		}},
		{&S3TablesGenerator{}, "resource_policy", []string{"aws_s3tables_table_bucket_policy", "aws_s3tables_table_policy"}},
		{&SageMakerGenerator{}, "resource_policy", []string{"aws_sagemaker_model_package_group_policy"}},
		{&SecretsManagerGenerator{}, "policy", []string{"aws_secretsmanager_secret_policy"}},
		{&SesV2Generator{}, "policy", []string{"aws_sesv2_email_identity_policy"}},
		{&SnsGenerator{}, "policy", []string{"aws_sns_topic", "aws_sns_topic_data_protection_policy"}},
		{&SnsGenerator{}, "policy", []string{"aws_sns_topic_policy"}},
		{&SqsGenerator{}, "policy", []string{"aws_sqs_queue_policy"}},
		{&SSOAdminGenerator{}, "inline_policy", []string{"aws_ssoadmin_permission_set_inline_policy"}},
		{&VpcEndpointGenerator{}, "policy", []string{"aws_vpc_endpoint"}},
		{&VPCLatticeGenerator{}, "policy", []string{"aws_vpclattice_auth_policy", "aws_vpclattice_resource_policy"}},
	} {
		var resources []terraformutils.Resource
		for _, kind := range tt.kinds {
			r := terraformutils.NewResource(kind, "test", kind, "aws", map[string]string{tt.field: policy}, nil, nil)
			r.Item = map[string]any{tt.field: policy}
			resources = append(resources, r)
		}
		tt.service.SetResources(resources)
		if err := tt.service.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		for _, r := range tt.service.GetResources() {
			t.Run(r.InstanceInfo.Type, func(t *testing.T) {
				// Terraformer adds references after the hook. They stay live.
				r.Item["reference"] = "${aws_example.parent.id}"
				attrs := evaluateResource(t, r)
				var got map[string]any
				if err := json.Unmarshal([]byte(attrs[tt.field]), &got); err != nil {
					t.Fatalf("%v: %q", err, attrs[tt.field])
				}
				if !reflect.DeepEqual(got, document) {
					t.Errorf("policy changed:\ngot  %v\nwant %v", got, document)
				}
				if attrs["reference"] != "parent-id" {
					t.Errorf("reference evaluated to %q", attrs["reference"])
				}
				if r.InstanceState.Attributes[tt.field] != policy {
					t.Error("escaped provider state")
				}
			})
		}
	}
}

func evaluateResource(t *testing.T, r terraformutils.Resource) map[string]string {
	t.Helper()
	out, err := terraformutils.HclPrintResource([]terraformutils.Resource{r}, nil, "hcl", true)
	if err != nil {
		t.Fatal(err)
	}
	file, diags := hclsyntax.ParseConfig(out, "resource.tf", hcl.InitialPos)
	if diags.HasErrors() {
		t.Fatalf("%v\n%s", diags, out)
	}
	scope := &hcl.EvalContext{Variables: map[string]cty.Value{"aws_example": cty.ObjectVal(map[string]cty.Value{
		"parent": cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("parent-id")}),
	})}}
	values := map[string]string{}
	for name, attr := range file.Body.(*hclsyntax.Body).Blocks[0].Body.Attributes {
		value, diags := attr.Expr.Value(scope)
		if diags.HasErrors() {
			t.Fatalf("%v\n%s", diags, out)
		}
		values[name] = strings.TrimSpace(value.AsString())
	}
	return values
}
