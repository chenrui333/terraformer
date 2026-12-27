// SPDX-License-Identifier: Apache-2.0

package credentials

import (
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
)

// A condition completes the decisions of a resource type.
type condition struct {
	// unsafe finds credentials that the table alone cannot describe. It gets
	// one representation of a resource at a time.
	unsafe func(values map[string]any) bool
	// exact leaves the checked arguments to unsafe. Otherwise they are also
	// compared with known forms of credentials.
	exact     bool
	reason    string
	onRequest bool
	secretID  bool
}

// headers selects request headers outside a short list of plain ones.
func headers(paths ...string) func(map[string]any) bool {
	return func(values map[string]any) bool { return len(PrivateHeaders(values, paths...)) != 0 }
}

// present selects a resource with any of these blocks.
func present(paths ...string) func(map[string]any) bool {
	return func(values map[string]any) bool { return holds(values, paths...) }
}

func anyOf(checks ...func(map[string]any) bool) func(map[string]any) bool {
	return func(values map[string]any) bool {
		return slices.ContainsFunc(checks, func(check func(map[string]any) bool) bool { return check(values) })
	}
}

const (
	linkedServiceReason = "Data Factory does not return its password, and an update would remove it; store the password in Key Vault"
	webhookReason       = "its secret or delivery URL can be a credential, and an update without the secret would remove it"
	endpointReason      = "its endpoint or parameters can contain a credential"
	gatewayReason       = "a variable or parameter looks like a credential"
	hashedReason        = "IBM Cloud returns only a hash of its secret, which an update could store; use a secret reference"
	payloadReason       = "its data would be written to configuration and state; select it by ID to import it anyway"
	fastlyReason        = "a backend or logging endpoint has a credential, and an update without it would remove the endpoint"
)

