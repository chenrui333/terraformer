//go:build !tfm_select || !tfm_aws || !tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/configservice"
	"github.com/aws/aws-sdk-go-v2/service/kafka"
	"github.com/chenrui333/terraformer/internal/inventory"
	strict "sigs.k8s.io/json"
)

func init() {
	registerInventory("aws_msk_configuration", "kafka:ListConfigurations", inventoryMSKConfigurations)
	registerInventory("aws_msk_cluster", "config:SelectResourceConfig", inventoryMSKClusters)
	registerInventory("aws_msk_serverless_cluster", "config:SelectResourceConfig", inventoryMSKClusters)
}

func inventoryMSKConfigurations(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*kafkaSDKReader)(kafka.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListConfigurations(ctx, &kafka.ListConfigurationsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.Configurations == nil {
			return nil, errMessagingMetadata
		}
		for _, config := range p.Configurations {
			id, name := aws.ToString(config.Arn), aws.ToString(config.Name)
			if !computeID(c.Type, id) || !strings.HasPrefix(computeARN(id, "kafka", cfg.Region, account), "configuration/"+name+"/") || !seen.first(id) {
				return nil, errMessagingMetadata
			}
			var fields map[string]string
			if latest := config.LatestRevision; latest != nil {
				revision := aws.ToInt64(latest.Revision)
				if revision <= 0 {
					return nil, errMessagingMetadata
				}
				fields = map[string]string{"latest_revision": strconv.FormatInt(revision, 10)}
			}
			addObservation(c, account, id, name, account, false, fields)
		}
		return p.NextToken, nil
	})
}

// Native cluster responses can include ZooKeeper connection strings. Config
// cannot project individual fields inside arrays of objects; relationships
// and VpcConfigs contain only resource metadata and can be selected whole.
func inventoryMSKClusters(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	query := `SELECT arn, configuration.ClusterName, configuration.NumberOfBrokerNodes, configuration.BrokerNodeGroupInfo.ClientSubnets, configuration.BrokerNodeGroupInfo.SecurityGroups, relationships WHERE resourceType = 'AWS::MSK::Cluster'`
	if c.Type == "aws_msk_serverless_cluster" {
		query = `SELECT arn, configuration.ClusterName, configuration.VpcConfigs WHERE resourceType = 'AWS::MSK::ServerlessCluster'`
	}
	client := (*configserviceSDKReader)(configservice.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.SelectResourceConfig(ctx, &configservice.SelectResourceConfigInput{Expression: &query, NextToken: token})
		if err != nil {
			return nil, err
		}
		// Recording may be disabled or lag behind the live service.
		c.Status = inventory.Incomplete
		if p.Results == nil {
			return nil, errMessagingMetadata
		}
		for _, row := range p.Results {
			if err := inventoryMSKCluster(c, account, cfg.Region, row, seen); err != nil {
				return nil, err
			}
		}
		return p.NextToken, nil
	})
}

func inventoryMSKCluster(c *inventory.Collection, account, region, row string, seen computeSeen) error {
	var data struct {
		ARN           string `json:"arn"`
		Configuration struct {
			ClusterName         string
			NumberOfBrokerNodes *int32
			BrokerNodeGroupInfo struct{ ClientSubnets, SecurityGroups []string }
			VpcConfigs          []struct {
				SubnetIDs      []string `json:"SubnetIds"`
				SecurityGroups []string
			}
		} `json:"configuration"`
		Relationships []struct {
			Type string `json:"resourceType"`
			ID   string `json:"resourceId"`
		} `json:"relationships"`
	}
	if problems, err := strict.UnmarshalStrict([]byte(row), &data, strict.DisallowDuplicateFields); err != nil || len(problems) > 0 {
		return errMessagingMetadata
	}
	v := data.Configuration
	if !computeID(c.Type, data.ARN) || !strings.HasPrefix(computeARN(data.ARN, "kafka", region, account), "cluster/"+v.ClusterName+"/") || !seen.first(data.ARN) {
		return errMessagingMetadata
	}
	r := inventory.Resource{ID: data.ARN, Name: v.ClusterName, Ownership: "unknown", Evidence: []string{"config-recording"}}
	if c.Type == "aws_msk_cluster" {
		if n := v.NumberOfBrokerNodes; n != nil {
			if *n <= 0 {
				return errMessagingMetadata
			}
			r.Config = map[string]string{"number_of_broker_nodes": strconv.Itoa(int(*n))}
		}
		var config string
		for _, rel := range data.Relationships {
			if rel.Type == "AWS::MSK::Configuration" {
				if rel.ID == "" || config != "" && config != rel.ID {
					return errMessagingMetadata
				}
				config = rel.ID
			}
		}
		if config != "" {
			if !computeID("aws_msk_configuration", config) || computeARN(config, "kafka", region, account) == "" {
				return errMessagingMetadata
			}
			computeLinks(&r, "configuration", "aws_msk_configuration", config)
		}
		computeLinks(&r, "subnet", "aws_subnet", v.BrokerNodeGroupInfo.ClientSubnets...)
		computeLinks(&r, "security-group", "aws_security_group", v.BrokerNodeGroupInfo.SecurityGroups...)
	} else {
		for _, network := range v.VpcConfigs {
			computeLinks(&r, "subnet", "aws_subnet", network.SubnetIDs...)
			computeLinks(&r, "security-group", "aws_security_group", network.SecurityGroups...)
		}
	}
	for _, link := range r.Links {
		if !computeID(link.Type, link.ID) {
			return errMessagingMetadata
		}
	}
	c.Resources = append(c.Resources, r)
	return nil
}
