// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"

	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/aws/aws-sdk-go-v2/aws"
)

var AsgAllowEmptyValues = []string{"tags."}

type AutoScalingGenerator struct {
	AWSService
}

// Each selected type has either an explicit set of parent groups or nil
// (all groups). Launch resources are independent of group discovery.
func (g *AutoScalingGenerator) groupScope() map[string]map[string]bool {
	scope := map[string]map[string]bool{}
	for _, kind := range []string{"autoscaling_group", "autoscaling_lifecycle_hook", "autoscaling_schedule", "autoscaling_policy"} {
		if !g.wantsScaling(kind) {
			continue
		}
		if kind == "autoscaling_group" {
			scope[kind] = awsLookupValues(g.Filter, kind, "id", "name")
			continue
		}
		groups := awsLookupValues(g.Filter, kind, "autoscaling_group_name")
		if ids := awsLookupValues(g.Filter, kind, "id"); ids != nil {
			selected := map[string]bool{}
			for id := range ids {
				group, name, _ := strings.Cut(id, "/")
				if group != "" && name != "" && (groups == nil || groups[group]) {
					selected[group] = true
				}
			}
			groups = selected
		}
		scope[kind] = groups
	}
	return scope
}

func (g *AutoScalingGenerator) wantsScaling(kind string) bool {
	return selectsAWSResource(g.Filter, []string{"autoscaling_", "launch_configuration", "launch_template"}, kind)
}

func (g *AutoScalingGenerator) loadAutoScalingGroups(svc *autoscalingSDKReader) error {
	scope := g.groupScope()
	names := map[string]bool{}
	for _, groups := range scope {
		if groups == nil {
			return g.loadGroups(svc, scope, nil)
		}
		maps.Copy(names, groups)
	}
	for batch := range slices.Chunk(slices.Sorted(maps.Keys(names)), 50) {
		if err := g.loadGroups(svc, scope, batch); err != nil {
			return err
		}
	}
	return nil
}

