// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/kinesis"
	kinesistypes "github.com/aws/aws-sdk-go-v2/service/kinesis/types"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/terraformutils"
)

var kinesisAllowEmptyValues = []string{"tags."}

type KinesisGenerator struct {
	AWSService
}

type kinesisOptionalResourceLoader struct {
	name  string
	load  func() error
	types []string
}

func (g *KinesisGenerator) loadOptionalResources(loaders []kinesisOptionalResourceLoader) error {
	for _, loader := range loaders {
		if err := g.loadOptional("Kinesis "+loader.name, loader.load, loader.types...); err != nil {
			return err
		}
	}
	return nil
}

func (g *KinesisGenerator) createResources(streamNames []string) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, resourceName := range streamNames {
		if !g.shouldAppendStreamResource(resourceName) {
			continue
		}
		resources = append(resources, newKinesisStreamResource(resourceName))
	}
	return resources
}

func newKinesisStreamResource(resourceName string) terraformutils.Resource {
	return terraformutils.NewResource(
		resourceName,
		resourceName,
		"aws_kinesis_stream",
		"aws",
		map[string]string{"name": resourceName},
		kinesisAllowEmptyValues,
		map[string]interface{}{})
}

func (g *KinesisGenerator) shouldLoadStreamChildren(streamName string) bool {
	if g.hasUntypedIDFilters() && !g.hasUntypedChildIDFilters() {
		return false
	}
	if g.hasUntypedChildIDFilters() || g.hasTypedFilterFor("kinesis_stream_consumer") || g.hasTypedFilterFor("kinesis_resource_policy") {
		return g.childIDFiltersAllowStream("kinesis_stream_consumer", streamName) ||
			g.childIDFiltersAllowStream("kinesis_resource_policy", streamName)
	}
	return g.streamAllowsChildDiscovery(streamName)
}

// Child IDs are ARNs that name their stream, so other streams need no read.
func (g *KinesisGenerator) childIDFiltersAllowStream(childType, streamName string) bool {
	if !g.hasUntypedChildIDFilters() && !g.hasTypedFilterFor(childType) {
		return false
	}
	for _, filter := range g.Filter {
		if filter.FieldPath != "id" || !filter.IsApplicable(childType) {
			continue
		}
		if !slices.ContainsFunc(filter.AcceptableValues, func(arn string) bool {
			_, path, _ := strings.Cut(arn, ":stream/")
			name, _, _ := strings.Cut(path, "/")
			return name == streamName
		}) {
			return false
		}
	}
	return true
}

func (g *KinesisGenerator) idFiltersAllowPolicy(resourceARN string) bool {
	return !slices.ContainsFunc(g.Filter, func(filter terraformutils.ResourceFilter) bool {
		return filter.FieldPath == "id" && filter.IsApplicable("kinesis_resource_policy") &&
			!slices.Contains(filter.AcceptableValues, resourceARN)
	})
}

func (g *KinesisGenerator) shouldLoadStreamConsumers(streamName string) bool {
	return g.shouldAppendStreamConsumers(streamName) || g.shouldLoadResourcePolicies(streamName)
}

func (g *KinesisGenerator) shouldAppendStreamConsumers(streamName string) bool {
	if g.hasUntypedIDFilters() && !g.hasUntypedChildIDFilters() {
		return false
	}
	if g.hasUntypedChildIDFilters() || g.hasTypedFilterFor("kinesis_stream_consumer") {
		return true
	}
	if g.hasTypedFilterFor("kinesis_resource_policy") {
		return false
	}
	return g.streamAllowsChildDiscovery(streamName)
}

func (g *KinesisGenerator) shouldLoadResourcePolicies(streamName string) bool {
	if g.hasUntypedIDFilters() {
		return g.hasUntypedChildIDFilters()
	}
	if g.hasTypedFilterFor("kinesis_resource_policy") {
		return true
	}
	if g.hasTypedFilterFor("kinesis_stream_consumer") {
		return false
	}
	return g.streamAllowsChildDiscovery(streamName)
}

