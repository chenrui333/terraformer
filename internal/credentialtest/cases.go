// SPDX-License-Identifier: Apache-2.0

package credentialtest

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/credentials"
	"github.com/chenrui333/terraformer/terraformutils"
)

// ID is the resource ID of every generated case.
const ID = "requested"

const databaseURL = "https://app:" + Canary + "@db.example.com/orders"

type (
	object = map[string]any
	blocks = []any
)

// conditional has examples for the rules that the decision table does not
// describe alone. A new rule needs one of each here, or RuleCases fails.
var conditional = map[string]struct{ unsafe, safe []object }{
	"auth0_log_stream": {
		unsafe: []object{{"sink": blocks{object{"http_custom_headers": blocks{object{"header": "X-Key", "value": Canary}}}}}},
		safe:   []object{{"sink": blocks{object{"http_custom_headers": blocks{object{"header": "Accept", "value": "text/plain"}}}}}},
	},
	"aws_api_gateway_integration": {
		unsafe: []object{{"request_parameters": object{"integration.request.header.X-Api-Key": "'" + Canary + "'"}}},
		safe:   []object{{"request_parameters": object{"integration.request.header.X-Api-Key": "method.request.header.X-Api-Key"}}},
	},
	"aws_api_gateway_stage": {
		unsafe: []object{{"variables": object{"dbPassword": Canary}}, {"canary_settings": blocks{object{"stage_variable_overrides": object{"api_key": Canary}}}}, {"variables": object{"db": databaseURL}}},
		safe:   []object{{"variables": object{"dbPasswordArn": "arn:aws:secretsmanager:us-east-1:123456789012:secret:db", "backend": "blue"}}}, //nolint:gosec // an ARN
	},
	"aws_apigatewayv2_integration": {
		unsafe: []object{{"request_parameters": object{"append:header.Authorization": Canary}}},
		safe:   []object{{"request_parameters": object{"append:header.Authorization": "$request.header.Token"}}},
	},
	"aws_apigatewayv2_stage": {
		unsafe: []object{{"stage_variables": object{"token": Canary}}},
		safe:   []object{{"stage_variables": object{"backend": "blue"}}},
	},
	"aws_appsync_api_key": {unsafe: []object{{"id": Canary}}},
	"aws_athena_data_catalog": {
		unsafe: []object{{"parameters": object{"connection-password": Canary}}},
		safe:   []object{{"parameters": object{"function": "arn:aws:lambda:us-east-1:123456789012:function:catalog"}}},
	},
	"aws_cloudwatch_event_api_destination": {
		unsafe: []object{{"invocation_endpoint": "https://hooks.slack.com/services/" + Canary}},
		safe:   []object{{"invocation_endpoint": "https://api.example.com/v1/customers/*"}},
	},
	"aws_cloudwatch_event_target": {
		unsafe: []object{{"http_target": blocks{object{"header_parameters": object{"X-Token": Canary}}}}, {"http_target": blocks{object{"path_parameter_values": blocks{"0123456789abcdef" + Canary}}}}},
		safe:   []object{{"http_target": blocks{object{"header_parameters": object{"X-Team": "ops"}, "path_parameter_values": blocks{"orders"}}}}},
	},
	"aws_codepipeline_webhook": {
		unsafe: []object{{"authentication": "GITHUB_HMAC"}},
		safe:   []object{{"authentication": "IP", "authentication_configuration": blocks{object{"allowed_ip_range": "192.0.2.0/24"}}}},
	},
	"aws_cognito_identity_provider": {
		unsafe: []object{{"provider_type": "Google"}},
		safe:   []object{{"provider_type": "SAML", "provider_details": object{"MetadataURL": "https://idp.example.com/metadata"}}},
	},
	"azurerm_data_factory_linked_service_azure_blob_storage": {
		unsafe: []object{{"service_endpoint": "https://a.blob.core.windows.net/?sig=" + Canary}},
		safe:   []object{{"service_endpoint": "https://a.blob.core.windows.net/", "use_managed_identity": true}},
	},
	"cloudflare_healthcheck": {
		unsafe: []object{{"http_config": object{"header": object{"X-Key": blocks{Canary}}}}},
		safe:   []object{{"http_config": object{"header": object{"Host": blocks{"example.com"}}}}},
	},
	"cloudflare_load_balancer_monitor": {
		unsafe: []object{{"header": object{"X-Key": blocks{Canary}}}},
		safe:   []object{{"header": object{"Host": blocks{"example.com"}}}},
	},
	"google_cloud_scheduler_job": {
		unsafe: []object{{"http_target": blocks{object{"headers": object{"Authorization": Canary}}}}},
		safe: []object{
			{"http_target": blocks{object{"uri": "https://example.com/run?job=daily", "headers": object{"Content-Type": "application/json"}}}},
			{"app_engine_http_target": blocks{object{"headers": object{"X-Forwarded-Proto": "https"}}}},
		},
	},
	"google_monitoring_uptime_check_config": {
		unsafe: []object{
			{"http_check": blocks{object{"headers": object{"Authorization": Canary}}}},
			{"http_check": blocks{object{"headers": object{"Authorization": "******"}, "mask_headers": true}}},
			{"http_check": blocks{object{"headers": object{"Host": "******"}, "mask_headers": true}}},
			{"http_check": blocks{object{"path": "/health?token=" + Canary}}},
		},
		safe: []object{{"http_check": blocks{object{"headers": object{"Host": "example.com"}}}}},
	},
	"okta_event_hook": {
		unsafe: []object{{"headers": blocks{object{"key": "X-Key", "value": Canary}}}, {"auth": object{"type": "HEADER", "key": "Authorization"}}},
		safe:   []object{{"channel": object{"uri": "https://example.com/events"}, "auth": object{}, "headers": blocks{}}, {"headers": blocks{object{"key": "Accept", "value": "text/plain"}}}},
	},
	"aws_glue_connection": {
		unsafe: []object{
			{"connection_properties": object{"PASSWORD": Canary}},
			{"connection_properties": object{"JDBC_CONNECTION_URL": "jdbc:sqlserver://db;user=a;pwd=" + Canary}},
			{"connection_properties": object{"JDBC_CONNECTION_URL": "jdbc:mysql://db/app?user=a&pass=" + Canary}},
			{"connection_properties": object{"JDBC_CONNECTION_URL": "jdbc:oracle:thin:app/" + Canary + "@db:1521/orders"}},
			{"connection_properties": object{"CONNECTION_URL": "mongodb://app:" + Canary + "@db/app"}},
			{"athena_properties": object{"url": "mongodb+srv://app:" + Canary + "@db/app"}},
			{"authentication_configuration": blocks{object{"authentication_type": "BASIC"}}},
		},
		safe: []object{
			{"connection_properties": object{"JDBC_CONNECTION_URL": "jdbc:postgresql://db.example.com:5432/orders?user=app&sslmode=require", "JDBC_ENFORCE_SSL": "true"}},
			{"connection_properties": object{"SECRET_ID": "prod/orders"}},
			{"connection_properties": object{"KAFKA_BOOTSTRAP_SERVERS": "b1.example.com:9094", "KAFKA_SSL_ENABLED": "true"}},
			{"connection_properties": object{"JDBC_CONNECTION_URL": "jdbc:oracle:thin://@db.example.com:1521/orders"}},
		},
	},
	"aws_lb_listener_rule": {
		unsafe: []object{{"action": blocks{object{"type": "authenticate-oidc", "order": 1}}}},
		safe:   []object{{"action": blocks{object{"type": "forward", "target_group_arn": "arn"}}}},
	},
	"aws_mwaa_environment": {
		unsafe: []object{{"airflow_configuration_options": object{"smtp.smtp_password": Canary}}, {"airflow_configuration_options": object{"core.home": databaseURL}}, {"airflow_configuration_options": object{"secrets.backend_kwargs": `{"token":"` + Canary + `"}`}}},
		safe:   []object{{"airflow_configuration_options": object{"core.parallelism": "8", "smtp.smtp_password_secret": "smtp", "secrets.backend_kwargs": `{"connections_prefix":"airflow"}`}}},
	},
	"aws_pipes_pipe": {
		unsafe: []object{{"target_parameters": blocks{object{"http_parameters": blocks{object{"query_string_parameters": object{"apiKey": Canary}}}}}}},
		safe:   []object{{"enrichment_parameters": blocks{object{"http_parameters": blocks{object{"header_parameters": object{"X-Team": "ops"}}}}}}},
	},
	"aws_sagemaker_workforce": {
		unsafe: []object{{"oidc_config": blocks{object{"client_id": "app"}}}},
		safe:   []object{{"cognito_config": blocks{object{"client_id": "app"}}}},
	},
	"aws_sns_topic_subscription": {
		unsafe: []object{{"protocol": "https", "endpoint": "https://alerts.example.com/sns?apiKey=" + Canary}},
		safe:   []object{{"protocol": "https", "endpoint": "https://alerts.example.com/hooks/sns"}, {"protocol": "sqs", "endpoint": "arn:aws:sqs:us-east-1:123456789012:0123456789abcdef"}},
	},
	"aws_ssm_parameter": {
		unsafe: []object{{"type": "SecureString", "value": Canary}, {"value": Canary}, {"type": "String", "value": databaseURL}},
		safe:   []object{{"type": "String", "value": "blue"}, {"type": "StringList", "value": "a,b"}, {"type": "String", "value": "https://app:${PASSWORD}@db.example.com"}, {"type": "String", "value": "https://app:$${PASSWORD}@db.example.com"}},
	},
	"aws_verifiedaccess_trust_provider": {
		unsafe: []object{{"oidc_options": blocks{object{"client_id": "app"}}}, {"native_application_oidc_options": blocks{object{"client_id": "app"}}}},
		safe:   []object{{"trust_provider_type": "device", "oidc_options": blocks{}}},
	},
	"azurerm_container_registry_webhook": {
		unsafe: []object{{"service_uri": "https://ci.example.com", "custom_headers": object{"Authorization": Canary}}, {"service_uri": "https://ci.example.com?code=" + Canary}},
		safe:   []object{{"service_uri": "https://ci.example.com/hook"}},
	},
	"azurerm_data_factory_linked_service_snowflake":  linkedService,
	"azurerm_data_factory_linked_service_sql_server": linkedService,
	"azurerm_data_factory_linked_service_synapse":    linkedService,
	"cloudflare_pages_project": {
		unsafe: []object{{"deployment_configs": object{"production": object{"env_vars": object{"KEY": object{"type": "secret_text"}}}}}},
		safe:   []object{{"deployment_configs": object{"preview": object{"env_vars": object{"MODE": object{"type": "plain_text", "value": "dev"}}}}}},
	},
	"cloudflare_zero_trust_access_application": {
		unsafe: []object{{"scim_config": object{"authentication": object{"scheme": "httpbasic"}}}},
		safe:   []object{{"scim_config": object{"remote_uri": "https://scim.example.com"}}},
	},
	"tencentcloud_cdn_domain": {
		unsafe: []object{
			{"https_config": blocks{object{"https_switch": "on", "verify_client": "on", "server_certificate_config": blocks{object{"certificate_id": "one"}}}}},
			{"https_config": blocks{object{"https_switch": "on", "server_certificate_config": blocks{object{"certificate_id": "one", "private_key": Canary}}}}},
			{"https_config": blocks{object{"https_switch": "off", "client_certificate_config": blocks{object{"certificate_name": "ca"}}}}},
			{"https_config": blocks{object{"https_switch": "on", "verify_client": "off"}}},
			{"https_config": blocks{object{"https_switch": "off", "server_certificate_config": blocks{object{"certificate_name": "shop"}}}}},
		},
		safe: []object{
			{"https_config": blocks{object{"https_switch": "on", "verify_client": "off", "server_certificate_config": blocks{object{"certificate_id": "one", "message": "shop"}}}}},
			{"https_config": blocks{object{"https_switch": "off", "verify_client": "off"}}},
		},
	},
	"datadog_integration_aws_account": {
		unsafe: []object{{"auth_config": object{"aws_auth_config_keys": object{"access_key_id": "id"}}}},
		safe:   []object{{"auth_config": object{"aws_auth_config_role": object{"role_name": "datadog"}}}},
	},
	"datadog_synthetics_test": {
		unsafe: synthetics(Canary, "Bearer "+Canary),
		safe:   append(synthetics("{{ PASSWORD }}", "Bearer {{ TOKEN }}"), object{"request_headers": object{"Accept": "text/plain"}}),
	},
	"fastly_service_compute": fastlyService,
	"fastly_service_vcl":     fastlyService,
	"github_organization_webhook": {
		unsafe: []object{{"configuration": blocks{object{"url": "https://hooks.slack.com/services/" + Canary}}}, {"configuration": blocks{object{"url": "https://ci.example.com/hook?token=" + Canary}}}},
		safe:   []object{{"configuration": blocks{object{"url": "https://ci.example.com/github-webhook/", "content_type": "json"}}}},
	},
	"github_repository_webhook": {
		unsafe: []object{{"configuration": blocks{object{"url": "https://user:" + Canary + "@ci.example.com/hook"}}}},
		safe:   []object{{"configuration": blocks{object{"url": "https://ci.example.com/github-webhook/", "content_type": "json"}}}},
	},
	"ibm_cd_tekton_pipeline_property":         tektonProperty,
	"ibm_cd_tekton_pipeline_trigger_property": tektonProperty,
	"ibm_cd_tekton_pipeline_trigger": {
		unsafe: []object{{"secret": blocks{object{"type": "token_matches", "value": "hash:" + Canary}}}},
		safe:   []object{{"secret": blocks{object{"type": "token_matches", "value": "{vault::secrets.group.name}"}}}},
	},
	"kubernetes_secret": {
		unsafe: []object{{"data": object{"password": Canary}}, {"binary_data": object{"key": Canary}}},
		safe:   []object{{"type": "Opaque", "data": object{}}},
	},
	"logzio_endpoint": {
		unsafe: []object{{"custom": blocks{object{"url": "https://alerts.example.com", "headers": "X-Token=" + Canary}}}, {"custom": blocks{object{"url": "https://alerts.example.com/?key=" + Canary}}}},
		safe:   []object{{"custom": blocks{object{"url": "https://alerts.example.com/events", "headers": "Content-Type=application/json"}}}},
	},
	"mackerel_monitor": {
		unsafe: []object{{"external": blocks{object{"headers": object{"Authorization": Canary}}}}},
		safe:   []object{{"external": blocks{object{"headers": object{"Cache-Control": "no-cache"}}}}},
	},
}

