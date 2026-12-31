// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_lambda_function_event_invoke_config", "config:SelectResourceConfig", inventoryInvokeConfigs)
	registerInventory("aws_lambda_provisioned_concurrency_config", "config:SelectResourceConfig", inventoryProvisionedConcurrency)
	registerInventory(transitGatewayPolicyTableResourceType, "ec2:DescribeTransitGatewayPolicyTables", inventoryPolicyTables)
	registerInventory(transitGatewayPolicyTableAssociationType, "ec2:DescribeTransitGatewayPolicyTables", inventoryPolicyTables)
	registerInventory(transitGatewayPrefixListReferenceResourceType, "ec2:DescribeTransitGatewayRouteTables", inventoryPrefixListReferences)
	registerInventory("aws_db_proxy_default_target_group", "rds:DescribeDBProxies", inventoryProxyPools)
}

func inventoryInvokeConfigs(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*lambdaSDKReader)(lambda.NewFromConfig(cfg))
	return lambdaFunctionNames(ctx, cfg, account, c, func(function string) error {
		seen := computeSeen{}
		return inventoryPages(ctx, c, func(token *string) (*string, error) {
			p, err := client.ListFunctionEventInvokeConfigs(ctx, &lambda.ListFunctionEventInvokeConfigsInput{FunctionName: &function, Marker: token})
			if err != nil {
				return nil, err
			}
			if p.FunctionEventInvokeConfigs == nil {
				return nil, errComputeMetadata
			}
			for i := range p.FunctionEventInvokeConfigs {
				v := &p.FunctionEventInvokeConfigs[i]
				target := aws.ToString(v.FunctionArn)
				name, qualifier, ok := lambdaFunctionPath(target, cfg.Region, account)
				// Lambda reports the unpublished version for a function
				// without a qualifier. The configuration is the same.
				if qualifier == "$LATEST" {
					qualifier = ""
				}
				id := lambdaFunctionURLImportID(name, qualifier)
				if !ok || name != function || !computeID(c.Type, id) || !seen.first(id) {
					return nil, errComputeMetadata
				}
				config := map[string]string{}
				dataInt(config, "maximum_event_age_in_seconds", v.MaximumEventAgeInSeconds, true)
				dataInt(config, "maximum_retry_attempts", v.MaximumRetryAttempts, true)
				r := addObservation(c, account, id, id, account, false, config)
				lambdaFunctionLinks(r, target, name)
				var failure, success string
				if d := v.DestinationConfig; d != nil {
					if d.OnFailure != nil {
						failure = aws.ToString(d.OnFailure.Destination)
					}
					if d.OnSuccess != nil {
						success = aws.ToString(d.OnSuccess.Destination)
					}
				}
				if err := lambdaDestination(r, "failure", failure, cfg.Region); err != nil {
					return nil, err
				}
				if err := lambdaDestination(r, "success", success, cfg.Region); err != nil {
					return nil, err
				}
			}
			return p.NextMarker, nil
		})
	})
}

// lambdaDestination records where Lambda sends the result of an asynchronous
// call. A destination that it cannot read is an error: a status would be lost,
// because lambdaFunctionNames resets it when the counts agree.
func lambdaDestination(r *inventory.Resource, outcome, raw, region string) error {
	field, relation := outcome+"_destination", outcome+"-destination"
	if raw == "" {
		inventory.SetOptional(r.Config, field, "", true)
		return nil
	}
	a, err := arn.Parse(raw)
	if err != nil {
		return errComputeMetadata
	}
	add := func(kind, id string) {
		r.Links = append(r.Links, inventory.Link{Relation: relation, Type: kind, ID: id, Account: a.AccountID, Region: a.Region})
	}
	service := a.Service
	if service == "s3" {
		// Only failures can go to a bucket. Its ARN names no account or region.
		if outcome != "failure" || a.Partition != inventory.AWSPartition(region) || a.Region != "" || a.AccountID != "" || !computeID("aws_s3_bucket", a.Resource) {
			return errComputeMetadata
		}
		r.Links = append(r.Links, inventory.Link{Relation: relation, Type: "aws_s3_bucket", ID: a.Resource, Inferred: true})
	} else if _, ok := lambdaReference(raw, region); !ok {
		return errComputeMetadata
	}
	switch service {
	case "s3":
	case "sns", "sqs":
		link, ok := lambdaFailureDestination(raw, region)
		if !ok || link.ID == "" {
			return errComputeMetadata
		}
		link.Relation = relation
		r.Links = append(r.Links, link)
	case "events":
		bus, ok := strings.CutPrefix(a.Resource, "event-bus/")
		if !ok || !computeID("aws_cloudwatch_event_bus", bus) {
			return errComputeMetadata
		}
		add("aws_cloudwatch_event_bus", bus)
	case "lambda":
		name, qualifier, ok := lambdaFunctionPath(raw, a.Region, a.AccountID)
		if !ok {
			return errComputeMetadata
		}
		add("aws_lambda_function", name)
		if computeID("aws_lambda_alias", raw) {
			add("aws_lambda_alias", raw)
		} else if qualifier != "" {
			service += ":" + qualifier // No type stands for a version.
		}
	default:
		return errComputeMetadata
	}
	inventory.SetOptional(r.Config, field, service, false)
	return nil
}