func (g *AutoScalingGenerator) loadGroups(svc *autoscalingSDKReader, scope map[string]map[string]bool, names []string) error {
	seen := awsPageTokens{}
	p := autoscaling.NewDescribeAutoScalingGroupsPaginator(svc, &autoscaling.DescribeAutoScalingGroupsInput{
		AutoScalingGroupNames: names, IncludeManagedResources: aws.Bool(false),
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeAutoScalingGroups", page.NextToken, false); err != nil {
			return err
		}
		for _, asg := range page.AutoScalingGroups {
			resourceName := StringValue(asg.AutoScalingGroupName)
			if resourceName == "" {
				continue
			}
			if managed := managedNodeGroup(asg.Tags); managed || StringValue(asg.Status) != "" {
				reason, detail := importreport.ReasonNotReady, "group is not in a stable state"
				if managed {
					reason, detail = importreport.ReasonProviderManaged, "EKS owns this node group and its scaling resources"
				}
				if err := g.skipScalingGroup(reason, scope, resourceName, detail); err != nil {
					return err
				}
				continue
			}
			// The filters can select only children, which leaves the group itself.
			g.foundObject("aws_autoscaling_group", resourceName, resourceName)
			for _, loader := range []struct {
				kind string
				load func(*autoscalingSDKReader, string) error
			}{
				{"autoscaling_lifecycle_hook", g.loadHooks},
				{"autoscaling_schedule", g.loadSchedules},
				{"autoscaling_policy", g.loadPolicies},
			} {
				if groups, ok := scope[loader.kind]; ok && (groups == nil || groups[resourceName]) {
					if err := g.loadOptional(loader.kind+" for "+resourceName, func() error {
						return loader.load(svc, resourceName)
					}, loader.kind); err != nil {
						return err
					}
				}
			}
			if groups, ok := scope["autoscaling_group"]; !ok || groups != nil && !groups[resourceName] {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				resourceName,
				resourceName,
				"aws_autoscaling_group",
				"aws",
				map[string]string{
					"force_delete":                     "false",
					"force_delete_warm_pool":           "false",
					"ignore_failed_scaling_activities": "false",
					"metrics_granularity":              "1Minute",
					"wait_for_capacity_timeout":        "10m",
				},
				AsgAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func (g *AutoScalingGenerator) skipScalingGroup(reason importreport.Reason, scope map[string]map[string]bool, group, detail string) error {
	// Withholding a group also prevents discovery of its selected children.
	for _, filter := range g.Filter {
		kind := filter.ServiceName
		if filter.FieldPath != "id" || kind == "autoscaling_group" || !scope[kind][group] {
			continue
		}
		for _, id := range filter.AcceptableValues {
			if strings.HasPrefix(id, group+"/") {
				if err := g.skipResource(reason, kind, id, detail); err != nil {
					return err
				}
			}
		}
	}
	return g.skipResource(reason, "autoscaling_group", group, detail)
}

func managedNodeGroup(tags []types.TagDescription) bool {
	return slices.ContainsFunc(tags, func(tag types.TagDescription) bool {
		return StringValue(tag.Key) == "eks:nodegroup-name" && StringValue(tag.Value) != ""
	})
}

func (g *AutoScalingGenerator) addChild(kind, group, name string) {
	// The provider importer demands exactly two slash-separated parts.
	if name == "" || strings.Contains(group, "/") || strings.Contains(name, "/") {
		return
	}
	id := group + "/" + name
	r := terraformutils.NewSimpleResource(id, awsResourceNameWithLengths(group, name), kind, "aws", nil)
	g.Resources = append(g.Resources, awsImportFirst(r, id))
}

func (g *AutoScalingGenerator) loadHooks(svc *autoscalingSDKReader, group string) error {
	// DescribeLifecycleHooks has no continuation token.
	out, err := svc.DescribeLifecycleHooks(context.TODO(), &autoscaling.DescribeLifecycleHooksInput{AutoScalingGroupName: &group})
	if err != nil {
		return err
	}
	for _, hook := range out.LifecycleHooks {
		name := StringValue(hook.LifecycleHookName)
		if strings.HasPrefix(name, "CodeDeploy-managed-automatic-") {
			if err := g.skipResource(importreport.ReasonProviderManaged, "autoscaling_lifecycle_hook", group+"/"+name, "CodeDeploy manages this hook"); err != nil {
				return err
			}
			continue
		}
		g.addChild("aws_autoscaling_lifecycle_hook", group, name)
	}
	return nil
}

func (g *AutoScalingGenerator) loadSchedules(svc *autoscalingSDKReader, group string) error {
	seen := awsPageTokens{}
	p := autoscaling.NewDescribeScheduledActionsPaginator(svc, &autoscaling.DescribeScheduledActionsInput{
		AutoScalingGroupName: &group, IncludeManagedResources: aws.Bool(false),
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeScheduledActions", page.NextToken, false); err != nil {
			return err
		}
		for _, action := range page.ScheduledUpdateGroupActions {
			g.addChild("aws_autoscaling_schedule", group, StringValue(action.ScheduledActionName))
		}
	}
	return nil
}

func (g *AutoScalingGenerator) loadPolicies(svc *autoscalingSDKReader, group string) error {
	seen := awsPageTokens{}
	p := autoscaling.NewDescribePoliciesPaginator(svc, &autoscaling.DescribePoliciesInput{
		AutoScalingGroupName: &group, IncludeManagedResources: aws.Bool(false),
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribePolicies", page.NextToken, false); err != nil {
			return err
		}
		for _, policy := range page.ScalingPolicies {
			name := StringValue(policy.PolicyName)
			if strings.HasPrefix(name, "ECSManagedAutoScalingPolicy-") {
				if err := g.skipResource(importreport.ReasonProviderManaged, "autoscaling_policy", group+"/"+name, "ECS manages this scaling policy"); err != nil {
					return err
				}
				continue
			}
			g.addChild("aws_autoscaling_policy", group, name)
		}
	}
	return nil
}

func (g *AutoScalingGenerator) loadLaunchConfigurations(svc *autoscalingSDKReader) error {
	p := autoscaling.NewDescribeLaunchConfigurationsPaginator(svc, &autoscaling.DescribeLaunchConfigurationsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, lc := range page.LaunchConfigurations {
			resourceName := StringValue(lc.LaunchConfigurationName)
			attributes := map[string]string{}
			// only for LaunchConfigurations with userdata, we want get user_data_base64
			if StringValue(lc.UserData) != "" {
				attributes["user_data_base64"] = "=" // need set not empty string to get user_data_base64 from provider
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				resourceName,
				resourceName,
				"aws_launch_configuration",
				"aws",
				attributes,
				AsgAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func (g *AutoScalingGenerator) loadLaunchTemplates(config aws.Config) error {
	ec2svc := (*ec2SDKReader)(ec2.NewFromConfig(config))

	p := ec2.NewDescribeLaunchTemplatesPaginator(ec2svc, &ec2.DescribeLaunchTemplatesInput{IncludeManagedResources: aws.Bool(false)})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, lt := range page.LaunchTemplates {
			id := StringValue(lt.LaunchTemplateId)
			var reason string
			switch {
			case strings.Contains(StringValue(lt.CreatedBy), ":assumed-role/AWSServiceRoleForAmazonEKSNodegroup/"):
				reason = "EKS owns this node group launch template"
			case slices.ContainsFunc(lt.Tags, func(tag ec2types.Tag) bool {
				return StringValue(tag.Key) == "karpenter.k8s.aws/ec2nodeclass"
			}):
				reason = "Karpenter owns this launch template"
			}
			if reason != "" {
				if err := g.skipResource(importreport.ReasonOwnership, "launch_template", id, reason); err != nil {
					return err
				}
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				id,
				StringValue(lt.LaunchTemplateName),
				"aws_launch_template",
				"aws",
				AsgAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *AutoScalingGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*autoscalingSDKReader)(autoscaling.NewFromConfig(config))
	if err := g.loadAutoScalingGroups(svc); err != nil {
		return err
	}
	if g.wantsScaling("launch_configuration") {
		if err := g.loadLaunchConfigurations(svc); err != nil {
			return err
		}
	}
	if g.wantsScaling("launch_template") {
		return g.loadLaunchTemplates(config)
	}
	return nil
}

// Child IDs become local names after import and may repeat across groups.
func (g *AutoScalingGenerator) PostRefreshCleanup() {
	g.Resources = awsFilterResources(g.Filter, g.Resources, false)
	resolveAWSAddressCollisions(g.Resources)
}

func (g *AutoScalingGenerator) PostConvertHook() error {
	return g.PostConvertHookContext(context.Background())
}

func (g *AutoScalingGenerator) PostConvertHookContext(ctx context.Context) error {
	if err := g.prepareLaunchTemplates(ctx); err != nil {
		return err
	}
	terraformutils.EscapeResourceLiterals(g.Resources)
	removeComputedTags(g.Resources)
	groups := map[string]string{}
	for _, r := range g.Resources {
		if r.InstanceInfo != nil && r.InstanceState != nil && r.InstanceInfo.Type == "aws_autoscaling_group" {
			groups[r.InstanceState.ID] = "${aws_autoscaling_group." + r.ResourceName + ".name}"
		}
	}
	for i := range g.Resources {
		resource := &g.Resources[i]
		if resource.InstanceInfo == nil || resource.InstanceState == nil {
			continue
		}
		if resource.InstanceInfo.Type != "aws_autoscaling_group" {
			if group, _ := resource.Item["autoscaling_group_name"].(string); groups[group] != "" {
				resource.Item["autoscaling_group_name"] = groups[group]
			}
			switch resource.InstanceInfo.Type {
			case "aws_autoscaling_policy":
				scalingPolicyConfig(resource.Item)
			case "aws_autoscaling_schedule":
				scalingScheduleConfig(resource.Item, time.Now())
			}
			continue
		}
		if err := normalizeAWSResourceTimeouts(resource); err != nil {
			return err
		}
		delete(resource.Item, "initial_lifecycle_hook")
		delete(resource.Item, "name_prefix")
		scalingTrafficSources(resource.Item)
		if subnets, _ := resource.Item["vpc_zone_identifier"].([]any); len(subnets) != 0 {
			delete(resource.Item, "availability_zones")
		}
		if templates, _ := resource.Item["launch_template"].([]any); len(templates) != 0 {
			template := templates[0].(map[string]any)
			if id, _ := template["id"].(string); id != "" {
				delete(template, "name")
			}
		}
		if lcName, exist := resource.InstanceState.Attributes["launch_configuration"]; exist {
			if reference, ok := g.launchConfigurationReference(lcName); ok {
				if resource.Item == nil {
					resource.Item = map[string]interface{}{}
				}
				resource.Item["launch_configuration"] = reference
			}
		}
	}
	return nil
}

// The provider reads ELB attachments into both representations, but rejects
// configuring both. Only traffic_source can represent a mixed Lattice group.
func scalingTrafficSources(item map[string]any) {
	loadBalancers, _ := item["load_balancers"].([]any)
	targets, _ := item["target_group_arns"].([]any)
	for _, source := range nestedBlocks(item, "traffic_source") {
		id := source["identifier"]
		if source["type"] == "elb" && slices.Contains(loadBalancers, id) ||
			source["type"] == "elbv2" && slices.Contains(targets, id) {
			continue
		}
		delete(item, "load_balancers")
		delete(item, "target_group_arns")
		return
	}
	delete(item, "traffic_source")
}

func scalingScheduleConfig(item map[string]any, now time.Time) {
	if recurrence, _ := item["recurrence"].(string); recurrence == "" {
		return
	}
	// A future start bounds the first run. Once it has passed, AWS
	// rejects the timestamp on update and the provider can compute it.
	start, _ := item["start_time"].(string)
	if t, err := time.Parse(time.RFC3339, start); err == nil && !t.After(now) {
		delete(item, "start_time")
	}
}

func scalingPolicyConfig(item map[string]any) {
	if item["policy_type"] != "SimpleScaling" {
		delete(item, "scaling_adjustment")
		delete(item, "cooldown")
	}
	// SDKv2 exposes absent optional integers as zero. Only these fields
	// reject zero; zero adjustments and interval bounds are meaningful.
	deleteZeroArguments(item, "min_adjustment_magnitude")
	for _, config := range nestedBlocks(item, "target_tracking_configuration") {
		for _, custom := range nestedBlocks(config, "customized_metric_specification") {
			deleteZeroArguments(custom, "period")
			for _, metric := range nestedBlocks(custom, "metrics") {
				for _, stat := range nestedBlocks(metric, "metric_stat") {
					deleteZeroArguments(stat, "period")
				}
			}
		}
	}
}

// Check only templates that survived filtering. SDKv2 reports the same state
// for an unrestricted accelerator count and an explicit exclusion (max = 0).
func (g *AutoScalingGenerator) prepareLaunchTemplates(ctx context.Context) error {
	var svc *ec2SDKReader
	n := 0
	for i := range g.Resources {
		r := &g.Resources[i]
		if r.InstanceInfo != nil && r.InstanceInfo.Type == "aws_launch_template" && r.InstanceState != nil {
			reason, verifyCount := launchTemplateConfig(r.Item)
			if verifyCount {
				if err := ctx.Err(); err != nil {
					return err
				}
				if svc == nil {
					cfg, err := g.generateConfig()
					if err != nil {
						return err
					}
					svc = (*ec2SDKReader)(ec2.NewFromConfig(cfg))
				}
				excluded, err := launchTemplateExcludesAccelerators(ctx, svc, r.InstanceState.ID, r.InstanceState.Attributes["latest_version"])
				if err != nil {
					return err
				}
				if !excluded {
					reason = "the provider would turn an unrestricted accelerator count into max = 0"
				}
			}
			if reason != "" {
				if err := g.skipResource(importreport.ReasonUnsupported, "launch_template", r.InstanceState.ID, reason); err != nil {
					return err
				}
				continue
			}
		}
		if n != i {
			g.Resources[n] = *r
		}
		n++
	}
	clear(g.Resources[n:])
	g.Resources = g.Resources[:n]
	return nil
}

// Read the immutable version the provider refreshed, never a moving alias.
func launchTemplateExcludesAccelerators(ctx context.Context, svc *ec2SDKReader, id, version string) (bool, error) {
	number, err := strconv.ParseInt(version, 10, 64)
	if id == "" || err != nil || number < 1 {
		return false, fmt.Errorf("cannot verify accelerator count without a launch template ID and numeric version")
	}
	//listcheck:allow NextToken selects one version and requires exactly one result
	out, err := svc.DescribeLaunchTemplateVersions(ctx, &ec2.DescribeLaunchTemplateVersionsInput{
		LaunchTemplateId: &id, Versions: []string{version},
	})
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil {
		if awsDenied(err) {
			return false, fmt.Errorf("AWS denied ec2:DescribeLaunchTemplateVersions for %s version %d", id, number)
		}
		return false, fmt.Errorf("failed to read launch template %s version %d to verify accelerator count", id, number)
	}
	if len(out.LaunchTemplateVersions) != 1 {
		return false, fmt.Errorf("expected one result for launch template %s version %d", id, number)
	}
	v := &out.LaunchTemplateVersions[0]
	data := v.LaunchTemplateData
	if aws.ToString(v.LaunchTemplateId) != id || aws.ToInt64(v.VersionNumber) != number || data == nil || data.InstanceRequirements == nil {
		return false, fmt.Errorf("missing instance requirements for launch template %s version %d", id, number)
	}
	count := data.InstanceRequirements.AcceleratorCount
	if count == nil || (count.Min == nil && count.Max == nil) || aws.ToInt32(count.Min) != 0 || aws.ToInt32(count.Max) != 0 {
		return false, fmt.Errorf("missing or inconsistent accelerator count for launch template %s version %d", id, number)
	}
	return count.Max != nil, nil
}

func launchTemplateConfig(item map[string]any) (reason string, verifyCount bool) {
	// The provider also derives a prefix from names with its own suffix, but
	// rejects configuring both.
	delete(item, "name_prefix")
	// SDKv2 exposes absent numbers inside blocks as zero. Remove those that
	// the provider's own validation rejects.
	for _, device := range nestedBlocks(item, "block_device_mappings") {
		for _, volume := range nestedBlocks(device, "ebs") {
			deleteZeroArguments(volume, "throughput", "volume_initialization_rate")
		}
	}
	for _, metadata := range nestedBlocks(item, "metadata_options") {
		deleteZeroArguments(metadata, "http_put_response_hop_limit")
	}
	for _, network := range nestedBlocks(item, "network_interfaces") {
		for _, tracking := range nestedBlocks(network, "connection_tracking_specification") {
			deleteZeroArguments(tracking, "tcp_established_timeout", "udp_stream_timeout", "udp_timeout")
		}
	}
	for _, requirements := range nestedBlocks(item, "instance_requirements") {
		deleteZeroArguments(requirements, "max_spot_price_as_percentage_of_optimal_on_demand_price",
			"on_demand_max_price_percentage_over_lowest_price", "spot_max_price_percentage_over_lowest_price")
		for name := range requirements {
			for _, limits := range nestedBlocks(requirements, name) {
				if name == "memory_mib" || name == "vcpu_count" {
					if limits["min"] == "0" {
						return "the provider requires instance_requirements." + name + ".min to be at least 1", false
					}
				} else {
					deleteZeroArguments(limits, "min")
				}
				if _, bounded := limits["min"]; name == "accelerator_count" && !bounded {
					verifyCount = limits["max"] == "0"
				} else {
					deleteZeroArguments(limits, "max")
				}
			}
		}
	}
	return "", verifyCount
}

func (g *AutoScalingGenerator) launchConfigurationReference(name string) (string, bool) {
	if name == "" {
		return "", false
	}
	for _, resource := range g.Resources {
		if resource.InstanceInfo == nil || resource.InstanceInfo.Type != "aws_launch_configuration" || resource.InstanceState == nil {
			continue
		}
		if name == resource.InstanceState.Attributes["name"] {
			return "${aws_launch_configuration." + resource.ResourceName + ".name}", true
		}
	}
	return "", false
}