type examples = struct{ unsafe, safe []object }

var (
	keyVault      = blocks{object{"linked_service_name": "vault", "secret_name": "password"}}
	linkedService = examples{
		unsafe: []object{{"connection_string": "Data Source=db;Password=" + Canary}, {"connection_string": "Data Source=db;User ID=app"}, {"name": "hidden"}},
		safe:   []object{{"connection_string": "Data Source=db;User ID=app", "key_vault_password": keyVault}, {"connection_string": "Integrated Security=True;Data Source=db"}},
	}
	fastlyService = examples{
		unsafe: []object{
			{"logging_s3": blocks{object{"name": "logs"}}}, {"logging_datadog": blocks{object{"name": "logs"}}},
			{"logging_https": blocks{object{"name": "logs", "url": "https://logs.example.com/?key=" + Canary}}}, {"logging_https": blocks{object{"name": "logs", "header_value": Canary}}},
		},
		safe: []object{{"logging_s3": blocks{object{"name": "logs", "s3_iam_role": "role"}}, "logging_https": blocks{object{"name": "logs", "url": "https://logs.example.com/"}}}},
	}
	tektonProperty = examples{
		unsafe: []object{{"type": "secure", "value": "hash:" + Canary}},
		safe:   []object{{"type": "text", "value": "hash:value"}, {"type": "secure", "value": "ref://secrets-manager.eu-de.Default.main/default/name"}},
	}
)

