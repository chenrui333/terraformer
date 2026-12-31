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
	kind string
	// unsafe finds credentials that the table alone cannot describe. One check
	// that finds something is enough.
	unsafe []check
	// exact leaves the checked arguments to unsafe. Otherwise they are also
	// compared with known forms of credentials.
	exact     bool
	reason    string
	onRequest bool
	secretID  bool
	// alone is the name and value that complete an argument that is checked
	// without the others.
	alone [2]string
}

// A check inspects one representation of a resource at a time. The hosted
// schema check looks for all its paths in the pinned providers.
type check struct {
	secrets []string // arguments that can have the credential itself
	others  []string // arguments that only tell whether there is one
	// match selects a resource with such a text at or below any of the secrets.
	match func(name, text string) bool
	// test decides without match. It gets the check for its paths and value.
	test  func(c *check, values map[string]any) bool
	value string
}

func (c *condition) finds(values map[string]any) bool {
	for i := range c.unsafe {
		check := &c.unsafe[i]
		if check.test != nil && check.test(check, values) ||
			check.match != nil && slices.ContainsFunc(check.secrets, func(path string) bool { return anyText(values, path, check.match) }) {
			return true
		}
	}
	return false
}

func (c *condition) secrets() []string {
	var paths []string
	for _, check := range c.unsafe {
		paths = append(paths, check.secrets...)
	}
	return paths
}

// privateHeaders selects request headers outside a short list of plain ones.
func privateHeaders(c *check, values map[string]any) bool {
	return len(PrivateHeaders(values, c.secrets...)) != 0
}

// present selects a resource with any of these blocks.
func present(c *check, values map[string]any) bool { return holds(values, c.others...) }

func equal(c *check, values map[string]any) bool { return is(values, c.others[0], c.value) }

func different(c *check, values map[string]any) bool {
	return each(values, c.others[0], func(got any) bool { return filled(got) && got != c.value })
}

func always(*check, map[string]any) bool { return true }

const (
	linkedServiceReason = "Data Factory does not return its password, and an update would remove it; store the password in Key Vault"
	webhookReason       = "its secret or delivery URL can be a credential, and an update without the secret would remove it"
	endpointReason      = "its endpoint or parameters can contain a credential"
	gatewayReason       = "a variable or parameter looks like a credential"
	hashedReason        = "IBM Cloud returns only a hash of its secret, which an update could store; use a secret reference"
	payloadReason       = "its data would be written to configuration and state; select it by ID to import it anyway"
	headerReason        = "its request headers can contain a credential, and would be written to configuration and state"
	hashedToolReason    = "IBM Cloud returns only a hash of its credential, which Terraform would store when it recreates the resource; use a secret reference, or select it by ID and replace the hash"
	fastlyReason        = "a backend or logging endpoint has a credential, and an update without it would remove the endpoint"
)