func (g *KinesisGenerator) shouldAppendStreamResource(streamName string) bool {
	streamResource := newKinesisStreamResource(streamName)
	hasUntypedIDFilter := false
	for _, filter := range g.Filter {
		if filter.FieldPath != "id" {
			continue
		}
		if filter.ServiceName == "" {
			hasUntypedIDFilter = true
		}
		if filter.IsApplicable("kinesis_stream") && !filter.Filter(streamResource) {
			return false
		}
	}
	if g.hasTypedFilterFor("kinesis_stream") || hasUntypedIDFilter {
		return true
	}
	return !g.hasTypedFilterFor("kinesis_stream_consumer") && !g.hasTypedFilterFor("kinesis_resource_policy")
}

func (g *KinesisGenerator) streamAllowsChildDiscovery(streamName string) bool {
	if g.hasTypedNonIDStreamFilters() {
		return false
	}
	return g.streamMatchesExplicitIDFilters(streamName)
}

func (g *KinesisGenerator) streamMatchesExplicitIDFilters(streamName string) bool {
	streamResource := newKinesisStreamResource(streamName)
	for _, filter := range g.Filter {
		if filter.ServiceName != "" && filter.FieldPath == "id" && filter.IsApplicable("kinesis_stream") && !filter.Filter(streamResource) {
			return false
		}
	}
	return true
}

func (g *KinesisGenerator) hasTypedFilterFor(resourceType string) bool {
	for _, filter := range g.Filter {
		if filter.ServiceName != "" && filter.IsApplicable(resourceType) {
			return true
		}
	}
	return false
}

func (g *KinesisGenerator) hasTypedNonIDStreamFilters() bool {
	for _, filter := range g.Filter {
		if filter.ServiceName != "" && filter.FieldPath != "id" && filter.IsApplicable("kinesis_stream") {
			return true
		}
	}
	return false
}

func (g *KinesisGenerator) hasUntypedIDFilters() bool {
	for _, filter := range g.Filter {
		if filter.ServiceName == "" && filter.FieldPath == "id" {
			return true
		}
	}
	return false
}

func (g *KinesisGenerator) hasUntypedChildIDFilters() bool {
	for _, filter := range g.Filter {
		if filter.ServiceName != "" || filter.FieldPath != "id" {
			continue
		}
		for _, value := range filter.AcceptableValues {
			if strings.HasPrefix(value, "arn:") && strings.Contains(value, ":stream/") {
				return true
			}
		}
	}
	return false
}

func (g *KinesisGenerator) loadStreamChildren(svc *kinesisSDKReader, streamName string) error {
	output, err := svc.DescribeStreamSummary(context.TODO(), &kinesis.DescribeStreamSummaryInput{
		StreamName: &streamName,
	})
	if err != nil {
		if kinesisResourceMissing(err) {
			return nil
		}
		return g.skipOptional(fmt.Sprintf("Kinesis stream child resources for %q", streamName), err, "aws_kinesis_stream_consumer", "aws_kinesis_resource_policy")
	}
	if output.StreamDescriptionSummary == nil {
		return nil
	}
	streamARN := StringValue(output.StreamDescriptionSummary.StreamARN)
	if streamARN == "" {
		return nil
	}

	loadPolicies := g.shouldLoadResourcePolicies(streamName)
	appendConsumers := g.shouldAppendStreamConsumers(streamName)
	loaders := []kinesisOptionalResourceLoader{}
	if loadPolicies && g.idFiltersAllowPolicy(streamARN) {
		loaders = append(loaders, kinesisOptionalResourceLoader{
			types: []string{"aws_kinesis_resource_policy"},
			name:  fmt.Sprintf("resource policy for stream %s", streamName),
			load: func() error {
				return g.loadResourcePolicy(svc, streamARN, kinesisResourceName(streamName, "policy"))
			},
		})
	}
	if g.shouldLoadStreamConsumers(streamName) {
		loaders = append(loaders, kinesisOptionalResourceLoader{
			types: []string{"aws_kinesis_stream_consumer"},
			name:  fmt.Sprintf("stream consumers for %s", streamName),
			load: func() error {
				return g.loadStreamConsumers(svc, streamName, streamARN, loadPolicies, appendConsumers)
			},
		})
	}
	return g.loadOptionalResources(loaders)
}

