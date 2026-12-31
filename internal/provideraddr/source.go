// SPDX-License-Identifier: Apache-2.0

package provideraddr

import "strings"

var providerSources = map[string]string{
	"auth0":         "auth0/auth0",
	"azuredevops":   "microsoft/azuredevops",
	"cloudflare":    "cloudflare/cloudflare",
	"commercetools": "labd/commercetools",
	"datadog":       "DataDog/datadog",
	"digitalocean":  "digitalocean/digitalocean",
	"fastly":        "fastly/fastly",
	"github":        "integrations/github",
	"gitlab":        "gitlabhq/gitlab",
	"grafana":       "grafana/grafana",
	"heroku":        "heroku/heroku",
	"honeycombio":   "honeycombio/honeycombio",
	"ibm":           "IBM-Cloud/ibm",
	"ionoscloud":    "ionos-cloud/ionoscloud",
	"kafka":         "Mongey/kafka",
	"keycloak":      "keycloak/keycloak",
	"launchdarkly":  "launchdarkly/launchdarkly",
	"linode":        "linode/linode",
	"logzio":        "logzio/logzio",
	"mackerel":      "mackerelio-labs/mackerel",
	"mikrotik":      "ddelnano/mikrotik",
	"myrasec":       "Myra-Security-GmbH/myrasec",
	"newrelic":      "newrelic/newrelic",
	"ns1":           "ns1-terraform/ns1",
	"octopusdeploy": "OctopusDeploy/octopusdeploy",
	"okta":          "okta/okta",
	"opal":          "opalsecurity/opal",
	"openstack":     "terraform-provider-openstack/openstack",
	"opsgenie":      "opsgenie/opsgenie",
	"pagerduty":     "PagerDuty/pagerduty",
	"panos":         "PaloAltoNetworks/panos",
	"rabbitmq":      "cyrilgdn/rabbitmq",
	"tencentcloud":  "tencentcloudstack/tencentcloud",
	"vultr":         "vultr/vultr",
	"xenorchestra":  "vatesfr/xenorchestra",
	"yandex":        "yandex-cloud/yandex",
}

// Source returns the registry namespace and provider type for an importer.
func Source(providerName string) string {
	if strings.Contains(providerName, "/") {
		return providerName
	}
	if source, ok := providerSources[providerName]; ok {
		return source
	}
	return "hashicorp/" + providerName
}

// Known reports whether a resource type belongs to a provider that Terraformer
// supports.
func Known(resourceType string) bool {
	name, _, ok := strings.Cut(resourceType, "_")
	switch name {
	case "aws", "azuread", "azurerm", "google", "helm", "kubernetes", "vault":
		return ok
	}
	_, known := providerSources[name]
	return ok && known
}