// synthetics puts a login in each place where a test can have one.
func synthetics(password, header string) []object {
	var items []object
	for _, step := range []bool{false, true} {
		add := func(item object) {
			if step {
				item = object{"api_step": blocks{object{"name": "first"}, item}}
			}
			items = append(items, item)
		}
		for _, field := range []string{"access_key", "client_secret", "password", "secret", "secret_key", "session_token"} {
			add(object{"request_basicauth": blocks{object{field: password}}})
		}
		add(object{"request_headers": object{"Authorization": header}})
		add(object{"request_metadata": object{"Authorization": header}})
		add(object{"request_proxy": blocks{object{"url": "https://proxy.example.com", "headers": object{"Authorization": header}}}})
	}
	return items
}

// A RuleCase is one resource that an import must skip, clear or keep.
type RuleCase struct {
	Name, Type                  string
	Item                        map[string]any
	Skipped, Cleared, OnRequest bool
}

// RuleCases covers every rule for credentials: one case for each path in the
// decision table, and the examples of the rules that have a condition.
func RuleCases(t testing.TB) []RuleCase {
	t.Helper()
	var cases []RuleCase
	for _, kind := range credentials.Kinds() {
		rule := credentials.For(kind)
		if !rule.Applies() {
			continue
		}
		add := func(name string, item object, skipped, cleared bool) {
			cases = append(cases, RuleCase{kind + " " + name, kind, item, skipped, cleared, rule.OnRequest()})
		}
		for _, path := range rule.Skipped() {
			add(path, at(path, Canary), true, false)
		}
		for _, path := range rule.Cleared() {
			add(path, at(path, Canary), false, true)
			if parent, attribute, ok := strings.Cut(path, ".*."); ok {
				entry := at(attribute, Canary)
				for _, key := range []string{"eu.prod", "2024", "1.2"} {
					add(path+" with key "+key, at(parent, object{key: entry}), false, true)
				}
				add(path+" in an older list", at(parent, blocks{entry}), false, true)
			}
		}
		for _, path := range rule.NotSecret() {
			add(path+" ordinary", at(path, "ordinary"), false, false)
			add(path+" with a key", at(path, "-----BEGIN PRIVATE KEY-----"+Canary), true, false)
		}
		tools := strings.HasPrefix(kind, "ibm_cd_toolchain_tool_")
		own := conditional[kind]
		checked, exact := rule.Checked()
		for _, path := range checked {
			switch {
			case tools:
				add(path, at(path, "hash:"+Canary), true, false)
				add(path+" reference", at(path, "{vault::secrets.group.name}"), false, false)
			case !exact:
				add(path, at(path, "-----BEGIN PRIVATE KEY-----"+Canary), true, false)
			case !slices.ContainsFunc(own.unsafe, func(item object) bool { return hasPath(item, strings.Split(path, ".")) }):
				t.Errorf("%s: no unsafe example has the checked argument %s", kind, path)
			}
		}
		if rule.Conditional() && !tools && (len(own.unsafe) == 0 || len(own.safe) == 0 && !rule.SecretID()) {
			t.Errorf("%s: add an unsafe and a safe example to credentialtest", kind)
		}
		for i, item := range own.unsafe {
			add(fmt.Sprintf("unsafe %d", i), item, true, false)
		}
		for i, item := range own.safe {
			add(fmt.Sprintf("safe %d", i), item, false, false)
		}
	}
	for kind := range conditional {
		if !credentials.For(kind).Applies() {
			t.Errorf("%s: examples without a rule", kind)
		}
	}
	return cases
}

