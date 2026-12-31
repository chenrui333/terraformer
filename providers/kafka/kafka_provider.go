// SPDX-License-Identifier: Apache-2.0

package kafka

import (
	"encoding/json"
	"errors"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/zclconf/go-cty/cty"
)

type Provider struct {
	terraformutils.Provider
	config Config
}

func (p *Provider) Init(args []string) error {
	config, err := configFromArgs(args)
	if err != nil {
		return err
	}
	if err := config.validate(); err != nil {
		return err
	}
	p.config = config
	return nil
}

// InitPlan renders the saved broker configuration without attaching ambient
// SASL, TLS or AWS credentials to endpoints supplied by an editable plan.
func (p *Provider) InitPlan(args []string) error {
	var config Config
	if len(args) != 1 || json.Unmarshal([]byte(args[0]), &config) != nil || config.validate() != nil {
		return errors.New("kafka: invalid plan configuration; regenerate the plan")
	}
	p.config = config
	return nil
}

func (p *Provider) GetName() string {
	return "kafka"
}

func (p *Provider) GetConfig() cty.Value {
	return cty.ObjectVal(p.configCTY())
}

func (p *Provider) GetBasicConfig() cty.Value {
	return p.GetConfig()
}

func (p *Provider) GetProviderData(_ ...string) map[string]interface{} {
	providerConfig := p.safeConfigMap()
	return map[string]interface{}{
		"provider": map[string]interface{}{
			"kafka": providerConfig,
		},
	}
}

func (p *Provider) InitService(serviceName string, verbose bool) error {
	if !terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), serviceName, verbose, p.GetName()) {
		return errors.New(p.GetName() + ": " + serviceName + " not supported service")
	}
	p.Service.SetArgs(map[string]interface{}{
		"config": p.config,
	})
	return nil
}

func (p *Provider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	return map[string]terraformutils.ServiceGenerator{
		"acls":   &ACLGenerator{},
		"topics": &TopicGenerator{},
	}
}

// ParseFilters reads the ID of an ACL as one value, whatever it contains. The
// filter gets the name of the service that imports ACLs.
func (Provider) ParseFilters(raw []string) ([]terraformutils.ResourceFilter, error) {
	var filters []terraformutils.ResourceFilter
	for _, rawFilter := range raw {
		_, isACL := kafkaACLFilterValue(rawFilter)
		if !isACL {
			parsed, err := terraformutils.ParseFilter(rawFilter)
			if err != nil {
				return nil, err
			}
			filters = append(filters, parsed...)
			continue
		}
		parsed, err := (&ACLGenerator{}).ParseFilter(rawFilter)
		if err != nil {
			return nil, err
		}
		for _, filter := range parsed {
			filter.ServiceName = "acls"
			filters = append(filters, filter)
		}
	}
	return filters, nil
}

func (p Provider) ValidateFilters(rawFilters, _ []string) error {
	_, err := p.ParseFilters(rawFilters)
	return err
}

func (Provider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{}
}

func (p *Provider) safeConfigMap() map[string]interface{} {
	config := map[string]interface{}{
		"bootstrap_servers": p.config.BootstrapServers,
		"kafka_version":     p.config.KafkaVersion,
		"tls_enabled":       p.config.TLSEnabled,
		"skip_tls_verify":   p.config.SkipTLSVerify,
	}
	if p.config.SASLMechanism != "" {
		config["sasl_mechanism"] = p.config.SASLMechanism
	}
	if p.config.SASLUsername != "" {
		config["sasl_username"] = p.config.SASLUsername
	}
	if p.config.SASLAWSRegion != "" {
		config["sasl_aws_region"] = p.config.SASLAWSRegion
	}
	if p.config.SASLAWSRoleARN != "" {
		config["sasl_aws_role_arn"] = p.config.SASLAWSRoleARN
	}
	if p.config.SASLAWSExternalID != "" {
		config["sasl_aws_external_id"] = p.config.SASLAWSExternalID
	}
	if p.config.SASLAWSProfile != "" {
		config["sasl_aws_profile"] = p.config.SASLAWSProfile
	}
	if len(p.config.SASLAWSSharedConfigFiles) > 0 {
		config["sasl_aws_shared_config_files"] = p.config.SASLAWSSharedConfigFiles
	}
	if p.config.SASLTokenURL != "" {
		config["sasl_token_url"] = p.config.SASLTokenURL
	}
	if len(p.config.SASLOAuthScopes) > 0 {
		config["sasl_oauth_scopes"] = p.config.SASLOAuthScopes
	}
	if p.config.CACert != "" {
		config["ca_cert"] = p.config.CACert
	}
	if p.config.ClientCert != "" {
		config["client_cert"] = p.config.ClientCert
	}
	if p.config.Timeout != 0 {
		config["timeout"] = p.config.Timeout
	}
	return config
}

