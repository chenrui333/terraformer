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
		{"PASSWORD", "x", true}, {"SECRET_ID", "app", true}, {"KAFKA_SASL_SCRAM_PASSWORD", "x", true},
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

func TestGatewayCredentials(t *testing.T) {
	for _, tc := range []struct {
		kind, key, value string
		want             bool
	}{
		{"aws_api_gateway_stage", "variables.dbPassword", "hunter2", true},
		{"aws_api_gateway_stage", "variables.upstream", "https://user:hunter2@example.test/", true},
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