// Values returns resources of every rule with text that a hook may rewrite, or
// that looks like a credential to some checks only. It does not say which ones
// an import keeps.
func Values() []RuleCase {
	var cases []RuleCase
	for _, kind := range credentials.Kinds() {
		rule := credentials.For(kind)
		checked, _ := rule.Checked()
		paths := slices.Concat(rule.Skipped(), rule.Cleared(), checked, rule.NotSecret(), credentials.ConditionPaths()[kind])
		slices.Sort(paths)
		for _, path := range slices.Compact(paths) {
			for i, text := range []string{
				"ordinary", "", "https://app:${PASSWORD}@db.example.com", "https://app:$${PASSWORD}@db.example.com", "https://app:$$${PASSWORD}@db.example.com",
				"https://app:%{if true}x%{endif}@db.example.com", "https://app:%{x}@db.example.com", "https://app:${PW:-" + Canary + "}@db.example.com",
				databaseURL, "<<EOF", "'${stageVariables.token}'", "${stageVariables.token}", "{{ PASSWORD }}", "Bearer {{ TOKEN }}", "{vault::a.b}", "$request.header.X",
				"Data Source=db;User ID=${USER}", "SecureString", "String", "secure", "true",
			} {
				for form, value := range map[string]any{"text": text, "header": object{"X-Token": text}, "plain header": object{"Accept": text}} {
					cases = append(cases, RuleCase{Name: fmt.Sprintf("%s %s %d as %s", kind, path, i, form), Type: kind, Item: at(path, value), OnRequest: rule.OnRequest()})
				}
			}
		}
	}
	return cases
}