func inventoryProvisionedConcurrency(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*lambdaSDKReader)(lambda.NewFromConfig(cfg))
	return lambdaFunctionNames(ctx, cfg, account, c, func(function string) error {
		seen := computeSeen{}
		return inventoryPages(ctx, c, func(token *string) (*string, error) {
			p, err := client.ListProvisionedConcurrencyConfigs(ctx, &lambda.ListProvisionedConcurrencyConfigsInput{FunctionName: &function, Marker: token})
			if err != nil {
				return nil, err
			}
			if p.ProvisionedConcurrencyConfigs == nil {
				return nil, errComputeMetadata
			}
			for i := range p.ProvisionedConcurrencyConfigs {
				v := &p.ProvisionedConcurrencyConfigs[i]
				target := aws.ToString(v.FunctionArn)
				name, qualifier, ok := lambdaFunctionPath(target, cfg.Region, account)
				id := lambdaProvisionedConcurrencyConfigImportID(name, qualifier)
				if !ok || name != function || !computeID(c.Type, id) || !seen.first(id) {
					return nil, errComputeMetadata
				}
				config := map[string]string{}
				dataInt(config, "provisioned_concurrent_executions", v.RequestedProvisionedConcurrentExecutions, false)
				inventory.SetOptional(config, "status", string(v.Status), false)
				// Application Auto Scaling can change the number.
				r := addObservation(c, account, id, "", account, false, config)
				networkNotReady(r, v.Status == lambdatypes.ProvisionedConcurrencyStatusEnumReady)
				lambdaFunctionLinks(r, target, name)
			}
			return p.NextMarker, nil
		})
	})
}

// EC2 names no owner for a policy table or its associations.
func inventoryPolicyTables(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeTransitGatewayPolicyTables(ctx, &ec2.DescribeTransitGatewayPolicyTablesInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.TransitGatewayPolicyTables == nil {
			return nil, errComputeMetadata
		}
		for i := range p.TransitGatewayPolicyTables {
			v := &p.TransitGatewayPolicyTables[i]
			id := aws.ToString(v.TransitGatewayPolicyTableId)
			if !computeID(transitGatewayPolicyTableResourceType, id) || !seen.first(id) || v.State == "" {
				c.Status = inventory.Incomplete
				continue
			}
			if v.State == ec2types.TransitGatewayPolicyTableStateDeleted {
				continue
			}
			if c.Type == transitGatewayPolicyTableResourceType {
				r := networkItem(c, account, id, "", false, map[string]string{"state": string(v.State)})
				r.VetControllers(ec2TagMap(v.Tags))
				if gateway := aws.ToString(v.TransitGatewayId); computeID("aws_ec2_transit_gateway", gateway) {
					networkLink(r, "transit-gateway", "aws_ec2_transit_gateway", gateway, "")
				} else {
					c.Status = inventory.Incomplete
				}
				continue
			}
			err := inventoryPages(ctx, c, func(next *string) (*string, error) {
				children, err := client.GetTransitGatewayPolicyTableAssociations(ctx, &ec2.GetTransitGatewayPolicyTableAssociationsInput{TransitGatewayPolicyTableId: &id, NextToken: next})
				if err != nil {
					return nil, err
				}
				if children.Associations == nil {
					return nil, errComputeMetadata
				}
				for _, a := range children.Associations {
					key := transitGatewayCompositeID(id, aws.ToString(a.TransitGatewayAttachmentId))
					if aws.ToString(a.TransitGatewayPolicyTableId) != id || !computeID(c.Type, key) {
						c.Status = inventory.Incomplete
						continue
					}
					// An attachment can have ended associations next to a new one.
					if a.State == ec2types.TransitGatewayAssociationStateDisassociated {
						continue
					}
					if !seen.first(key) {
						c.Status = inventory.Incomplete
						continue
					}
					r := networkItem(c, account, key, "", false, map[string]string{"state": string(a.State), "resource_type": string(a.ResourceType)})
					if r != nil {
						networkLink(r, "policy-table", transitGatewayPolicyTableResourceType, id, "")
					}
				}
				return children.NextToken, nil
			})
			if err != nil {
				if err := sharedChildError(c, err); err != nil {
					return nil, err
				}
			}
		}
		return p.NextToken, nil
	})
}