func (g *KinesisGenerator) loadStreamConsumers(svc *kinesisSDKReader, streamName string, streamARN string, loadPolicies bool, appendConsumers bool) error {
	p := kinesis.NewListStreamConsumersPaginator(svc, &kinesis.ListStreamConsumersInput{StreamARN: &streamARN})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, consumer := range page.Consumers {
			consumerARN := StringValue(consumer.ConsumerARN)
			consumerName := StringValue(consumer.ConsumerName)
			g.countUnready(!appendConsumers || kinesisConsumerImportable(consumer), "aws_kinesis_stream_consumer", consumerARN, awsStateReason(string(consumer.ConsumerStatus)))
			if consumerARN == "" || consumerName == "" || !kinesisConsumerImportable(consumer) {
				continue
			}
			if appendConsumers {
				g.Resources = append(g.Resources, terraformutils.NewResource(
					consumerARN,
					kinesisResourceName(streamName, consumerName),
					"aws_kinesis_stream_consumer",
					"aws",
					map[string]string{
						"name":       consumerName,
						"stream_arn": streamARN,
					},
					kinesisAllowEmptyValues,
					map[string]interface{}{},
				))
			}
			if !loadPolicies || !g.idFiltersAllowPolicy(consumerARN) {
				continue
			}
			if err := g.loadOptionalResources([]kinesisOptionalResourceLoader{
				{types: []string{"aws_kinesis_resource_policy"}, name: fmt.Sprintf("resource policy for consumer %s", consumerName), load: func() error {
					return g.loadResourcePolicy(svc, consumerARN, kinesisResourceName(streamName, consumerName, "policy"))
				}},
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *KinesisGenerator) loadResourcePolicy(svc *kinesisSDKReader, resourceARN string, resourceName string) error {
	output, err := svc.GetResourcePolicy(context.TODO(), &kinesis.GetResourcePolicyInput{ResourceARN: &resourceARN})
	if err != nil {
		return err
	}
	policy := StringValue(output.Policy)
	if policy == "" {
		return nil
	}
	g.Resources = append(g.Resources, terraformutils.NewResource(
		resourceARN,
		resourceName,
		"aws_kinesis_resource_policy",
		"aws",
		map[string]string{
			"policy":       policy,
			"resource_arn": resourceARN,
		},
		kinesisAllowEmptyValues,
		map[string]interface{}{},
	))
	return nil
}

func kinesisConsumerImportable(consumer kinesistypes.Consumer) bool {
	return consumer.ConsumerStatus == kinesistypes.ConsumerStatusActive
}

func kinesisResourceName(parts ...string) string {
	segments := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			segments = append(segments, part)
		}
	}
	if len(segments) == 0 {
		return "kinesis_resource"
	}
	return strings.Join(segments, "/")
}

func kinesisResourceMissing(err error) bool {
	var resourceNotFound *kinesistypes.ResourceNotFoundException
	if errors.As(err, &resourceNotFound) {
		return true
	}
	var apiErr smithy.APIError
	return errors.As(err, &apiErr) && strings.Contains(strings.ToLower(apiErr.ErrorCode()), "resourcenotfound")
}

func (g *KinesisGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*kinesisSDKReader)(kinesis.NewFromConfig(config))

	var results *kinesis.ListStreamsOutput
	var request = kinesis.ListStreamsInput{}
	var err error

	for results == nil || *results.HasMoreStreams {
		results, err = svc.ListStreams(context.TODO(), &request)
		if err != nil {
			return err
		}

		g.Resources = append(g.Resources, g.createResources(results.StreamNames)...)
		for _, streamName := range results.StreamNames {
			if streamName == "" || !g.shouldLoadStreamChildren(streamName) {
				continue
			}
			if err := g.loadStreamChildren(svc, streamName); err != nil {
				return err
			}
		}

		if len(results.StreamNames) > 0 {
			request = kinesis.ListStreamsInput{
				ExclusiveStartStreamName: &results.StreamNames[len(results.StreamNames)-1],
			}
		}
	}
	return nil
}

// PostConvertHook keeps the exact text of a policy. The provider compares the
// text, so a heredoc with its extra line break would be a change.
func (g *KinesisGenerator) PostConvertHook() error {
	for i, resource := range g.Resources {
		if resource.InstanceInfo.Type != "aws_kinesis_resource_policy" {
			continue
		}
		policy, ok := resource.Item["policy"].(string)
		if !ok || policy == "" {
			continue
		}
		g.Resources[i].Item["policy"] = g.escapeAwsInterpolation(policy)
	}
	return nil
}