var conditions = map[string]condition{
	"auth0_client": {reason: "an add-on credential would be written to configuration and state"},
	"auth0_log_stream": {
		unsafe: headers("sink.http_custom_headers"), exact: true,
		reason: "the credential of its destination would be written to configuration and state",
	},

	"aws_api_gateway_integration":   {unsafe: gatewayParameters(func(v string) bool { return strings.HasPrefix(v, "'") }), reason: gatewayReason},
	"aws_api_gateway_stage":         {unsafe: gatewayVariables("variables", "canary_settings.stage_variable_overrides"), reason: gatewayReason},
	"aws_apigatewayv2_integration":  {unsafe: gatewayParameters(func(v string) bool { return !strings.Contains(v, "$") }), reason: gatewayReason},
	"aws_apigatewayv2_stage":        {unsafe: gatewayVariables("stage_variables"), reason: gatewayReason},
	"aws_appsync_api_key":           {unsafe: func(map[string]any) bool { return true }, secretID: true, reason: "its ID is the key itself"},
	"aws_athena_data_catalog":       {unsafe: properties("parameters"), reason: "a parameter looks like a credential"},
	"aws_cloudfront_distribution":   {reason: "an origin custom header value can be a shared secret, and would be written to configuration and state"},
	"aws_cloudwatch_event_target":   {unsafe: httpParameters("http_target"), reason: endpointReason},
	"aws_codepipeline_webhook":      {unsafe: is("authentication", "GITHUB_HMAC"), reason: "AWS redacts its secret token, and Terraform would overwrite the token"},
	"aws_cognito_identity_provider": {unsafe: not("provider_type", "SAML"), reason: "only SAML providers are imported, because others hold a client secret that would be written to configuration and state"},
	"aws_dms_certificate":           {reason: "its Oracle wallet has private keys, and would be written to configuration and state"},
	"aws_dms_endpoint":              {reason: "the password of its Kafka client key would be written to configuration and state"},
	"aws_glue_connection": {
		unsafe: anyOf(present("authentication_configuration"), properties("athena_properties", "connection_properties", "python_properties", "spark_properties")),
		reason: "a property looks like a credential; use a Secrets Manager secret",
	},
	"aws_kinesis_firehose_delivery_stream": {reason: "its Splunk HEC token would be written to configuration and state"},
	"aws_lb_listener_rule":                 {unsafe: is("action.type", "authenticate-oidc"), reason: "AWS does not return the required OIDC client secret"},
	"aws_mwaa_environment": {
		unsafe: func(values map[string]any) bool {
			return anyText(values, "airflow_configuration_options", func(name, _ string) bool { return credentialOption.MatchString(name) })
		},
		reason: "an Airflow option has a credential that would be written to configuration and state; use a secrets backend for it",
	},
	"aws_cloudwatch_event_api_destination": {unsafe: credentialURL("invocation_endpoint"), reason: endpointReason},
	"aws_pipes_pipe":                       {unsafe: httpParameters("enrichment_parameters.http_parameters", "target_parameters.http_parameters"), reason: endpointReason},
	"aws_sagemaker_workforce":              {unsafe: present("oidc_config"), reason: "AWS does not return the required OIDC client secret"},
	"aws_sns_topic_subscription":           {unsafe: subscriptionEndpoint, reason: endpointReason},
	"aws_ssm_parameter": {
		unsafe: func(values map[string]any) bool {
			switch text(values, "type") {
			case "String", "StringList":
				return false
			case "":
				return holds(values, "value")
			}
			return true
		},
		reason: "the provider decrypts SecureString values, which would be written to configuration and state",
	},
	"aws_verifiedaccess_trust_provider": {unsafe: present("oidc_options", "native_application_oidc_options"), reason: "AWS does not return the required OIDC client secret"},

	"azurerm_container_registry_webhook":                     {unsafe: anyOf(present("custom_headers"), callbackURL("service_uri")), reason: "its callback URL or headers may contain credentials"},
	"azurerm_data_factory_linked_service_azure_blob_storage": {reason: "Data Factory does not return the account key of its connection string, and an update would remove it; use a managed identity or a service principal"},
	"azurerm_data_factory_linked_service_snowflake":          {unsafe: needsUnreadPassword, exact: true, reason: linkedServiceReason},
	"azurerm_data_factory_linked_service_sql_server":         {unsafe: needsUnreadPassword, exact: true, reason: linkedServiceReason},
	"azurerm_data_factory_linked_service_synapse":            {unsafe: needsUnreadPassword, exact: true, reason: linkedServiceReason},

	"cloudflare_pages_project": {
		unsafe: is("deployment_configs.*.env_vars.*.type", "secret_text"),
		reason: "Cloudflare does not return its encrypted variables, and an update would overwrite them",
	},
	"cloudflare_zero_trust_access_application": {
		unsafe: present("scim_config.authentication.scheme"),
		reason: "its SCIM credential would be written to configuration and state, or lost in an update",
	},

	"datadog_integration_aws_account": {unsafe: present("auth_config.aws_auth_config_keys"), reason: "it signs in with an access key instead of a role"},
	"datadog_synthetics_test": {
		unsafe: syntheticsLogin, exact: true,
		reason: "its login credentials or private request headers would be written to configuration and state; use variables for them",
	},

	"fastly_service_compute": {unsafe: fastlyLogging, reason: fastlyReason},
	"fastly_service_vcl":     {unsafe: fastlyLogging, reason: fastlyReason},

	"github_organization_webhook": {unsafe: credentialURL("configuration.url"), exact: true, reason: webhookReason},
	"github_repository_webhook":   {unsafe: credentialURL("configuration.url"), exact: true, reason: webhookReason},

	"ibm_cd_tekton_pipeline_property":          {unsafe: hashedProperty, exact: true, reason: hashedReason},
	"ibm_cd_tekton_pipeline_trigger":           {unsafe: hashed("secret.value"), exact: true, reason: hashedReason},
	"ibm_cd_tekton_pipeline_trigger_property":  {unsafe: hashedProperty, exact: true, reason: hashedReason},
	"ibm_cd_toolchain_tool_artifactory":        toolchain("token"),
	"ibm_cd_toolchain_tool_githubconsolidated": toolchain("api_token", "github_app_credential_private_key"),
	"ibm_cd_toolchain_tool_gitlab":             toolchain("api_token"),
	"ibm_cd_toolchain_tool_hashicorpvault":     toolchain("password", "role_id", "secret_id", "token"),
	"ibm_cd_toolchain_tool_hostedgit":          toolchain("api_token"),
	"ibm_cd_toolchain_tool_jenkins":            toolchain("api_token"),
	"ibm_cd_toolchain_tool_jira":               toolchain("api_token"),
	"ibm_cd_toolchain_tool_nexus":              toolchain("token"),
	"ibm_cd_toolchain_tool_pagerduty":          toolchain("service_key"),
	"ibm_cd_toolchain_tool_privateworker":      toolchain("worker_queue_credentials"),
	"ibm_cd_toolchain_tool_saucelabs":          toolchain("access_key"),
	"ibm_cd_toolchain_tool_securitycompliance": toolchain("scc_api_key"),
	"ibm_cd_toolchain_tool_slack":              toolchain("webhook"),
	"ibm_cd_toolchain_tool_sonarqube":          toolchain("user_password"),

	"kubernetes_secret":         {unsafe: present("data", "binary_data"), onRequest: true, reason: payloadReason}, // older providers
	"kubernetes_secret_v1":      {onRequest: true, reason: payloadReason},
	"kubernetes_secret_v1_data": {onRequest: true, reason: payloadReason},

	"launchdarkly_webhook": {reason: "its signing secret would be written to the generated files"},
	"logzio_endpoint": {
		unsafe: anyOf(headers("custom.headers"), credentialURL("custom.url")),
		reason: "its credential would be written to configuration and state",
	},
	"mackerel_channel": {reason: "its URL can be a credential, and would be written to configuration and state"},
	"mackerel_monitor": {
		unsafe: headers("external.headers"), exact: true,
		reason: "its request headers can contain a credential, and would be written to configuration and state",
	},
	"myrasec_settings":        {reason: "its CSP nonce key would be written to configuration and state"},
	"newrelic_alert_channel":  {reason: "its key, webhook URL or webhook payload would be written to configuration and state"},
	"panos_general_settings":  {reason: "the provider replaces its proxy password with a placeholder, and an update would store that"},
	"tencentcloud_cdn_domain": {reason: "its origin or signature keys are masked, or would be written to configuration and state"},
}

