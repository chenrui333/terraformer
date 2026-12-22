// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"

	es "github.com/aws/aws-sdk-go-v2/service/elasticsearchservice"
	estypes "github.com/aws/aws-sdk-go-v2/service/elasticsearchservice/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

var esAllowEmptyValues = []string{"tags."}

type EsGenerator struct {
	AWSService
}

func (g *EsGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := es.NewFromConfig(config)

	// Unfiltered lists include OpenSearch domains, which the opensearch service owns.
	domainNames, err := svc.ListDomainNames(context.TODO(), &es.ListDomainNamesInput{EngineType: estypes.EngineTypeElasticsearch})
	if err != nil {
		return err
	}

	for _, domainName := range domainNames.DomainNames {
		g.Resources = append(g.Resources, terraformutils.NewResource(
			StringValue(domainName.DomainName),
			StringValue(domainName.DomainName),
			"aws_elasticsearch_domain",
			"aws",
			map[string]string{
				"domain_name": StringValue(domainName.DomainName),
			},
			esAllowEmptyValues,
			map[string]interface{}{},
		))
	}

	return nil
}

func (g *EsGenerator) PostConvertHook() error {
	terraformutils.EscapeResourceLiterals(g.Resources)
	for _, r := range g.Resources {
		if r.InstanceInfo.Type != "aws_elasticsearch_domain" {
			continue
		}
		if r.InstanceState.Attributes["cognito_options.0.enabled"] == "false" {
			delete(r.Item, "cognito_options")
		}
		if r.InstanceState.Attributes["cluster_config.0.warm_count"] == "0" {
			delete(r.Item["cluster_config"].([]interface{})[0].(map[string]interface{}), "warm_count")
		}
	}
	return nil
}