// Only constants, plain functions and lists of them keep this table out of the
// code that each command runs at its start.
var conditions = []condition{
	{kind: "auth0_client", reason: "an add-on credential would be written to configuration and state"},
	{
		kind:   "auth0_log_stream",
		unsafe: []check{{secrets: []string{"sink.http_custom_headers"}, test: privateHeaders}}, exact: true,
		reason: "the credential of its destination would be written to configuration and state",
	},

	{kind: "aws_api_gateway_integration", unsafe: []check{{secrets: []string{"request_parameters"}, match: quotedCredential}}, reason: gatewayReason},
	{kind: "aws_api_gateway_stage", unsafe: []check{{secrets: []string{"variables", "canary_settings.stage_variable_overrides"}, match: gatewayCredential}}, reason: gatewayReason},
	{kind: "aws_apigatewayv2_integration", unsafe: []check{{secrets: []string{"request_parameters"}, match: staticCredential}}, reason: gatewayReason},
	{kind: "aws_apigatewayv2_stage", unsafe: []check{{secrets: []string{"stage_variables"}, match: gatewayCredential}}, reason: gatewayReason},
	{kind: "aws_appsync_api_key", unsafe: []check{{test: always}}, secretID: true, reason: "its ID is the key itself"},
	{kind: "aws_athena_data_catalog", unsafe: []check{{secrets: []string{"parameters"}, match: Property}}, reason: "a parameter looks like a credential"},
	{kind: "aws_cloudfront_distribution", reason: "an origin custom header value can be a shared secret, and would be written to configuration and state"},
	{
		kind: "aws_cloudwatch_event_target",
		unsafe: []check{
			{secrets: []string{"http_target.header_parameters", "http_target.query_string_parameters"}, match: credentialName},
			{secrets: []string{"http_target.path_parameter_values"}, match: opaqueSegment},
		},
		reason: endpointReason,
	},
	{kind: "aws_codepipeline_webhook", unsafe: []check{{others: []string{"authentication"}, test: equal, value: "GITHUB_HMAC"}}, reason: "AWS redacts its secret token, and Terraform would overwrite the token"},
	{kind: "aws_cognito_identity_provider", unsafe: []check{{others: []string{"provider_type"}, test: different, value: "SAML"}}, reason: "only SAML providers are imported, because others hold a client secret that would be written to configuration and state"},
	{kind: "aws_dms_certificate", reason: "its private key or Oracle wallet would be written to configuration and state"},
	{kind: "aws_dms_endpoint", reason: "the password of its Kafka client key would be written to configuration and state"},
	{
		kind: "aws_glue_connection",
		unsafe: []check{
			{others: []string{"authentication_configuration"}, test: present},
			{secrets: []string{"athena_properties", "connection_properties"}, match: Property},
		},
		reason: "a property looks like a credential, or it has an authentication configuration; name a Secrets Manager secret in the SECRET_ID property instead",
	},
	{kind: "aws_kinesis_firehose_delivery_stream", reason: "its Splunk HEC token would be written to configuration and state"},
	{kind: "aws_lb_listener_rule", unsafe: []check{{others: []string{"action.type"}, test: equal, value: "authenticate-oidc"}}, reason: "AWS does not return the required OIDC client secret"},
	{
		kind:   "aws_mwaa_environment",
		unsafe: []check{{secrets: []string{"airflow_configuration_options"}, match: airflowOption}},
		reason: "an Airflow option has a credential that would be written to configuration and state; use a secrets backend for it, or an option such as smtp.smtp_password_secret",
	},
	{kind: "aws_cloudwatch_event_api_destination", unsafe: []check{{secrets: []string{"invocation_endpoint"}, match: credentialURL}}, reason: endpointReason},
	{
		kind: "aws_pipes_pipe",
		unsafe: []check{
			{secrets: []string{
				"enrichment_parameters.http_parameters.header_parameters", "enrichment_parameters.http_parameters.query_string_parameters",
				"target_parameters.http_parameters.header_parameters", "target_parameters.http_parameters.query_string_parameters",
			}, match: credentialName},
			{secrets: []string{
				"enrichment_parameters.http_parameters.path_parameter_values", "target_parameters.http_parameters.path_parameter_values",
			}, match: opaqueSegment},
		},
		reason: endpointReason,
	},
	{kind: "aws_sagemaker_workforce", unsafe: []check{{others: []string{"oidc_config"}, test: present}}, reason: "AWS does not return the required OIDC client secret"},
	{kind: "aws_sns_topic_subscription", unsafe: []check{{secrets: []string{"endpoint"}, others: []string{"protocol"}, test: subscriptionEndpoint}}, alone: [2]string{"protocol", "https"}, reason: endpointReason},
	{
		kind:   "aws_ssm_parameter",
		unsafe: []check{{others: []string{"type", "value"}, test: decryptedParameter}},
		alone:  [2]string{"type", "String"},
		reason: "its decrypted value, or a credential in its value, would be written to configuration and state",
	},
	{kind: "aws_verifiedaccess_trust_provider", unsafe: []check{{others: []string{"oidc_options", "native_application_oidc_options"}, test: present}}, reason: "AWS does not return the required OIDC client secret"},

	{kind: "azurerm_container_registry_webhook", unsafe: []check{{others: []string{"custom_headers"}, test: present}, {secrets: []string{"service_uri"}, match: callbackURL}}, reason: "its callback URL or headers may contain credentials"},
	{kind: "azurerm_data_factory_linked_service_azure_blob_storage", unsafe: []check{{secrets: []string{"service_endpoint"}, match: callbackURL}}, reason: "Data Factory does not return the account key of its connection string, and an update would remove it; use a managed identity or a service principal"},
	{kind: "azurerm_data_factory_linked_service_snowflake", unsafe: linkedServiceChecks, exact: true, reason: linkedServiceReason},
	{kind: "azurerm_data_factory_linked_service_sql_server", unsafe: linkedServiceChecks, exact: true, reason: linkedServiceReason},
	{kind: "azurerm_data_factory_linked_service_synapse", unsafe: linkedServiceChecks, exact: true, reason: linkedServiceReason},

	{kind: "cloudflare_healthcheck", unsafe: []check{{secrets: []string{"http_config.header"}, test: privateHeaders}}, reason: headerReason},
	{kind: "cloudflare_load_balancer_monitor", unsafe: []check{{secrets: []string{"header"}, test: privateHeaders}}, reason: headerReason},
	{
		kind: "cloudflare_pages_project",
		unsafe: []check{
			{others: []string{"deployment_configs.preview.env_vars.*.type"}, test: equal, value: "secret_text"},
			{others: []string{"deployment_configs.production.env_vars.*.type"}, test: equal, value: "secret_text"},
		},
		reason: "Cloudflare does not return its encrypted variables, and an update would overwrite them",
	},
	{
		kind:   "cloudflare_zero_trust_access_application",
		unsafe: []check{{others: []string{"scim_config.authentication.scheme"}, test: present}},
		reason: "its SCIM credential would be written to configuration and state, or lost in an update",
	},

	{kind: "datadog_integration_aws_account", unsafe: []check{{others: []string{"auth_config.aws_auth_config_keys"}, test: present}}, reason: "it signs in with an access key instead of a role"},
	{
		kind:   "datadog_synthetics_test",
		unsafe: syntheticsChecks, exact: true,
		reason: "its login credentials or private request headers would be written to configuration and state; use variables for them",
	},

	{kind: "fastly_service_compute", unsafe: fastlyChecks, reason: fastlyReason},
	{kind: "fastly_service_vcl", unsafe: fastlyChecks, reason: fastlyReason},

	{kind: "github_organization_webhook", unsafe: []check{{secrets: []string{"configuration.url"}, match: credentialURL}}, exact: true, reason: webhookReason},
	{kind: "github_repository_webhook", unsafe: []check{{secrets: []string{"configuration.url"}, match: credentialURL}}, exact: true, reason: webhookReason},

	{
		kind: "google_cloud_scheduler_job",
		unsafe: []check{
			{secrets: []string{"http_target.headers", "app_engine_http_target.headers"}, test: privateHeaders},
			{secrets: []string{"http_target.uri", "app_engine_http_target.relative_uri"}, match: credentialQuery},
		},
		reason: "its request headers or URL can contain a credential, and would be written to configuration and state",
	},
	{
		kind: "google_monitoring_uptime_check_config",
		unsafe: []check{
			{secrets: []string{"http_check.headers"}, test: privateHeaders},
			{secrets: []string{"http_check.path"}, match: credentialQuery},
			{others: []string{"http_check.mask_headers"}, test: maskedHeaders},
		},
		reason: "its request headers or path can contain a credential, or its headers are masked and an update would store the mask",
	},

	{kind: "ibm_cd_tekton_pipeline_property", unsafe: hashedPropertyChecks, exact: true, reason: hashedReason},
	{kind: "ibm_cd_tekton_pipeline_trigger", unsafe: []check{{secrets: []string{"secret.value"}, match: hashed}}, exact: true, reason: hashedReason},
	{kind: "ibm_cd_tekton_pipeline_trigger_property", unsafe: hashedPropertyChecks, exact: true, reason: hashedReason},
	{kind: "ibm_cd_toolchain_tool_artifactory", unsafe: []check{{secrets: []string{"parameters.token"}, match: hashed}}, exact: true, onRequest: true, reason: hashedToolReason},
	{kind: "ibm_cd_toolchain_tool_githubconsolidated", unsafe: []check{{secrets: []string{"parameters.api_token", "parameters.github_app_credential_private_key"}, match: hashed}}, exact: true, onRequest: true, reason: hashedToolReason},
	{kind: "ibm_cd_toolchain_tool_gitlab", unsafe: []check{{secrets: []string{"parameters.api_token"}, match: hashed}}, exact: true, onRequest: true, reason: hashedToolReason},
	{kind: "ibm_cd_toolchain_tool_hashicorpvault", unsafe: []check{{secrets: []string{"parameters.password", "parameters.role_id", "parameters.secret_id", "parameters.token"}, match: hashed}}, exact: true, onRequest: true, reason: hashedToolReason},
	{kind: "ibm_cd_toolchain_tool_hostedgit", unsafe: []check{{secrets: []string{"parameters.api_token"}, match: hashed}}, exact: true, onRequest: true, reason: hashedToolReason},
	{kind: "ibm_cd_toolchain_tool_jenkins", unsafe: []check{{secrets: []string{"parameters.api_token"}, match: hashed}}, exact: true, onRequest: true, reason: hashedToolReason},
	{kind: "ibm_cd_toolchain_tool_jira", unsafe: []check{{secrets: []string{"parameters.api_token"}, match: hashed}}, exact: true, onRequest: true, reason: hashedToolReason},
	{kind: "ibm_cd_toolchain_tool_nexus", unsafe: []check{{secrets: []string{"parameters.token"}, match: hashed}}, exact: true, onRequest: true, reason: hashedToolReason},
	{kind: "ibm_cd_toolchain_tool_pagerduty", unsafe: []check{{secrets: []string{"parameters.service_key"}, match: hashed}}, exact: true, onRequest: true, reason: hashedToolReason},
	{kind: "ibm_cd_toolchain_tool_privateworker", unsafe: []check{{secrets: []string{"parameters.worker_queue_credentials"}, match: hashed}}, exact: true, onRequest: true, reason: hashedToolReason},
	{kind: "ibm_cd_toolchain_tool_saucelabs", unsafe: []check{{secrets: []string{"parameters.access_key"}, match: hashed}}, exact: true, onRequest: true, reason: hashedToolReason},
	{kind: "ibm_cd_toolchain_tool_securitycompliance", unsafe: []check{{secrets: []string{"parameters.scc_api_key"}, match: hashed}}, exact: true, onRequest: true, reason: hashedToolReason},
	{kind: "ibm_cd_toolchain_tool_slack", unsafe: []check{{secrets: []string{"parameters.webhook"}, match: hashed}}, exact: true, onRequest: true, reason: hashedToolReason},
	{kind: "ibm_cd_toolchain_tool_sonarqube", unsafe: []check{{secrets: []string{"parameters.user_password"}, match: hashed}}, exact: true, onRequest: true, reason: hashedToolReason},

	{kind: "kubernetes_secret", unsafe: []check{{others: []string{"data", "binary_data"}, test: present}}, onRequest: true, reason: payloadReason}, // older providers
	{kind: "kubernetes_secret_v1", onRequest: true, reason: payloadReason},
	{kind: "kubernetes_secret_v1_data", onRequest: true, reason: payloadReason},

	{kind: "launchdarkly_webhook", reason: "its signing secret would be written to the generated files"},
	{
		kind:   "logzio_endpoint",
		unsafe: []check{{secrets: []string{"custom.headers"}, test: privateHeaders}, {secrets: []string{"custom.url"}, match: credentialURL}},
		reason: "its credential would be written to configuration and state",
	},
	{kind: "mackerel_channel", reason: "its URL can be a credential, and would be written to configuration and state"},
	{
		kind:   "mackerel_monitor",
		unsafe: []check{{secrets: []string{"external.headers"}, test: privateHeaders}}, exact: true,
		reason: headerReason,
	},
	{kind: "myrasec_settings", reason: "its CSP nonce key or the private key of its certificate would be written to configuration and state"},
	{kind: "newrelic_alert_channel", reason: "its key, webhook URL or webhook payload would be written to configuration and state"},
	{
		kind:   "newrelic_synthetics_script_monitor",
		reason: "its script has a credential that would be written to configuration and state; use a New Relic secure credential for it",
	},
	{
		kind:   "okta_event_hook",
		unsafe: []check{{others: []string{"auth"}, test: present}, {secrets: []string{"headers"}, test: privateHeaders}},
		reason: "Okta does not return its authentication, and its headers can contain a credential",
	},
	{kind: "panos_general_settings", reason: "the provider replaces its proxy password with a placeholder, and an update would store that"},
	{
		kind:   "tencentcloud_cdn_domain",
		unsafe: cdnChecks,
		reason: "its origin or signature keys are masked or would be written to configuration and state, or the provider cannot read its certificate, which a later change of the HTTPS settings would remove; manage the domain separately",
	},
}

