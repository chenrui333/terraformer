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

// Scripts, templates and patterns use the same markers as HCL. They stay
// literal, while references that a hook adds to the same service stay live.
func TestTemplateLiteralsSurviveConfiguration(t *testing.T) {
	const text = "${topic(2)} ${VAR:-default} ${ctx.args.id} $${kept} $util.x 100%\n%{COMBINEDAPACHELOG} %{if x} \"${last}\""
	type fields = map[string]any
	block := func(f fields) []any { return []any{f} }
	resource := func(kind, id string, item fields, attrs ...string) terraformutils.Resource {
		state := map[string]string{"id": id}
		for _, attr := range attrs {
			key, value, _ := strings.Cut(attr, "=")
			state[key] = value
		}
		r := terraformutils.NewResource(id, kind, kind, "aws", state, nil, nil)
		r.Item = item
		return r
	}
	const taskARN = "arn:aws:ecs:us-west-2:123456789012:task-definition/web:3"
	for _, tt := range []struct {
		name       string
		service    terraformutils.ServiceGenerator
		resources  []terraformutils.Resource
		references map[string]string // "type.argument" to its evaluated value
	}{
		{"ssm", &SsmGenerator{}, []terraformutils.Resource{
			resource("aws_ssm_document", "doc", fields{"content": text}),
			resource("aws_ssm_maintenance_window", "mw-1", fields{"name": "patch"}),
			resource("aws_ssm_maintenance_window_task", "task", fields{"window_id": "mw-1", "description": text}, "window_id=mw-1"),
		}, map[string]string{"aws_ssm_maintenance_window_task.window_id": "mw-1"}},
		{"iot", &IotGenerator{}, []terraformutils.Resource{
			resource("aws_iot_topic_rule", "rule", fields{"sql": text, "s3": block(fields{"key": text})}),
		}, nil},
		{"codebuild", &CodeBuildGenerator{}, []terraformutils.Resource{
			resource("aws_codebuild_project", "build", fields{"source": block(fields{"buildspec": text})}),
		}, nil},
		{"appsync", &AppSyncGenerator{}, []terraformutils.Resource{
			resource("aws_appsync_resolver", "resolver", fields{"code": text}),
			resource("aws_appsync_function", "function", fields{"request_mapping_template": text}),
		}, nil},
		{"ecs", &EcsGenerator{}, []terraformutils.Resource{
			resource("aws_ecs_task_definition", "web", fields{"container_definitions": text}, "arn="+taskARN),
			resource("aws_ecs_service", "service", fields{"task_definition": taskARN, "name": "web", "cluster": text},
				"task_definition="+taskARN, "name=web", "cluster=main"),
			resource("aws_ecs_task_set", "set", fields{"task_definition": taskARN, "service": "web", "external_id": text},
				"task_definition="+taskARN, "service=web", "cluster=main"),
		}, map[string]string{
			"aws_ecs_service.task_definition": taskARN, "aws_ecs_task_set.task_definition": taskARN, "aws_ecs_task_set.service": "web",
		}},
		{"batch", &BatchGenerator{}, []terraformutils.Resource{
			resource("aws_batch_job_definition", "job", fields{"container_properties": text}),
		}, nil},
		{"lambda", &LambdaGenerator{}, []terraformutils.Resource{
			resource("aws_lambda_function", "worker", fields{"environment": block(fields{"variables": fields{"TEMPLATE": text}})}),
		}, nil},
		{"cloudfront", &CloudFrontGenerator{}, []terraformutils.Resource{
			resource("aws_cloudfront_function", "edge", fields{"code": text}),
			resource("aws_cloudfront_anycast_ip_list", "aip-1", fields{"name": text}),
			resource("aws_cloudfront_distribution", "dist", fields{"anycast_ip_list_id": "aip-1", "comment": text}),
		}, map[string]string{"aws_cloudfront_distribution.anycast_ip_list_id": "aip-1"}},
		{"glue", &GlueGenerator{}, []terraformutils.Resource{
			resource("aws_glue_classifier", "logs", fields{"grok_classifier": block(fields{"grok_pattern": text})}),
		}, nil},
		{"sfn", &SfnGenerator{}, []terraformutils.Resource{
			resource("aws_sfn_state_machine", "machine", fields{"definition": text}),
		}, nil},
		{"appconfig", &AppConfigGenerator{}, []terraformutils.Resource{
			resource("aws_appconfig_hosted_configuration_version", "version", fields{"content": text}),
		}, nil},
		{"config", &ConfigGenerator{}, []terraformutils.Resource{
			resource("aws_config_organization_custom_policy_rule", "rule", fields{"policy_text": text}),
		}, nil},
		{"notifications", &NotificationsGenerator{}, []terraformutils.Resource{
			resource("aws_notifications_event_rule", "event", fields{"event_pattern": text}),
		}, nil},
		{"codecommit", &CodeCommitGenerator{}, []terraformutils.Resource{
			resource("aws_codecommit_approval_rule_template", "approval", fields{"content": text}),
		}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			want := 0
			for _, r := range tt.resources {
				want += countText(r.Item, text)
			}
			tt.service.SetResources(tt.resources)
			if err := tt.service.PostConvertHook(); err != nil {
				t.Fatal(err)
			}
			variables := map[string]cty.Value{}
			for _, r := range tt.service.GetResources() {
				attrs := map[string]cty.Value{}
				for key, value := range r.InstanceState.Attributes {
					attrs[key] = cty.StringVal(value)
				}
				variables[r.InstanceInfo.Type] = cty.ObjectVal(map[string]cty.Value{r.ResourceName: cty.ObjectVal(attrs)})
			}
			out, err := terraformutils.HclPrintResource(tt.service.GetResources(), nil, "hcl", true)
			if err != nil {
				t.Fatal(err)
			}
			file, diags := hclsyntax.ParseConfig(out, "resources.tf", hcl.InitialPos)
			if diags.HasErrors() {
				t.Fatalf("%v\n%s", diags, out)
			}
			got, live := 0, map[string]string{}
			var walk func(string, *hclsyntax.Body)
			walk = func(path string, body *hclsyntax.Body) {
				for name, attr := range body.Attributes {
					value, diags := attr.Expr.Value(&hcl.EvalContext{Variables: variables})
					if diags.HasErrors() {
						t.Fatalf("%v\n%s", diags, out)
					}
					if len(attr.Expr.Variables()) != 0 {
						live[path+"."+name] = value.AsString()
					}
					_ = cty.Walk(value, func(_ cty.Path, v cty.Value) (bool, error) {
						if v.Type() == cty.String && strings.TrimSpace(v.AsString()) == text {
							got++
						}
						return true, nil
					})
				}
				for _, nested := range body.Blocks {
					walk(path+"."+nested.Type, nested.Body)
				}
			}
			for _, b := range file.Body.(*hclsyntax.Body).Blocks {
				walk(b.Labels[0], b.Body)
			}
			if got != want {
				t.Errorf("found the original text %d times, want %d:\n%s", got, want, out)
			}
			if len(live) != len(tt.references) || (len(live) != 0 && !reflect.DeepEqual(live, tt.references)) {
				t.Errorf("live references %v, want %v", live, tt.references)
			}
		})
	}
}

func countText(value any, text string) int {
	n := 0
	switch v := value.(type) {
	case map[string]any:
		for _, field := range v {
			n += countText(field, text)
		}
	case []any:
		for _, field := range v {
			n += countText(field, text)
		}
	case string:
		if v == text {
			n++
		}
	}
	return n
}
