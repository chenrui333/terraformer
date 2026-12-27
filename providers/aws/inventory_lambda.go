//go:build !tfm_select || !tfm_aws || !tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/configservice"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdaschemas "github.com/aws/aws-sdk-go-v2/service/lambda/schemas"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
)

func init() {
	registerInventory("aws_lambda_event_source_mapping", "lambda:ListEventSourceMappings", inventoryEventSourceMappings)
	registerInventory("aws_lambda_alias", "config:SelectResourceConfig", inventoryLambdaAliases)
	registerInventory("aws_lambda_function_url", "config:SelectResourceConfig", inventoryFunctionURLs)
}

var kinesisStreamName = lazyregexp.New(`^[A-Za-z0-9_.-]{1,128}$`)

// lambdaFunctionPath splits a function ARN in the scanned account and region.
// The qualifier is empty for an unqualified ARN.
func lambdaFunctionPath(raw, region, account string) (name, qualifier string, ok bool) {
	path, ok := strings.CutPrefix(computeARN(raw, "lambda", region, account), "function:")
	name, qualifier, qualified := strings.Cut(path, ":")
	return name, qualifier, ok && computeID("aws_lambda_function", name) && qualified == (qualifier != "") && !strings.Contains(qualifier, ":")
}

// lambdaFunctionLinks relates an object to the function in a verified ARN, and
// to the alias if the qualifier is not a version.
func lambdaFunctionLinks(r *inventory.Resource, id, name string) {
	computeLinks(r, "function", "aws_lambda_function", name)
	if computeID("aws_lambda_alias", id) {
		computeLinks(r, "alias", "aws_lambda_alias", id)
	}
}

// Mappings can contain filter patterns, broker addresses and credential
// locations. Copy only the settings and references named here.
func inventoryEventSourceMappings(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*lambdaSDKReader)(lambda.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListEventSourceMappings(ctx, &lambda.ListEventSourceMappingsInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.EventSourceMappings == nil {
			return nil, errComputeMetadata
		}
		for i := range p.EventSourceMappings {
			v := &p.EventSourceMappings[i]
			id, target := aws.ToString(v.UUID), aws.ToString(v.FunctionArn)
			name, qualifier, ok := lambdaFunctionPath(target, cfg.Region, account)
			if !ok || !computeID(c.Type, id) || computeARN(aws.ToString(v.EventSourceMappingArn), "lambda", cfg.Region, account) != "event-source-mapping:"+id || !seen.first(id) {
				c.Status = inventory.Incomplete
				continue
			}
			r := addObservation(c, account, id, "", account, false, map[string]string{})
			if state := aws.ToString(v.State); state != "Enabled" && state != "Disabled" {
				r.Ownership = "unknown"
				r.Evidence = []string{"event-source-mapping-not-ready"}
			}
			lambdaFunctionLinks(r, target, name)
			inventory.SetOptional(r.Config, "function_qualifier", qualifier, true)
			source, link, ok := lambdaEventSource(v, cfg.Region)
			if !ok {
				c.Status = inventory.Incomplete
			}
			if link.ID != "" {
				r.Links = append(r.Links, link)
			}
			if v.DestinationConfig != nil && v.DestinationConfig.OnFailure != nil {
				link, ok := lambdaFailureDestination(aws.ToString(v.DestinationConfig.OnFailure.Destination), cfg.Region)
				if !ok {
					c.Status = inventory.Incomplete
				}
				if link.ID != "" {
					r.Links = append(r.Links, link)
				}
			}
			mappingFields(r.Config, v, source)
		}
		return p.NextMarker, nil
	})
}

// Lambda documents which sources accept each setting. A setting that the
// source cannot have is not set. Any other omission stays unrecorded.
func mappingFields(config map[string]string, v *lambdatypes.EventSourceMappingConfiguration, source string) {
	var queue, stream, kafka, other bool
	switch source {
	case "sqs":
		queue = true
	case "kinesis", "dynamodb":
		stream = true
	case "msk", "self-managed-kafka":
		kafka = true
	case "mq", "documentdb":
		other = true
	}
	inventory.SetOptional(config, "event_source", source, false)
	inventory.SetOptional(config, "state", aws.ToString(v.State), false)
	dataInt(config, "batch_size", v.BatchSize, false)
	dataInt(config, "maximum_batching_window_in_seconds", v.MaximumBatchingWindowInSeconds, false)
	dataInt(config, "maximum_retry_attempts", v.MaximumRetryAttempts, queue || other)
	dataInt(config, "maximum_record_age_in_seconds", v.MaximumRecordAgeInSeconds, queue || other)
	var bisect string
	if v.BisectBatchOnFunctionError != nil {
		bisect = strconv.FormatBool(*v.BisectBatchOnFunctionError)
	}
	inventory.SetOptional(config, "bisect_batch_on_function_error", bisect, queue || other)
	dataInt(config, "parallelization_factor", v.ParallelizationFactor, queue || kafka || other)
	dataInt(config, "tumbling_window_in_seconds", v.TumblingWindowInSeconds, queue || kafka || other)
	var concurrency *int32
	if v.ScalingConfig != nil {
		concurrency = v.ScalingConfig.MaximumConcurrency
	}
	dataInt(config, "maximum_concurrency", concurrency, v.ScalingConfig != nil || stream || kafka || other)
	inventory.SetOptional(config, "function_response_types", dataSet(v.FunctionResponseTypes), other || v.FunctionResponseTypes != nil && len(v.FunctionResponseTypes) == 0)
	inventory.SetOptional(config, "starting_position", string(v.StartingPosition), queue || source == "mq")
}