func inventoryPrefixListReferences(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeTransitGatewayRouteTables(ctx, &ec2.DescribeTransitGatewayRouteTablesInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.TransitGatewayRouteTables == nil {
			return nil, errComputeMetadata
		}
		for i := range p.TransitGatewayRouteTables {
			table := aws.ToString(p.TransitGatewayRouteTables[i].TransitGatewayRouteTableId)
			if !computeID("aws_ec2_transit_gateway_route_table", table) || !seen.first(table) {
				c.Status = inventory.Incomplete
				continue
			}
			if p.TransitGatewayRouteTables[i].State == ec2types.TransitGatewayRouteTableStateDeleted {
				continue
			}
			err := inventoryPages(ctx, c, func(next *string) (*string, error) {
				children, err := client.GetTransitGatewayPrefixListReferences(ctx, &ec2.GetTransitGatewayPrefixListReferencesInput{TransitGatewayRouteTableId: &table, NextToken: next})
				if err != nil {
					return nil, err
				}
				if children.TransitGatewayPrefixListReferences == nil {
					return nil, errComputeMetadata
				}
				for j := range children.TransitGatewayPrefixListReferences {
					v := &children.TransitGatewayPrefixListReferences[j]
					list := aws.ToString(v.PrefixListId)
					key := transitGatewayCompositeID(table, list)
					if aws.ToString(v.TransitGatewayRouteTableId) != table || !seen.first(key) {
						c.Status = inventory.Incomplete
						continue
					}
					fields := map[string]string{"state": string(v.State)}
					dataBool(fields, "blackhole", v.Blackhole)
					r := networkItem(c, account, key, "", false, fields)
					if r == nil {
						continue
					}
					networkLink(r, "route-table", "aws_ec2_transit_gateway_route_table", table, "")
					owner := aws.ToString(v.PrefixListOwnerId)
					if owner == "AWS" {
						owner = "" // The account of a link is a number.
					} else if owner != "" && !networkAccount(owner) {
						c.Status = inventory.Incomplete
						continue
					}
					networkLink(r, "prefix-list", "aws_ec2_managed_prefix_list", list, owner)
				}
				return children.NextToken, nil
			})
			if err != nil {
				if err := sharedChildError(c, err); err != nil {
					return nil, err
				}
			}
		}
		return p.NextToken, nil
	})
}

// Every proxy has one default target group, which nobody can create or delete.
// Its initialization query can contain anything and stays out.
func inventoryProxyPools(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	db := (*rdsSDKReader)(rds.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := db.DescribeDBProxies(ctx, &rds.DescribeDBProxiesInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.DBProxies == nil {
			return nil, errDataShape
		}
		for i := range p.DBProxies {
			name, raw := aws.ToString(p.DBProxies[i].DBProxyName), p.DBProxies[i].DBProxyArn
			if !computeID(c.Type, name) || !seen.first(name) || raw != nil && !strings.HasPrefix(computeARN(*raw, "rds", cfg.Region, account), "db-proxy:") {
				c.Status = inventory.Incomplete
				continue
			}
			found := false
			err := inventoryPages(ctx, c, func(next *string) (*string, error) {
				groups, err := db.DescribeDBProxyTargetGroups(ctx, &rds.DescribeDBProxyTargetGroupsInput{DBProxyName: &name, Marker: next})
				if err != nil {
					return nil, err
				}
				for j := range groups.TargetGroups {
					g := &groups.TargetGroups[j]
					if aws.ToString(g.DBProxyName) != name || aws.ToBool(g.IsDefault) && found {
						c.Status = inventory.Incomplete
						continue
					}
					if !aws.ToBool(g.IsDefault) {
						continue
					}
					found = true
					fields := map[string]string{}
					if pool := g.ConnectionPoolConfig; pool != nil {
						dataInt(fields, "connection_borrow_timeout", pool.ConnectionBorrowTimeout, false)
						dataInt(fields, "max_connections_percent", pool.MaxConnectionsPercent, false)
						dataInt(fields, "max_idle_connections_percent", pool.MaxIdleConnectionsPercent, false)
						inventory.SetOptional(fields, "session_pinning_filters", dataSet(pool.SessionPinningFilters), len(pool.SessionPinningFilters) == 0)
					}
					r := s.observe(name, g.TargetGroupArn, "rds", "target-group:", false, fields)
					dataLink(r, "proxy", "aws_db_proxy", name)
				}
				return groups.Marker, nil
			})
			if err == nil && !found {
				c.Status = inventory.Incomplete
			}
			if err != nil {
				if err := sharedChildError(c, err); err != nil {
					return nil, err
				}
			}
		}
		return p.Marker, nil
	})
}
