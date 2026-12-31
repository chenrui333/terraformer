// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"context"
	"errors"
	"os"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/zclconf/go-cty/cty"
)

type OktaProvider struct { //nolint
	terraformutils.Provider
	orgName  string
	baseURL  string
	apiToken string
}

func (p *OktaProvider) GetProviderData(version ...string) map[string]interface{} {
	if len(version) == 0 {
		version = []string{providerwrapper.GetProviderVersion(p.GetName())}
	}
	return map[string]interface{}{
		"provider": map[string]interface{}{
			"okta": map[string]interface{}{
				"version": version[0],
			},
		},
	}
}

func (p *OktaProvider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{
		"alerts": {"alert_notification_endpoints": []string{"alert_notification_endpoints", "id"}},
	}
}

func (p *OktaProvider) Init(_ []string) error {
	p.orgName = ""
	p.baseURL = ""
	p.apiToken = ""

	orgName := os.Getenv("OKTA_ORG_NAME")
	if orgName == "" {
		return errors.New("set OKTA_ORG_NAME env var")
	}

	baseURL := os.Getenv("OKTA_BASE_URL")
	if baseURL == "" {
		return errors.New("set OKTA_BASE_URL env var")
	}

	apiToken := os.Getenv("OKTA_API_TOKEN")
	if apiToken == "" {
		return errors.New("set OKTA_API_TOKEN env var")
	}
	p.orgName = orgName
	p.baseURL = baseURL
	p.apiToken = apiToken

	return nil
}

func (p *OktaProvider) VerifiedImportScope(ctx context.Context) (string, error) {
	return terraformutils.ImportScopeDigest(ctx, p.GetName(), p.orgName, p.baseURL)
}

func (p *OktaProvider) InitPlan(args []string) error {
	*p = OktaProvider{}
	if len(args) != 0 {
		if len(args) != 3 {
			return errors.New("okta: unexpected plan arguments")
		}
		p.orgName, p.baseURL = args[0], args[2]
	}
	return nil
}

// Throttled reports that Okta still limits the requests after all retries. Both
// clients then replace the response with this text.
func (*OktaProvider) Throttled(err error) bool {
	for ; err != nil; err = errors.Unwrap(err) {
		if err.Error() == "too many requests" {
			return true
		}
	}
	return false
}

func (p *OktaProvider) GetName() string {
	return "okta"
}

func (p *OktaProvider) InitService(serviceName string, verbose bool) error {
	if !terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), serviceName, verbose, p.GetName()) {
		if serviceName == "okta_inline_hook" {
			return errors.New("okta: okta_inline_hook previously selected event hooks and cannot recover inline hook credentials; use okta_event_hook for event hooks only")
		}
		return errors.New(p.GetName() + ": " + serviceName + " is not a supported service")
	}
	p.Service.SetArgs(map[string]interface{}{
		"org_name":  p.orgName,
		"base_url":  p.baseURL,
		"api_token": p.apiToken,
	})
	return nil
}

func (p *OktaProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	return map[string]terraformutils.ServiceGenerator{
		"okta_app_three_field":           &AppThreeFieldGenerator{},
		"okta_app_swa":                   &AppSWAGenerator{},
		"okta_app_secure_password_store": &AppSecurePasswordStoreGenerator{},
		"okta_app_basic_auth":            &AppBasicAuthGenerator{},
		"okta_app_auto_login":            &AppAutoLoginGenerator{},
		"okta_app_bookmark":              &AppBookmarkGenerator{},
		"okta_app_saml":                  &AppSamlGenerator{},
		"okta_app_oauth":                 &AppOAuthGenerator{},
		"okta_app_signon_policy":         &AppSignOnPolicyGenerator{},
		"okta_app_signon_policy_rule":    &AppSignOnPolicyRuleGenerator{},
		"okta_idp_oidc":                  &IdpOIDCGenerator{},
		"okta_idp_saml":                  &IdpSAMLGenerator{},
		"okta_idp_social":                &IdpSocialGenerator{},
		"okta_factor":                    &FactorGenerator{},
		"okta_network_zone":              &NetworkZoneGenerator{},
		"okta_trusted_origin":            &TrustedOriginGenerator{},
		"okta_user":                      &UserGenerator{},
		"okta_template_sms":              &SMSTemplateGenerator{},
		"okta_user_type":                 &UserTypeGenerator{},
		"okta_group":                     &GroupGenerator{},
		"okta_group_rule":                &GroupRuleGenerator{},
		"okta_event_hook":                &EventHookGenerator{},
		"okta_policy_password":           &PasswordPolicyGenerator{},
		"okta_policy_rule_password":      &PasswordPolicyRuleGenerator{},
		"okta_policy_signon":             &SignOnPolicyGenerator{},
		"okta_policy_rule_signon":        &SignOnPolicyRuleGenerator{},
		"okta_policy_mfa":                &MFAPolicyGenerator{},
		"okta_policy_rule_mfa":           &MFAPolicyRuleGenerator{},
		"okta_auth_server":               &AuthorizationServerGenerator{},
		"okta_auth_server_scope":         &AuthorizationServerScopeGenerator{},
		"okta_auth_server_claim":         &AuthorizationServerClaimGenerator{},
		"okta_auth_server_policy":        &AuthorizationServerPolicyGenerator{},
		"okta_auth_server_policy_rule":   &AuthorizationServerPolicyRuleGenerator{},
		"okta_user_schema":               &UserSchemaPropertyGenerator{},
		"okta_app_user_schema":           &AppUserSchemaPropertyGenerator{},
		"okta_authenticator":             &AuthenticatorGenerator{},
	}
}

// GetConfig returns the provider configuration for Okta
func (p *OktaProvider) GetConfig() cty.Value {
	return cty.ObjectVal(map[string]cty.Value{
		"base_url":  cty.StringVal(p.baseURL),
		"api_token": cty.StringVal(p.apiToken),
		"org_name":  cty.StringVal(p.orgName),
	})
}