func is(path, value string) func(map[string]any) bool {
	return func(values map[string]any) bool {
		return each(values, path, func(got any) bool { return got == value })
	}
}

func not(path, value string) func(map[string]any) bool {
	return func(values map[string]any) bool {
		return each(values, path, func(got any) bool { return filled(got) && got != value })
	}
}

var (
	// Free text can mention a password. These forms have one.
	knownCredential = lazyregexp.New(`-----BEGIN [A-Z ]*PRIVATE KEY|://[^/\s:@]*:[^/\s:@$<{%*][^/\s@]*@`)

	credentialOption = lazyregexp.New(`(?i)(password|passwd|secret|secret_key|fernet_key|token|access_key|api_key|private_key|sql_alchemy_conn|result_backend|broker_url)$`)

	uuidPattern         = lazyregexp.New(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	credentialParameter = lazyregexp.New(`(?i)auth|token|secret|passw|signature|credential|cookie|session|(api|access|routing|integration|subscription|function)[-_.]?key|^(key|code|sig)$`)

	gatewayName       = lazyregexp.New(`password|passwd|secret|token|credential|privatekey|accesskey|apikey|authorization`)
	gatewayReference  = lazyregexp.New(`(arn|name|url|uri|id|ttl)$`)
	gatewayValue      = lazyregexp.New(`^(AKIA|ASIA)[A-Z0-9]{16}$|^(?i:basic|bearer) \S|://[^/\s:@]+:[^/\s@]+@|-----BEGIN [A-Z ]*PRIVATE KEY`)
	gatewaySeparators = strings.NewReplacer("_", "", "-", "", ".", "")

	propertyWord = lazyregexp.New(`(?i)passw|passcode|passphrase|pwd|secret|token|private_?key|credential|access_?key|api_?key`)
	// A JDBC or MongoDB URL can have the login before the host, or in a short
	// parameter.
	propertyLogin = lazyregexp.New(`(?i)://[^/\s:@]*:[^/\s@]+@|:thin:[^/@\s]+/[^@\s]+@|(?:^|[;?&,\s])(?:pass|sig|key)\s*=`)

	syntheticsVariable       = lazyregexp.New(`^\{\{[^{}]+\}\}$`)
	syntheticsHeaderVariable = lazyregexp.New(`^(?i:(?:basic|bearer|token) +)?\{\{[^{}]+\}\}$`)

	connectionSecret = lazyregexp.New(`(?i)(?:^|[;?&])\s*[^=;?&]*(?:password|pwd|passcode|token|secret|private_?key|account_?key)\s*=`)
	connectionUser   = lazyregexp.New(`(?i)(?:^|[;?&])\s*(?:user|user ?id|user ?name|uid)\s*=`)
)

// Known reports text that contains a private key, or a URL with a password. A
// placeholder for the password does not count.
func Known(text string) bool { return knownCredential.MatchString(text) }

// These services authorize callers by the URL path alone.
var capabilityHosts = []string{"discord.com", "discordapp.com", "hooks.slack.com", "hooks.zapier.com", "maker.ifttt.com"}

// URL recognizes the places where webhook endpoints have a credential:
// userinfo, the query, and opaque path segments such as integration keys.
// Callers must not log the endpoint.
func URL(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || uuidPattern.MatchString(u.Path) {
		return true
	}
	host := strings.ToLower(u.Hostname())
	return slices.Contains(capabilityHosts, host) || strings.HasSuffix(host, ".webhook.office.com") ||
		slices.ContainsFunc(strings.Split(u.Path, "/"), PathSegment)
}

// PathSegment recognizes a long opaque part of a URL path.
func PathSegment(segment string) bool {
	words := strings.FieldsFunc(segment, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, word := range words {
		if len(word) >= 16 && strings.ContainsFunc(word, unicode.IsDigit) {
			return true
		}
	}
	return len(segment) >= 20 && strings.ContainsFunc(segment, unicode.IsDigit) &&
		strings.ContainsFunc(segment, unicode.IsUpper) && strings.ContainsFunc(segment, unicode.IsLower)
}

// Parameter recognizes the name of a header or query parameter with a credential.
func Parameter(name string) bool { return credentialParameter.MatchString(name) }

// Property recognizes a connection property with a credential, by its name or
// its text.
func Property(name, value string) bool {
	return propertyWord.MatchString(name) || propertyWord.MatchString(value) || propertyLogin.MatchString(value)
}

func properties(paths ...string) func(map[string]any) bool {
	return func(values map[string]any) bool {
		return slices.ContainsFunc(paths, func(path string) bool { return anyText(values, path, Property) })
	}
}

func credentialURL(path string) func(map[string]any) bool {
	return func(values map[string]any) bool {
		return anyText(values, path, func(_, endpoint string) bool { return URL(endpoint) })
	}
}

func callbackURL(path string) func(map[string]any) bool {
	return func(values map[string]any) bool {
		return anyText(values, path, func(_, endpoint string) bool {
			u, err := url.Parse(endpoint)
			return err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != ""
		})
	}
}

func httpParameters(blocks ...string) func(map[string]any) bool {
	return func(values map[string]any) bool {
		return slices.ContainsFunc(blocks, func(block string) bool {
			name := func(name, _ string) bool { return Parameter(name) }
			return anyText(values, block+".header_parameters", name) || anyText(values, block+".query_string_parameters", name) ||
				anyText(values, block+".path_parameter_values", func(_, segment string) bool { return PathSegment(segment) })
		})
	}
}

func subscriptionEndpoint(values map[string]any) bool {
	switch text(values, "protocol") {
	case "http", "https":
		return anyText(values, "endpoint", func(_, endpoint string) bool { return URL(endpoint) })
	}
	return false
}

// API Gateway returns variables and mapped parameters in plain text, and the
// provider stores them unmarked.
func gatewayVariables(paths ...string) func(map[string]any) bool {
	return func(values map[string]any) bool {
		return slices.ContainsFunc(paths, func(path string) bool { return anyText(values, path, gatewayCredential) })
	}
}

// gatewayParameters checks only literals. Anything else is an expression.
func gatewayParameters(literal func(string) bool) func(map[string]any) bool {
	return func(values map[string]any) bool {
		return anyText(values, "request_parameters", func(name, value string) bool {
			return literal(value) && gatewayCredential(name, strings.Trim(value, "'"))
		})
	}
}

func gatewayCredential(name, value string) bool {
	if gatewayValue.MatchString(value) {
		return true
	}
	name = gatewaySeparators.Replace(strings.ToLower(name))
	return !strings.HasPrefix(value, "arn:") && gatewayName.MatchString(name) && !gatewayReference.MatchString(name)
}

// needsUnreadPassword selects a linked service that signs in with a password
// outside Key Vault. Data Factory returns the connection string without its
// password. An update sends the whole linked service, so it would remove the
// password that is stored there. A SecureString hides the whole string, and
// AzureRM reads it as empty. Only SQL Server can keep the string in Key Vault.
func needsUnreadPassword(values map[string]any) bool {
	connection := text(values, "connection_string")
	if connection == "" && !holds(values, "key_vault_connection_string.secret_name") {
		return true
	}
	if connectionSecret.MatchString(connection) {
		return true
	}
	return !holds(values, "key_vault_password") && (holds(values, "user_name") || connectionUser.MatchString(connection))
}

// syntheticsLogin accepts a value that a test reads from a variable, which
// Datadog can keep secret. Headers can name the authentication scheme before it.
func syntheticsLogin(values map[string]any) bool {
	for _, step := range []string{"", "api_step."} {
		if slices.ContainsFunc(PrivateHeaders(values, step+"request_headers", step+"request_metadata", step+"request_proxy.headers"),
			func(value string) bool { return !syntheticsHeaderVariable.MatchString(value) }) {
			return true
		}
		for _, field := range []string{"access_key", "client_secret", "password", "secret", "secret_key", "session_token"} {
			if anyText(values, step+"request_basicauth."+field, func(_, value string) bool { return !syntheticsVariable.MatchString(value) }) {
				return true
			}
		}
	}
	return false
}

// fastlyLogging also finds endpoints whose credential Fastly did not return.
// The table lists the credentials that the provider marks.
func fastlyLogging(values map[string]any) bool {
	for block, endpoints := range values {
		if !strings.HasPrefix(block, "logging_") {
			continue
		}
		role := ""
		switch block {
		case "logging_blobstorage", "logging_cloudfiles", "logging_datadog", "logging_digitalocean", "logging_ftp",
			"logging_grafanacloudlogs", "logging_heroku", "logging_honeycomb", "logging_logentries",
			"logging_loggly", "logging_logshuttle", "logging_newrelic", "logging_newrelicotlp",
			"logging_openstack", "logging_scalyr", "logging_sftp", "logging_splunk", "logging_sumologic":
			if filled(endpoints) {
				return true
			}
		case "logging_s3":
			role = "s3_iam_role"
		case "logging_kinesis":
			role = "iam_role"
		case "logging_bigquery", "logging_gcs", "logging_googlepubsub":
			role = "account_name"
		}
		if each(endpoints, "", func(endpoint any) bool {
			// Logging with a role or account needs no key. Without that
			// identity, a missing key can mean that it was withheld on read.
			if role != "" && holds(endpoint, "name") && !holds(endpoint, role) {
				return true
			}
			return holds(endpoint, "token", "tls_client_cert", "header_value") ||
				anyText(endpoint, "url", func(_, value string) bool {
					u, err := url.Parse(value)
					return err != nil || u.User != nil || u.RawQuery != ""
				})
		}) {
			return true
		}
	}
	return false
}

// secretReference names a secret in Key Protect, Secrets Manager or Vault.
func secretReference(value string) bool {
	return strings.HasPrefix(value, "{vault::") || strings.HasPrefix(value, "ref://") || strings.HasPrefix(value, "crn:")
}

// hashed selects a credential that is not a reference. The IBM Cloud API
// returns a hash of it.
func hashed(paths ...string) func(map[string]any) bool {
	return func(values map[string]any) bool {
		return slices.ContainsFunc(paths, func(path string) bool {
			return anyText(values, path, func(_, value string) bool { return !secretReference(value) })
		})
	}
}

func hashedProperty(values map[string]any) bool {
	return is("type", "secure")(values) && hashed("value")(values)
}

// toolchain drops tools with a credential that is not a reference. An update
// sends only changed arguments, but Terraform would store the hash as the
// credential when it recreates the tool. The provider accepts the credential in
// place of its hash without a change, so a tool that is requested by its ID is
// imported for the user to complete.
func toolchain(fields ...string) condition {
	paths := make([]string, len(fields))
	for i, field := range fields {
		paths[i] = "parameters." + field
	}
	return condition{
		unsafe: hashed(paths...), exact: true, onRequest: true,
		reason: "IBM Cloud returns only a hash of its credential, which Terraform would store when it recreates the resource; use a secret reference, or select it by ID and replace the hash",
	}
}
