// SPDX-License-Identifier: Apache-2.0

package credentials

import "testing"

func TestURL(t *testing.T) {
	for endpoint, want := range map[string]bool{
		"https://alerts.example.com/hooks/sns":                                             false,
		"https://abc123def4.execute-api.us-east-1.amazonaws.com/prod/alarm-notifications":  false,
		"https://api.example.com/v1/customers/*":                                           false,
		"https://ci.example.test/github-webhook/":                                          false,
		"https://api.example.test:8443/v2/teams/platform-engineering/GitHubEventHandler":   false,
		"https://user:****@alerts.example.com/sns":                                         true,
		"https://token@ci.example.test/hook":                                               true,
		"https://alerts.example.com/sns?apiKey=value":                                      true,
		"https://alerts.example.com/sns#value":                                             true,
		"https://events.example.com/integration/0123456789abcdef0123456789abcdef/enqueue":  true,
		"https://ci.example.test/hook/4f9c2d7ab81e4c06":                                    true,
		"https://alerts.example.com/hooks/11111111-2222-3333-4444-555555555555":            true,
		"https://hooks.example.com/services/T00000000/B00000000/aB3dE6gH9jK2mN5pQ8sT1vW4x": true,
		"https://hooks.slack.com/services/T0/B0/x":                                         true,
		"https://hooks.zapier.com/hooks/catch/1/x":                                         true,
		"https://team.webhook.office.com/webhookb2/x":                                      true,
		"https://alerts.example.com/%zz":                                                   true,
	} {
		if got := URL(endpoint); got != want {
			t.Errorf("URL(%q) = %t, want %t", endpoint, got, want)
		}
	}
}

func TestKnown(t *testing.T) {
	for text, want := range map[string]bool{
		"-----BEGIN RSA PRIVATE KEY-----\nMII":          true,
		`{"key":"-----BEGIN PRIVATE KEY-----\\nMII"}`:   true,
		"postgres://app:hunter2@db.example.com/orders":  true,
		"redis://:hunter2@cache.example.com:6379":       true,
		"postgres://app:${PASSWORD}@db.example.com":     false,
		"postgres://app:{{ password }}@db.example.com":  false,
		"postgres://app:<password>@db.example.com":      false,
		"postgres://app@db.example.com/orders":          false,
		"https://example.com:8443/a@b":                  false,
		"rotate the password: see https://example.com/": false,
		"-----BEGIN CERTIFICATE-----":                   false,
		"postgres://app:%24ecret1@db.example.com/x":     true,
		"postgres://app:$ecret@db.example.com/x":        true,
		"postgres://app:{x@db.example.com/x":            true,
		"postgres://app:*x@db.example.com/x":            true,
		"postgres://app:<x@db.example.com/x":            true,
		"postgres://app:%s@db.example.com/x":            false,
		"postgres://app:%(password)s@db.example.com/x":  false,
		"postgres://app:$PASSWORD@db.example.com/x":     false,
		"postgres://app:***@db.example.com/x":           false,
		"a://b:%s@c and postgres://app:hunter2@db/x":    true,
		"http://localhost:8080?owner=me@example.com":    false,
		"http://localhost:8080#me@example.com":          false,
		"postgres://app:pa#ss1@db.example.com/x":        true,
		"postgres://app:pa?ss1@db.example.com/x":        true,
		"postgres://app:${PW:-hunter2}@db.example.com":  true,
		"postgres://app:${PW:=hunter2}@db.example.com":  true,
		"postgres://app:${env:PW}@db.example.com/x":     false,
	} {
		if got := Known(text); got != want {
			t.Errorf("Known(%q) = %t, want %t", text, got, want)
		}
	}
}