func (p *Provider) safeConfigCTY() map[string]cty.Value {
	config := map[string]cty.Value{
		"bootstrap_servers": ctyStringList(p.config.BootstrapServers),
		"kafka_version":     cty.StringVal(p.config.KafkaVersion),
		"tls_enabled":       cty.BoolVal(p.config.TLSEnabled),
		"skip_tls_verify":   cty.BoolVal(p.config.SkipTLSVerify),
	}
	if p.config.SASLMechanism != "" {
		config["sasl_mechanism"] = cty.StringVal(p.config.SASLMechanism)
	}
	if p.config.SASLUsername != "" {
		config["sasl_username"] = cty.StringVal(p.config.SASLUsername)
	}
	if p.config.SASLAWSRegion != "" {
		config["sasl_aws_region"] = cty.StringVal(p.config.SASLAWSRegion)
	}
	if p.config.SASLAWSContainerAuthorizationTokenFile != "" {
		config["sasl_aws_container_authorization_token_file"] = cty.StringVal(p.config.SASLAWSContainerAuthorizationTokenFile)
	}
	if p.config.SASLAWSContainerCredentialsFullURI != "" {
		config["sasl_aws_container_credentials_full_uri"] = cty.StringVal(p.config.SASLAWSContainerCredentialsFullURI)
	}
	if p.config.SASLAWSRoleARN != "" {
		config["sasl_aws_role_arn"] = cty.StringVal(p.config.SASLAWSRoleARN)
	}
	if p.config.SASLAWSExternalID != "" {
		config["sasl_aws_external_id"] = cty.StringVal(p.config.SASLAWSExternalID)
	}
	if p.config.SASLAWSProfile != "" {
		config["sasl_aws_profile"] = cty.StringVal(p.config.SASLAWSProfile)
	}
	if len(p.config.SASLAWSSharedConfigFiles) > 0 {
		config["sasl_aws_shared_config_files"] = ctyStringList(p.config.SASLAWSSharedConfigFiles)
	}
	if p.config.SASLTokenURL != "" {
		config["sasl_token_url"] = cty.StringVal(p.config.SASLTokenURL)
	}
	if len(p.config.SASLOAuthScopes) > 0 {
		config["sasl_oauth_scopes"] = ctyStringList(p.config.SASLOAuthScopes)
	}
	if p.config.CACert != "" {
		config["ca_cert"] = cty.StringVal(p.config.CACert)
	}
	if p.config.ClientCert != "" {
		config["client_cert"] = cty.StringVal(p.config.ClientCert)
	}
	if p.config.Timeout != 0 {
		config["timeout"] = cty.NumberIntVal(int64(p.config.Timeout))
	}
	return config
}

func (p *Provider) configCTY() map[string]cty.Value {
	config := p.safeConfigCTY()
	if p.config.SASLPassword != "" {
		config["sasl_password"] = cty.StringVal(p.config.SASLPassword)
	}
	if p.config.ClientKey != "" {
		config["client_key"] = cty.StringVal(p.config.ClientKey)
	}
	if p.config.ClientKeyPassphrase != "" {
		config["client_key_passphrase"] = cty.StringVal(p.config.ClientKeyPassphrase)
	}
	if p.config.SASLAWSAccessKey != "" {
		config["sasl_aws_access_key"] = cty.StringVal(p.config.SASLAWSAccessKey)
	}
	if p.config.SASLAWSSecretKey != "" {
		config["sasl_aws_secret_key"] = cty.StringVal(p.config.SASLAWSSecretKey)
	}
	if p.config.SASLAWSSessionToken != "" {
		config["sasl_aws_token"] = cty.StringVal(p.config.SASLAWSSessionToken)
	}
	if p.config.SASLAWSCredsDebug {
		config["sasl_aws_creds_debug"] = cty.BoolVal(p.config.SASLAWSCredsDebug)
	}
	return config
}

func ctyStringList(values []string) cty.Value {
	ctyValues := make([]cty.Value, 0, len(values))
	for _, value := range values {
		ctyValues = append(ctyValues, cty.StringVal(value))
	}
	if len(ctyValues) == 0 {
		return cty.ListValEmpty(cty.String)
	}
	return cty.ListVal(ctyValues)
}