// lambdaEventSource names the kind of source and links it if the ARN alone
// identifies one resource type. An MSK ARN fits both provisioned and serverless
// clusters. An unrecognized service has no kind. False means bad metadata.
func lambdaEventSource(v *lambdatypes.EventSourceMappingConfiguration, region string) (string, inventory.Link, bool) {
	var link inventory.Link
	raw := aws.ToString(v.EventSourceArn)
	if (raw == "") == (v.SelfManagedEventSource == nil) {
		return "", link, false
	}
	if raw == "" {
		return "self-managed-kafka", link, true
	}
	a, ok := lambdaReference(raw, region)
	if !ok {
		return "", link, false
	}
	switch a.Service {
	case "sqs":
		link, err := messagingQueueLink(raw, region, "event-source")
		return a.Service, link, err == nil
	case "kinesis":
		// An enhanced fan-out consumer extends the ARN of its stream.
		path, ok := strings.CutPrefix(a.Resource, "stream/")
		stream, consumer, extended := strings.Cut(path, "/")
		if !ok || !kinesisStreamName.MatchString(stream) || extended && !strings.HasPrefix(consumer, "consumer/") {
			return a.Service, link, false
		}
		return a.Service, inventory.Link{Relation: "event-source", Type: "aws_kinesis_stream", ID: strings.TrimSuffix(raw, "/"+consumer), Account: a.AccountID, Region: a.Region}, true
	case "dynamodb":
		path, ok := strings.CutPrefix(a.Resource, "table/")
		table, label, _ := strings.Cut(path, "/stream/")
		if !ok || label == "" || !computeID("aws_dynamodb_table", table) {
			return a.Service, link, false
		}
		return a.Service, inventory.Link{Relation: "event-source", Type: "aws_dynamodb_table", ID: table, Account: a.AccountID, Region: a.Region}, true
	case "kafka":
		return "msk", link, true
	case "mq":
		return "mq", link, true
	case "rds":
		return "documentdb", link, true
	}
	return "", link, true
}

// lambdaFailureDestination links a queue or topic. A bucket ARN has no account
// or region, and a Kafka topic has no resource, so neither is recorded.
func lambdaFailureDestination(raw, region string) (inventory.Link, bool) {
	var link inventory.Link
	if raw == "" || strings.HasPrefix(raw, "kafka://") {
		return link, true
	}
	a, err := arn.Parse(raw)
	if err != nil {
		return link, false
	}
	switch a.Service {
	case "sqs":
		link, err := messagingQueueLink(raw, region, "failure-destination")
		return link, err == nil
	case "sns":
		if _, ok := lambdaReference(raw, region); !ok || !computeID("aws_sns_topic", raw) {
			return link, false
		}
		return inventory.Link{Relation: "failure-destination", Type: "aws_sns_topic", ID: raw, Account: a.AccountID, Region: a.Region}, true
	}
	return link, true
}

// A source or destination can be in another account or region.
func lambdaReference(raw, region string) (arn.ARN, bool) {
	a, err := arn.Parse(raw)
	return a, err == nil && a.Partition == inventory.AWSPartition(region) && inventory.AWSPartition(a.Region) == a.Partition && accountNumber.MatchString(a.AccountID)
}

// Lambda lists aliases and URLs only per function, and ListFunctions returns
// environment variables. Take function names from AWS Config instead. Recording
// is optional and can lag, so names alone never establish absence. They do if
// Lambda answered for as many functions as it counts in the account and region,
// both before and after the reads. The count includes no function settings.
func lambdaFunctionNames(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection, visit func(string) error) error {
	const query = `SELECT arn, configuration.functionName WHERE resourceType = 'AWS::Lambda::Function'`
	client := (*configserviceSDKReader)(configservice.NewFromConfig(cfg))
	before, live := int64(-1), int64(0)
	err := computeNames(ctx, c, func(token *string) ([]string, *string, error) {
		p, err := client.SelectResourceConfig(ctx, &configservice.SelectResourceConfigInput{Expression: aws.String(query), NextToken: token})
		if err != nil {
			return nil, nil, err
		}
		c.Status = inventory.Incomplete
		if p.Results == nil {
			return nil, nil, errComputeMetadata
		}
		if token == nil {
			before = lambdaFunctionCount(ctx, cfg)
		}
		names := make([]string, len(p.Results))
		for i, row := range p.Results {
			var data struct {
				ARN           string
				Configuration struct{ FunctionName string }
			}
			if json.Unmarshal([]byte(row), &data) != nil {
				return nil, nil, errComputeMetadata
			}
			name, qualifier, ok := lambdaFunctionPath(data.ARN, cfg.Region, account)
			if !ok || qualifier != "" || name != data.Configuration.FunctionName {
				return nil, nil, errComputeMetadata
			}
			names[i] = name
		}
		return names, p.NextToken, nil
	}, func(name string) error {
		err := visit(name)
		if lambdaResourceNotFound(err) {
			return nil // Config still records a deleted function.
		}
		if err == nil {
			live++
		}
		return err
	})
	if err == nil && live == before && lambdaFunctionCount(ctx, cfg) == before {
		c.Status = inventory.Complete
	}
	return err
}