func TestProperty(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		want        bool
	}{
		{"PASSWORD", "x", true}, {"SECRET_ID", "prod/db-secret", false}, {"KAFKA_SASL_SCRAM_SECRETS_ARN", "arn:aws:secretsmanager:us-east-1:1:secret:a", false}, {"SECRETS_ARN", "hunter2", true}, {"SECRET_ID", "x://app:hunter2@db", true}, {"KAFKA_SASL_SCRAM_PASSWORD", "x", true},
		{"JDBC_CONNECTION_URL", "jdbc:sqlserver://db:1433;databaseName=app;user=a;pwd=x", true},
		{"JDBC_CONNECTION_URL", "jdbc:mysql://db/app?user=a&PWD = x", true},
		{"JDBC_CONNECTION_URL", "jdbc:oracle:thin:app/x@db:1521:orcl", true},
		{"CONNECTION_URL", "mongodb://app:hunter2@db/app", true},
		{"CONNECTION_URL", "mongodb://db1:27017,db2:27017/app?replicaSet=rs0", false},
		{"JDBC_CONNECTION_URL", "jdbc:redshift://c.abc.us-east-1.redshift.amazonaws.com:5439/dev", false},
		{"JDBC_CONNECTION_URL", "jdbc:oracle:thin:@db.example.com:1521:orcl", false},
		{"CUSTOM_JDBC_CERT", "s3://bucket/passport.pem", false},
	} {
		if got := Property(tc.name, tc.value); got != tc.want {
			t.Errorf("Property(%q, %q) = %t, want %t", tc.name, tc.value, got, tc.want)
		}
	}
}

func TestAirflowOptions(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		want        bool
	}{
		{"smtp.smtp_password", "x", true}, {"webserver.secret_key", "x", true}, {"database.sql_alchemy_conn", "x", true}, {"custom.client_secret", "x", true},
		{"smtp.smtp_password_secret", "smtp", false}, {"database.sql_alchemy_conn_secret", "db", false},
		{"secrets.backend_kwargs", `{"token":"hvs.x"}`, true}, {"secrets.backend_kwargs", `{"auth":{"secret_id":"x"}}`, true},
		{"secrets.backend_kwargs", `{"connections_prefix":"airflow","token_path":"/run/token","profile_name":null}`, false},
		{"secrets.backend_kwargs", "not JSON", false},
	} {
		if got := airflowOption(tc.name, tc.value); got != tc.want {
			t.Errorf("airflowOption(%q, %q) = %t, want %t", tc.name, tc.value, got, tc.want)
		}
	}
}

// The other tests take their cases from the table, so they pass if a decision
// is missing or wrong. These credentials must be found whatever the table says.
func TestRequiredRules(t *testing.T) {
	const secret = "hunter2"
	key := "-----BEGIN PRIVATE KEY-----"
	for _, tc := range []struct {
		kind, path, value string
		cleared           bool
	}{
		{"auth0_log_stream", "sink.sumo_source_address", secret, false},
		{"auth0_resource_server", "signing_secret", secret, true},
		{"aws_api_gateway_usage_plan_key", "value", secret, true},
		{"aws_appsync_api_key", "id", secret, false},
		{"aws_cloudfront_distribution", "origin.custom_header.value", secret, false},
		{"aws_cognito_identity_provider", "provider_details.client_secret", secret, false},
		{"aws_cognito_user_pool_client", "client_secret", secret, true},
		{"aws_dms_certificate", "certificate_pem", key, false},
		{"aws_dms_certificate", "certificate_wallet", secret, false},
		{"aws_dx_private_virtual_interface", "bgp_auth_key", secret, true},
		{"aws_kinesis_firehose_delivery_stream", "splunk_configuration.hec_token", secret, false},
		{"aws_ssm_parameter", "value", secret, false}, // without a type
		{"azurerm_data_factory_integration_runtime_self_hosted", "primary_authorization_key", secret, true},
		{"azurerm_data_factory_linked_service_azure_blob_storage", "connection_string_insecure", secret, false},
		{"azurerm_linux_web_app", "app_settings", secret, true},
		{"azurerm_windows_web_app", "app_settings", secret, true},
		{"cloudflare_healthcheck", "http_config.header.Authorization", secret, false},
		{"cloudflare_load_balancer_monitor", "header.Authorization", secret, false},
		{"datadog_synthetics_global_variable", "value", key, false},
		{"datadog_synthetics_test", "request_headers.Authorization", secret, false},
		{"google_cloud_scheduler_job", "http_target.headers.Authorization", secret, false},
		{"google_cloud_scheduler_job", "app_engine_http_target.headers.Authorization", secret, false},
		{"google_cloud_scheduler_job", "http_target.uri", "https://example.com/run?key=" + secret, false},
		{"google_cloud_scheduler_job", "http_target.headers.key", secret, false},
		{"google_monitoring_uptime_check_config", "http_check.path", "/health?token=" + secret, false},
		{"google_monitoring_uptime_check_config", "http_check.headers.Authorization", secret, false},
		{"helm_release", "values", secret, true},
		{"heroku_app", "config_vars", secret, true},
		{"kubernetes_secret_v1", "data", secret, false},
		{"kubernetes_secret_v1_data", "data", secret, false},
		{"launchdarkly_environment", "api_key", secret, true},
		{"launchdarkly_project", "environments.production.api_key", secret, true},
		{"logzio_endpoint", "slack.url", secret, false},
		{"mackerel_monitor", "external.headers.Authorization", secret, false},
		{"newrelic_synthetics_script_monitor", "script", "$http.get('https://probe:" + secret + "@example.com/');", false},
		{"newrelic_synthetics_script_monitor", "script", "const key = `" + key + "`;", false},
		{"okta_event_hook", "headers.Authorization", secret, false},
		{"okta_event_hook", "auth.value", secret, false},
		{"panos_general_settings", "ntp_primary_auth_key", secret, true},
		{"tencentcloud_cdn_domain", "authentication.type_a.secret_key", secret, false},
		{"tencentcloud_cdn_domain", "https_config.verify_client", "on", false},
		{"tencentcloud_cdn_domain", "https_config.server_certificate_config.private_key", secret, false},
		{"vault_approle_auth_backend_role", "role_id", secret, true},
	} {
		rule := For(tc.kind)
		if rule == nil {
			t.Errorf("%s: no rule", tc.kind)
			continue
		}
		values := expand(map[string]string{tc.path: tc.value})
		if rule.Unsafe(values) == tc.cleared || rule.Uncleared(values) != tc.cleared {
			t.Errorf("%s.%s: skipped = %t, cleared = %t", tc.kind, tc.path, rule.Unsafe(values), rule.Uncleared(values))
		}
	}
}