func at(path string, value any) object {
	item := value
	steps := strings.Split(path, ".")
	for i := len(steps) - 1; i >= 0; i-- {
		item = object{strings.Replace(steps[i], "*", "KEY", 1): item}
		if i > 0 && steps[i-1] != "*" && steps[i] != "*" {
			item = blocks{item}
		}
	}
	return item.(object)
}

func hasPath(value any, path []string) bool {
	switch value := value.(type) {
	case blocks:
		return slices.ContainsFunc(value, func(item any) bool { return hasPath(item, path) })
	case object:
		return len(path) == 0 || hasPath(value[path[0]], path[1:])
	}
	return value != nil && len(path) == 0
}

// Resources returns the resource with its values in only one representation:
// configuration, typed state, flat state or additional fields.
func (tc RuleCase) Resources(t testing.TB) map[string]terraformutils.Resource {
	t.Helper()
	raw, err := json.Marshal(tc.Item)
	if err != nil {
		t.Fatal(err)
	}
	provider, _, _ := strings.Cut(tc.Type, "_")
	resources := make(map[string]terraformutils.Resource)
	for _, form := range []string{"configuration", "typed state", "flat state", "additional fields"} {
		r := terraformutils.NewSimpleResource(ID, ID, tc.Type, provider, nil)
		var item object
		if err := json.Unmarshal(raw, &item); err != nil {
			t.Fatal(err)
		}
		r.Item = object{}
		switch form {
		case "configuration":
			r.Item = item
		case "typed state":
			r.InstanceState.SetTypedAttributes(raw)
		case "flat state":
			flatten(r.InstanceState.Attributes, "", item)
		case "additional fields":
			r.AdditionalFields = item
		}
		if item["id"] == Canary { // the ID is the credential
			r.InstanceState.ID = Canary
		}
		resources[form] = r
	}
	return resources
}

func flatten(attributes map[string]string, prefix string, value any) {
	switch value := value.(type) {
	case object:
		if prefix != "" {
			attributes[prefix+"%"] = strconv.Itoa(len(value))
		}
		for key, item := range value {
			flatten(attributes, prefix+key+".", item)
		}
	case blocks:
		attributes[prefix+"#"] = strconv.Itoa(len(value))
		for i, item := range value {
			if fields, ok := item.(object); ok { // a block has no size
				for key, field := range fields {
					flatten(attributes, prefix+strconv.Itoa(i)+"."+key+".", field)
				}
				continue
			}
			flatten(attributes, prefix+strconv.Itoa(i)+".", item)
		}
	default:
		attributes[strings.TrimSuffix(prefix, ".")] = fmt.Sprint(value)
	}
}