// lambdaFunctionCount returns -1 if Lambda does not report the number. A denied
// or failed read leaves the collection incomplete and hides nothing.
func lambdaFunctionCount(ctx context.Context, cfg aws.Config) int64 {
	var flags sdkFlags
	client := (*lambdaSDKReader)(lambda.NewFromConfig(cfg, func(o *lambda.Options) { o.Protocol = flags.wrap(o.Protocol) }))
	//listcheck:allow error -1 never equals a count, so the collection stays incomplete
	out, err := client.GetAccountSettings(ctx, &lambda.GetAccountSettingsInput{})
	if err != nil || out.AccountUsage == nil || flags.seen[lambdaschemas.AccountUsage_FunctionCount] != 1 {
		return -1
	}
	return out.AccountUsage.FunctionCount
}

func inventoryLambdaAliases(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*lambdaSDKReader)(lambda.NewFromConfig(cfg))
	return lambdaFunctionNames(ctx, cfg, account, c, func(function string) error {
		seen := computeSeen{}
		return inventoryPages(ctx, c, func(token *string) (*string, error) {
			p, err := client.ListAliases(ctx, &lambda.ListAliasesInput{FunctionName: &function, Marker: token})
			if err != nil {
				return nil, err
			}
			if p.Aliases == nil {
				return nil, errComputeMetadata
			}
			for _, v := range p.Aliases {
				id, alias := aws.ToString(v.AliasArn), aws.ToString(v.Name)
				name, qualifier, ok := lambdaFunctionPath(id, cfg.Region, account)
				if !ok || name != function || qualifier != alias || !computeID(c.Type, id) || !seen.first(id) {
					return nil, errComputeMetadata
				}
				config := map[string]string{}
				inventory.SetOptional(config, "function_version", aws.ToString(v.FunctionVersion), false)
				if routing := v.RoutingConfig; routing != nil {
					weights := make([]string, 0, len(routing.AdditionalVersionWeights))
					for version, weight := range routing.AdditionalVersionWeights {
						weights = append(weights, version+"="+strconv.FormatFloat(weight, 'f', -1, 64))
					}
					inventory.SetOptional(config, "additional_version_weights", dataSet(weights), len(weights) == 0)
				}
				r := addObservation(c, account, id, alias, account, false, config)
				computeLinks(r, "function", "aws_lambda_function", function)
			}
			return p.NextMarker, nil
		})
	})
}

func inventoryFunctionURLs(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*lambdaSDKReader)(lambda.NewFromConfig(cfg))
	return lambdaFunctionNames(ctx, cfg, account, c, func(function string) error {
		seen := computeSeen{}
		return inventoryPages(ctx, c, func(token *string) (*string, error) {
			p, err := client.ListFunctionUrlConfigs(ctx, &lambda.ListFunctionUrlConfigsInput{FunctionName: &function, Marker: token})
			if err != nil {
				return nil, err
			}
			if p.FunctionUrlConfigs == nil {
				return nil, errComputeMetadata
			}
			for i := range p.FunctionUrlConfigs {
				v := &p.FunctionUrlConfigs[i]
				target := aws.ToString(v.FunctionArn)
				name, qualifier, ok := lambdaFunctionPath(target, cfg.Region, account)
				id := lambdaFunctionURLImportID(name, qualifier)
				if !ok || name != function || !computeID(c.Type, id) || !seen.first(id) {
					return nil, errComputeMetadata
				}
				config := map[string]string{}
				inventory.SetOptional(config, "authorization_type", string(v.AuthType), false)
				inventory.SetOptional(config, "invoke_mode", string(v.InvokeMode), false)
				if cors := v.Cors; cors != nil {
					config["cors_configured"] = strconv.FormatBool(aws.ToBool(cors.AllowCredentials) || aws.ToInt32(cors.MaxAge) != 0 ||
						len(cors.AllowHeaders)+len(cors.AllowMethods)+len(cors.AllowOrigins)+len(cors.ExposeHeaders) != 0)
				}
				// The endpoint is omitted: with no authorization, it is public.
				r := addObservation(c, account, id, id, account, false, config)
				lambdaFunctionLinks(r, target, name)
			}
			return p.NextMarker, nil
		})
	})
}