func TestMatchFlat(t *testing.T) {
	path := []string{"environments", "*", "api_key"}
	for key, want := range map[string]bool{
		"environments.prod.api_key": true, "environments.eu.prod.api_key": true, "environments.2024.api_key": true, "environments.1.2.api_key": true,
		"environments.0.api_key.x": true, "environments.%": false, "environments.api_key": false, "environments.prod.name": false, "other.prod.api_key": false,
	} {
		if got := MatchFlat(key, path); got != want {
			t.Errorf("MatchFlat(%q) = %t, want %t", key, got, want)
		}
	}
	for key, want := range map[string]bool{"login.0.key": true, "login.key": true, "login.0.keys": false, "login.user.key": false} {
		if got := MatchFlat(key, []string{"login", "key"}); got != want {
			t.Errorf("MatchFlat(%q) = %t, want %t", key, got, want)
		}
	}
}

func TestGatewayCredentials(t *testing.T) {
	for _, tc := range []struct {
		kind, key, value string
		want             bool
	}{
		{"aws_api_gateway_stage", "variables.dbPassword", "hunter2", true},
		{"aws_api_gateway_stage", "variables.upstream", "https://user:hunter2@example.test/", true},
		{"aws_api_gateway_stage", "variables.upstream", "https://user:hun#ter2@example.test/", true},
		{"aws_api_gateway_stage", "canary_settings.0.stage_variable_overrides.api_key", "hunter2", true},
		{"aws_api_gateway_stage", "variables.tokenUrl", "https://example.test/oauth", false},
		{"aws_api_gateway_stage", "variables.secret", "arn:aws:secretsmanager:us-west-2:123456789012:secret:db", false},
		{"aws_api_gateway_stage", "description", "rotate the password", false},
		{"aws_apigatewayv2_stage", "stage_variables.lambdaAlias", "live", false},
		{"aws_api_gateway_integration", "request_parameters.integration.request.header.x-api-key", "'hunter2'", true},
		{"aws_api_gateway_integration", "request_parameters.integration.request.header.Authorization", "method.request.header.Authorization", false},
		{"aws_apigatewayv2_integration", "request_parameters.append:header.Authorization", "Basic aHVudGVyMg==", true},
		{"aws_apigatewayv2_integration", "request_parameters.overwrite:header.Authorization", "$request.header.X-Token", false},
	} {
		if got := For(tc.kind).Unsafe(expand(map[string]string{tc.key: tc.value})); got != tc.want {
			t.Errorf("%s %s = %t, want %t", tc.kind, tc.key, got, tc.want)
		}
	}
}