var cdnChecks = []check{{
	others: []string{
		"https_config.https_switch", "https_config.verify_client",
		"https_config.client_certificate_config", "https_config.server_certificate_config.certificate_id",
	},
	test: certificateSettings,
}}

// certificateSettings selects a domain whose certificates an update could lose.
// Each change of the HTTPS settings sends all of them again. The ID is enough
// for a server certificate. The provider never reads the content of a client
// certificate, and reads the block of either one only if the API names it.
func certificateSettings(_ *check, values map[string]any) bool {
	return each(values, "https_config", func(config any) bool {
		block, ok := config.(map[string]any)
		return ok && (is(block, "verify_client", "on") || exists(block, "client_certificate_config") ||
			is(block, "https_switch", "on") && !exists(block, "server_certificate_config") ||
			each(block, "server_certificate_config", func(certificate any) bool {
				id, ok := certificate.(map[string]any)
				return ok && !holds(id, "certificate_id")
			}))
	})
}

// exists is true for a block that has only empty values, too.
func exists(values map[string]any, path string) bool {
	return each(values, path, func(any) bool { return true })
}

func is(values map[string]any, path, value string) bool {
	return each(values, path, func(got any) bool { return got == value })
}

var (
	// Free text can mention a password. These forms have one.
	privateKey  = lazyregexp.New(`-----BEGIN [A-Z ]*PRIVATE KEY`)
	urlPassword = lazyregexp.New(`://[^/\s:@?#]*:([^/\s@]+)@`)
	urlPort     = lazyregexp.New(`^[0-9]{1,5}[?#]`) // so the "@" is not in the authority
	placeholder = lazyregexp.New(`^(\$\{(?:[^{}:]|:[^{}=-])*\}|\$[A-Z_][A-Z0-9_]*|\{[^{}]*\}|\{\{[^{}]*\}\}|<[^<>]*>|%s|%\([^()]*\)s?|\*+)$`)

	// The _secret form of an option names an entry in the secrets backend.
	secretOption     = lazyregexp.New(`(?i)(password|passwd|secret_key|fernet_key|token|access_key|api_key|private_key|sql_alchemy_conn|result_backend|broker_url|basic_auth)_secret$`)
	backendArgument  = lazyregexp.New(`(?i)(password|passwd|secret|secret_id|token|secret_key|access_key|api_key|private_key)$`)
	credentialOption = lazyregexp.New(`(?i)(password|passwd|secret|secret_key|fernet_key|token|access_key|api_key|private_key|sql_alchemy_conn|result_backend|broker_url)$`)

	uuidPattern         = lazyregexp.New(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	credentialParameter = lazyregexp.New(`(?i)auth|token|secret|passw|signature|credential|cookie|session|(api|access|routing|integration|subscription|function)[-_.]?key|^(key|code|sig)$`)

	gatewayName       = lazyregexp.New(`password|passwd|secret|token|credential|privatekey|accesskey|apikey|authorization`)
	gatewayReference  = lazyregexp.New(`(arn|name|url|uri|id|ttl)$`)
	gatewayValue      = lazyregexp.New(`^(AKIA|ASIA)[A-Z0-9]{16}$|^(?i:basic|bearer) \S`)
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
func Known(text string) bool {
	if privateKey.MatchString(text) {
		return true
	}
	for _, match := range urlPassword.FindAllStringSubmatch(text, -1) {
		if !placeholder.MatchString(match[1]) && !urlPort.MatchString(match[1]) {
			return true
		}
	}
	return false
}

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
// its text. SECRET_ID and the ARN of a secret name one in Secrets Manager.
func Property(name, value string) bool {
	if strings.EqualFold(name, "SECRET_ID") || strings.HasPrefix(value, "arn:aws") && strings.Contains(value, ":secretsmanager:") {
		return Known(value)
	}
	return propertyWord.MatchString(name) || propertyWord.MatchString(value) || propertyLogin.MatchString(value)
}

// Named reports an argument path whose last name says that it is a credential.
func Named(path string) bool {
	return propertyWord.MatchString(path[strings.LastIndexByte(path, '.')+1:])
}

// airflowOption recognizes an option with a credential. The arguments of a
// secrets backend are a JSON object.
func airflowOption(name, value string) bool {
	if !strings.HasSuffix(name, "backend_kwargs") {
		return credentialOption.MatchString(name) && !secretOption.MatchString(name)
	}
	arguments, err := decode([]byte(value))
	return err == nil && anyText(arguments, "", func(name, _ string) bool { return backendArgument.MatchString(name) })
}

func credentialURL(_, endpoint string) bool { return URL(endpoint) }

func callbackURL(_, endpoint string) bool {
	u, err := url.Parse(endpoint)
	return err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != ""
}

// credentialQuery finds a login or a parameter such as "key" in a URL or path.
func credentialQuery(_, endpoint string) bool { return queryCredential(endpoint) }

func queryCredential(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.User != nil {
		return true
	}
	for name := range u.Query() {
		if Parameter(name) {
			return true
		}
	}
	return false
}

func credentialName(name, _ string) bool { return Parameter(name) }

func opaqueSegment(_, segment string) bool { return PathSegment(segment) }

func subscriptionEndpoint(_ *check, values map[string]any) bool {
	switch text(values, "protocol") {
	case "http", "https":
		return anyText(values, "endpoint", credentialURL)
	}
	return false
}

// decryptedParameter selects a parameter that is not known to be plain text.
func decryptedParameter(_ *check, values map[string]any) bool {
	switch text(values, "type") {
	case "String", "StringList":
		return false
	case "":
		return holds(values, "value")
	}
	return true
}

func maskedHeaders(_ *check, values map[string]any) bool {
	masked := each(values, "http_check.mask_headers", func(value any) bool { return value == true || value == "true" })
	return masked && holds(values, "http_check.headers")
}

// A REST API has literals in quotes, and an HTTP API has them without a
// reference. Anything else is an expression.
func quotedCredential(name, value string) bool {
	return strings.HasPrefix(value, "'") && literalCredential(name, value)
}

func staticCredential(name, value string) bool {
	return !strings.Contains(value, "$") && literalCredential(name, value)
}

func literalCredential(name, value string) bool {
	return gatewayCredential(name, strings.Trim(value, "'"))
}

// API Gateway returns variables and mapped parameters in plain text, and the
// provider stores them unmarked.
func gatewayCredential(name, value string) bool {
	if gatewayValue.MatchString(value) || Known(value) {
		return true
	}
	name = gatewaySeparators.Replace(strings.ToLower(name))
	return !strings.HasPrefix(value, "arn:") && gatewayName.MatchString(name) && !gatewayReference.MatchString(name)
}

var linkedServiceChecks = []check{{
	secrets: []string{"connection_string"}, others: []string{"key_vault_password.secret_name"}, test: needsUnreadPassword,
}}

// needsUnreadPassword selects a linked service that signs in with a password
// outside Key Vault. Data Factory returns the connection string without its
// password. An update sends the whole linked service, so it would remove the
// password that is stored there. A SecureString hides the whole string, and
// AzureRM reads it as empty. Only SQL Server can keep the string in Key Vault.
func needsUnreadPassword(_ *check, values map[string]any) bool {
	connection := text(values, "connection_string")
	if connection == "" && !holds(values, "key_vault_connection_string.secret_name") {
		return true
	}
	if connectionSecret.MatchString(connection) {
		return true
	}
	return !holds(values, "key_vault_password") && (holds(values, "user_name") || connectionUser.MatchString(connection))
}

var syntheticsChecks = []check{
	{secrets: []string{
		"request_headers", "request_metadata", "request_proxy.headers",
		"api_step.request_headers", "api_step.request_metadata", "api_step.request_proxy.headers",
	}, test: syntheticsHeaders},
	{secrets: []string{
		"request_basicauth.access_key", "request_basicauth.client_secret", "request_basicauth.password",
		"request_basicauth.secret", "request_basicauth.secret_key", "request_basicauth.session_token",
		"api_step.request_basicauth.access_key", "api_step.request_basicauth.client_secret", "api_step.request_basicauth.password",
		"api_step.request_basicauth.secret", "api_step.request_basicauth.secret_key", "api_step.request_basicauth.session_token",
	}, match: syntheticsLogin},
}

// syntheticsLogin accepts a value that a test reads from a variable, which
// Datadog can keep secret.
func syntheticsLogin(_, value string) bool { return !syntheticsVariable.MatchString(value) }

// syntheticsHeaders accepts the name of an authentication scheme before it, too.
func syntheticsHeaders(c *check, values map[string]any) bool {
	return slices.ContainsFunc(PrivateHeaders(values, c.secrets...), func(value string) bool { return !syntheticsHeaderVariable.MatchString(value) })
}

var (
	// These always need a credential, which Fastly does not always return.
	fastlyPrivate = []string{
		"logging_blobstorage", "logging_cloudfiles", "logging_datadog", "logging_digitalocean", "logging_ftp",
		"logging_grafanacloudlogs", "logging_heroku", "logging_honeycomb", "logging_logentries",
		"logging_loggly", "logging_logshuttle", "logging_newrelic", "logging_newrelicotlp",
		"logging_openstack", "logging_scalyr", "logging_sftp", "logging_splunk", "logging_sumologic",
	}
	// Logging with a role or account needs no key. Without that identity, a
	// missing key can mean that it was withheld on read.
	fastlyIdentity = map[string]string{
		"logging_s3": "s3_iam_role", "logging_kinesis": "iam_role",
		"logging_bigquery": "account_name", "logging_gcs": "account_name", "logging_googlepubsub": "account_name",
	}

	fastlyChecks = []check{{secrets: []string{
		"logging_https.header_value", "logging_https.tls_client_cert", "logging_https.url", "logging_syslog.token",
	}, others: fastlyPaths(), test: fastlyLogging}}
)

func fastlyPaths() []string {
	paths := slices.Clone(fastlyPrivate)
	for block, identity := range fastlyIdentity {
		paths = append(paths, block+"."+identity)
	}
	return paths
}

func fastlyLogging(_ *check, values map[string]any) bool {
	if holds(values, fastlyPrivate...) {
		return true
	}
	for block, endpoints := range values {
		if !strings.HasPrefix(block, "logging_") {
			continue
		}
		identity := fastlyIdentity[block]
		if each(endpoints, "", func(endpoint any) bool {
			return identity != "" && holds(endpoint, "name") && !holds(endpoint, identity) ||
				holds(endpoint, "token", "tls_client_cert", "header_value") ||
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
// returns a hash of it. An update sends only changed arguments, but Terraform
// would store the hash as the credential when it recreates a tool. The provider
// accepts the credential in place of its hash without a change, so a tool that
// is requested by its ID is imported for the user to complete.
func hashed(_, value string) bool { return !secretReference(value) }

var hashedPropertyChecks = []check{{secrets: []string{"value"}, others: []string{"type"}, test: hashedProperty}}

func hashedProperty(_ *check, values map[string]any) bool {
	return is(values, "type", "secure") && anyText(values, "value", hashed)
}
