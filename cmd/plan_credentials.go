// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/providers/kafka/planconfig"
	"github.com/chenrui333/terraformer/terraformutils"
)

// Keep the positional layout used by provider.Init, including empty credential
// slots. Apply the same projection when replaying or re-exporting older plans.
func savedPlanArgs(provider string, args []string, discovery bool) ([]string, error) {
	var count, secret int
	var endpoints []int
	switch provider {
	case "helm", "kubernetes":
		// Discovery takes at most a verbosity flag. Neither renderer needs
		// cluster settings, even when re-exporting a hand-edited plan.
		return nil, nil
	case "auth0":
		count, secret, endpoints = 3, 2, []int{0}
	case "commercetools":
		count, secret, endpoints = 6, 2, []int{4, 5}
	case "datadog":
		count, secret, endpoints = 4, 0, []int{2}
	case "github":
		count, secret, endpoints = 3, 1, []int{2}
		if len(args) > 2 && args[2] != "" {
			u, err := url.Parse(args[2])
			if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
				return nil, errors.New("github: use an HTTP or HTTPS base URL in plans")
			}
		}
	case "gitlab":
		count, secret, endpoints = 3, 1, []int{2}
	case "gmailfilter", "heroku":
		count, secret = 2, 0
	case "kafka":
		return savedKafkaArgs(args, discovery)
	case "keycloak":
		count, secret, endpoints = 10, 3, []int{0, 1}
		if len(args) > 6 && strings.Contains(args[6], "PRIVATE KEY-----") {
			return nil, errors.New("keycloak: use a CA certificate without a private key in plans")
		}
	case "logzio":
		count, secret, endpoints = 2, 0, []int{1}
	case "mackerel", "pagerduty":
		count, secret = 1, 0
	case "newrelic":
		count, secret = 3, 0
	case "octopusdeploy", "vault":
		count, secret, endpoints = 2, 1, []int{0}
	case "okta":
		count, secret, endpoints = 3, 1, []int{0, 2}
	case "opsgenie":
		count, secret = 2, 0
		// Keep the SDK's fixed regional hosts only. Older plans have no host.
		if len(args) > 1 {
			switch args[1] {
			case "", "api.opsgenie.com", "api.eu.opsgenie.com", "api.sandbox.opsgenie.com":
			default:
				return nil, errors.New("opsgenie: unsupported plan API host; regenerate the plan")
			}
		}
	case "rabbitmq":
		count, secret, endpoints = 3, 2, []int{0}
	default:
		return args, nil
	}
	if len(args) > count {
		return nil, fmt.Errorf("%s: unexpected plan arguments; regenerate the plan", provider)
	}
	for _, index := range endpoints {
		if index < len(args) && strings.ContainsAny(args[index], "@?#") {
			return nil, fmt.Errorf("%s: use plan endpoints without userinfo, queries or fragments", provider)
		}
	}
	if secret >= len(args) {
		return args, nil
	}
	public := slices.Clone(args)
	public[secret] = ""
	if provider == "datadog" && len(public) > 1 {
		public[1] = "" // application key in addition to the API key
	}
	return public, nil
}

func kafkaEnvBrokers() []string {
	var brokers []string
	for broker := range strings.SplitSeq(os.Getenv("KAFKA_BOOTSTRAP_SERVERS"), ",") {
		if broker = strings.TrimSpace(broker); broker != "" {
			brokers = append(brokers, broker)
		}
	}
	return brokers
}

func validateKafkaEndpoints(brokers []string, tokenURL string) error {
	// OAuth providers may put credentials in arbitrary query parameters.
	// Dropping the query silently could change the endpoint's behavior.
	if strings.ContainsAny(tokenURL, "@?#") {
		return errors.New("kafka: OAuth URL userinfo, queries and fragments can expose credentials; regenerate the plan with a plain endpoint URL")
	}
	if len(brokers) == 0 {
		return errors.New("kafka: bootstrap servers are required")
	}
	for _, broker := range brokers {
		if strings.TrimSpace(broker) == "" || strings.ContainsAny(broker, "@?#") {
			return errors.New("kafka: use host:port broker addresses in plans")
		}
	}
	return nil
}

func savedKafkaArgs(args []string, discovery bool) ([]string, error) {
	var config planconfig.Config
	if discovery {
		config.BootstrapServers = kafkaEnvBrokers()
	}
	if len(args) != 1 || json.Unmarshal([]byte(args[0]), &config) != nil {
		return nil, errors.New("kafka: invalid plan configuration; regenerate the plan")
	}
	if strings.Contains(config.CACert, "PRIVATE KEY-----") || strings.Contains(config.ClientCert, "PRIVATE KEY-----") {
		return nil, errors.New("kafka: use certificate bundles without private keys in plans")
	}
	if err := validateKafkaEndpoints(config.BootstrapServers, config.SASLTokenURL); err != nil {
		return nil, err
	}
	data, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	return []string{string(data)}, nil
}

func initSavedProvider(provider terraformutils.ProviderGenerator, args []string) error {
	name := provider.GetName()
	public, err := savedPlanArgs(name, args, false)
	if err != nil {
		return err
	}
	if renderer, ok := provider.(interface{ InitPlan([]string) error }); ok {
		return renderer.InitPlan(public)
	}
	// These adapters fall back to ambient credentials. Don't pair them with
	// a saved destination or set process environment from an editable plan.
	switch name {
	case "datadog":
		if len(public) > 2 {
			public[2] = ""
		}
	case "gitlab":
		// Rendering needs the group, not the discovery API endpoint.
		if len(public) > 1 {
			public = public[:1]
		}
	case "octopusdeploy":
		// The server is emitted into provider.tf, so preserve the target or fail.
		if len(public) > 0 && public[0] != "" && public[0] != os.Getenv("OCTOPUS_CLI_SERVER") {
			return errors.New("octopusdeploy: set OCTOPUS_CLI_SERVER to the trusted discovery server before replay")
		}
		public = nil
	case "vault", "gmailfilter":
		public = nil
	}
	return provider.Init(public)
}
