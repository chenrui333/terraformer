// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var AlbAllowEmptyValues = []string{"tags.", "^condition."}

type AlbGenerator struct {
	AWSService
}

func kubernetesELBTag(tag types.Tag) bool {
	return inventory.KubernetesTag(StringValue(tag.Key), StringValue(tag.Value))
}

// countKubernetesELB counts what another controller owns.
func (g *AlbGenerator) countKubernetesELB(resourceType string, managed map[string]bool) {
	for id, skipped := range managed {
		if skipped {
			g.CountSkipped(importreport.ReasonOwnership, resourceType, id)
		}
	}
}

// ELB accepts at most 20 ARNs per DescribeTags request. Missing tag
// descriptions do not prove that an object is unmanaged.
func kubernetesELBResources[T any](svc *elasticloadbalancingv2SDKReader, items []T, identity func(*T) string) (map[string]bool, error) {
	arns := make([]string, 0, len(items))
	for i := range items {
		if id := identity(&items[i]); id != "" {
			arns = append(arns, id)
		}
	}
	managed := make(map[string]bool, len(arns))
	for batch := range slices.Chunk(arns, 20) {
		out, err := svc.DescribeTags(context.TODO(), &elasticloadbalancingv2.DescribeTagsInput{ResourceArns: batch})
		if err != nil {
			return nil, fmt.Errorf("identify Kubernetes-managed load balancing resources: %w", err)
		}
		for _, d := range out.TagDescriptions {
			id := StringValue(d.ResourceArn)
			managed[id] = slices.ContainsFunc(d.Tags, kubernetesELBTag)
			if managed[id] {
				log.Printf("Skipping Kubernetes-managed load balancing resource %s", id)
			}
		}
		for _, id := range batch {
			if _, ok := managed[id]; !ok {
				return nil, fmt.Errorf("DescribeTags omitted ownership information for %s", id)
			}
		}
	}
	return managed, nil
}

func (g *AlbGenerator) loadLB(svc *elasticloadbalancingv2SDKReader) error {
	seen := awsPageTokens{}
	p := elasticloadbalancingv2.NewDescribeLoadBalancersPaginator(svc, &elasticloadbalancingv2.DescribeLoadBalancersInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeLoadBalancers", page.NextMarker, false); err != nil {
			return err
		}
		managed, err := kubernetesELBResources(svc, page.LoadBalancers, func(lb *types.LoadBalancer) string {
			return StringValue(lb.LoadBalancerArn)
		})
		if err != nil {
			return err
		}
		g.countKubernetesELB("aws_lb", managed)
		for _, lb := range page.LoadBalancers {
			if StringValue(lb.LoadBalancerArn) == "" || managed[*lb.LoadBalancerArn] {
				continue
			}
			var state types.LoadBalancerStateEnum
			if lb.State != nil {
				state = lb.State.Code
			}
			// An impaired load balancer still routes traffic; it only lacks
			// the resources to scale.
			if state != types.LoadBalancerStateEnumActive && state != types.LoadBalancerStateEnumActiveImpaired {
				log.Printf("Skipping load balancer %s and its listeners: its state is %q, not active", *lb.LoadBalancerArn, state)
				g.CountSkipped(importreport.ReasonNotReady, "aws_lb", *lb.LoadBalancerArn)
				continue
			}
			resourceName := StringValue(lb.LoadBalancerName)
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				*lb.LoadBalancerArn,
				resourceName,
				"aws_lb",
				"aws",
				AlbAllowEmptyValues,
			))
			err := g.loadLBListener(svc, lb.LoadBalancerArn)
			if err != nil {
				return fmt.Errorf("load listeners for load balancer %s: %w", StringValue(lb.LoadBalancerArn), err)
			}
		}
	}
	return nil
}

func (g *AlbGenerator) loadLBListener(svc *elasticloadbalancingv2SDKReader, loadBalancerArn *string) error {
	seen := awsPageTokens{}
	p := elasticloadbalancingv2.NewDescribeListenersPaginator(svc, &elasticloadbalancingv2.DescribeListenersInput{LoadBalancerArn: loadBalancerArn})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeListeners", page.NextMarker, false); err != nil {
			return err
		}
		for _, ls := range page.Listeners {
			resourceName := *ls.ListenerArn
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				resourceName,
				resourceName,
				"aws_lb_listener",
				"aws",
				AlbAllowEmptyValues,
			))
			err := g.loadLBListenerRule(svc, ls.ListenerArn)
			if err != nil {
				return fmt.Errorf("load listener rules for listener %s: %w", StringValue(ls.ListenerArn), err)
			}
			err = g.loadLBListenerCertificate(svc, &ls)
			if err != nil {
				return fmt.Errorf("load listener certificates for listener %s: %w", StringValue(ls.ListenerArn), err)
			}
		}
	}
	return nil
}

func (g *AlbGenerator) loadLBListenerRule(svc *elasticloadbalancingv2SDKReader, listenerArn *string) error {
	seen := awsPageTokens{}
	var marker *string
	for {
		lsrs, err := svc.DescribeRules(context.TODO(), &elasticloadbalancingv2.DescribeRulesInput{
			ListenerArn: listenerArn,
			Marker:      marker,
			PageSize:    aws.Int32(400)},
		)
		if err != nil {
			return err
		}
		if err := seen.check("DescribeRules", lsrs.NextMarker, false); err != nil {
			return err
		}
		managed, err := kubernetesELBResources(svc, lsrs.Rules, func(rule *types.Rule) string {
			if rule.IsDefault == nil || *rule.IsDefault {
				return ""
			}
			return StringValue(rule.RuleArn)
		})
		if err != nil {
			return err
		}
		g.countKubernetesELB("aws_lb_listener_rule", managed)
		for _, lsr := range lsrs.Rules {
			if lsr.IsDefault != nil && !*lsr.IsDefault && StringValue(lsr.RuleArn) != "" && !managed[*lsr.RuleArn] {
				// ELB never returns the OIDC client secret required by Terraform.
				if slices.ContainsFunc(lsr.Actions, func(a types.Action) bool { return a.Type == types.ActionTypeEnumAuthenticateOidc }) {
					if err := g.skipResource(importreport.ReasonCredential, "lb_listener_rule", *lsr.RuleArn, "AWS does not return the required OIDC client secret"); err != nil {
						return err
					}
					continue
				}
				resourceName := *lsr.RuleArn
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
					resourceName,
					resourceName,
					"aws_lb_listener_rule",
					"aws",
					AlbAllowEmptyValues,
				))
			}
		}
		marker = lsrs.NextMarker
		if !awsHasMorePages(marker) {
			break
		}
	}
	return nil
}

func (g *AlbGenerator) loadLBListenerCertificate(svc elasticloadbalancingv2.DescribeListenerCertificatesAPIClient, listener *types.Listener) error {
	if !listenerSupportsCertificates(listener.Protocol) {
		return nil
	}

	// The listener owns its default certificate, which can also appear in
	// the SNI list with IsDefault=false.
	var defaultARN string
	if len(listener.Certificates) != 0 {
		defaultARN = StringValue(listener.Certificates[0].CertificateArn)
	}
	seen := awsPageTokens{}
	pages := elasticloadbalancingv2.NewDescribeListenerCertificatesPaginator(svc, &elasticloadbalancingv2.DescribeListenerCertificatesInput{
		ListenerArn: listener.ListenerArn,
	})
	for pages.HasMorePages() {
		page, err := pages.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeListenerCertificates", page.NextMarker, false); err != nil {
			return err
		}
		for _, certificate := range page.Certificates {
			arn := StringValue(certificate.CertificateArn)
			if aws.ToBool(certificate.IsDefault) || arn == "" || arn == defaultARN {
				continue
			}
			id := *listener.ListenerArn + "_" + arn
			g.Resources = append(g.Resources, terraformutils.NewResource(
				id, id, "aws_lb_listener_certificate", "aws",
				map[string]string{"listener_arn": *listener.ListenerArn, "certificate_arn": arn},
				AlbAllowEmptyValues, map[string]interface{}{},
			))
		}
	}
	return nil
}

func listenerSupportsCertificates(protocol types.ProtocolEnum) bool {
	return protocol == types.ProtocolEnumHttps || protocol == types.ProtocolEnumTls
}

type albGroupTargets struct {
	arn     string
	kind    types.TargetTypeEnum
	targets []types.TargetHealthDescription
}

// targetAttachmentsSelected limits the target and ownership reads to imports
// that want attachments. Typed filters of other services don't count.
func (g *AlbGenerator) targetAttachmentsSelected() bool {
	for _, filter := range g.Filter {
		if filter.ServiceName == "lb" || strings.HasPrefix(filter.ServiceName, "lb_") {
			return awsHasApplicableFilter(g.Filter, "lb_target_group_attachment")
		}
	}
	return true
}

func (g *AlbGenerator) loadLBTargetGroup(svc *elasticloadbalancingv2SDKReader) ([]albGroupTargets, error) {
	var groups []albGroupTargets
	attachments := g.targetAttachmentsSelected()
	seen := awsPageTokens{}
	p := elasticloadbalancingv2.NewDescribeTargetGroupsPaginator(svc, &elasticloadbalancingv2.DescribeTargetGroupsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return nil, err
		}
		if err := seen.check("DescribeTargetGroups", page.NextMarker, false); err != nil {
			return nil, err
		}
		managed, err := kubernetesELBResources(svc, page.TargetGroups, func(tg *types.TargetGroup) string {
			return StringValue(tg.TargetGroupArn)
		})
		if err != nil {
			return nil, err
		}
		g.countKubernetesELB("aws_lb_target_group", managed)
		for _, tg := range page.TargetGroups {
			if StringValue(tg.TargetGroupArn) == "" || managed[*tg.TargetGroupArn] {
				continue
			}
			resourceName := StringValue(tg.TargetGroupName)
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				*tg.TargetGroupArn,
				resourceName,
				"aws_lb_target_group",
				"aws",
				AlbAllowEmptyValues,
			))
			if !attachments || !awsIDFiltersMatch(g.Filter, "lb_target_group_attachment", func(id string) bool {
				return strings.HasPrefix(id, *tg.TargetGroupArn+",")
			}) {
				continue
			}
			health, err := svc.DescribeTargetHealth(context.TODO(), &elasticloadbalancingv2.DescribeTargetHealthInput{
				TargetGroupArn: tg.TargetGroupArn,
			})
			if err != nil {
				return nil, fmt.Errorf("load target group targets for %s: %w", StringValue(tg.TargetGroupArn), err)
			}
			if len(health.TargetHealthDescriptions) > 0 {
				groups = append(groups, albGroupTargets{*tg.TargetGroupArn, tg.TargetType, health.TargetHealthDescriptions})
			}
		}
	}
	return groups, nil
}

// addTargetAttachments keeps static registrations only. ECS and Auto Scaling
// replace their targets, which already belong to the service or group.
func (g *AlbGenerator) addTargetAttachments(config aws.Config, groups []albGroupTargets) error {
	var ecsGroups map[string]bool
	var scalingInstances map[string]map[string]bool
	var err error
	if slices.ContainsFunc(groups, func(group albGroupTargets) bool {
		return group.kind == types.TargetTypeEnumIp || group.kind == types.TargetTypeEnumInstance
	}) {
		if ecsGroups, err = ecsTargetGroups((*ecsSDKReader)(ecs.NewFromConfig(config))); err != nil {
			return fmt.Errorf("identify ECS-managed targets: %w", err)
		}
	}
	if slices.ContainsFunc(groups, func(group albGroupTargets) bool {
		return group.kind == types.TargetTypeEnumInstance && !ecsGroups[group.arn]
	}) {
		if scalingInstances, err = autoScalingTargets((*autoscalingSDKReader)(autoscaling.NewFromConfig(config))); err != nil {
			return fmt.Errorf("identify Auto Scaling-managed targets: %w", err)
		}
	}
	// A group can be on two pages of the list.
	type target struct {
		group, id string
		port      int32
	}
	skipped := map[target]bool{}
	for _, group := range groups {
		managed := 0
		for _, description := range group.targets {
			if description.Target == nil {
				continue
			}
			// The provider treats a deregistering target as already gone.
			if description.TargetHealth != nil && description.TargetHealth.Reason == types.TargetHealthReasonEnumDeregistrationInProgress {
				continue
			}
			if ecsGroups[group.arn] || scalingInstances[group.arn][StringValue(description.Target.Id)] {
				managed++
				skipped[target{group.arn, StringValue(description.Target.Id), aws.ToInt32(description.Target.Port)}] = true
				continue
			}
			if resource, ok := newALBTargetGroupAttachmentResource(group.arn, description.Target); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
		if managed > 0 {
			log.Printf("Skipping %d targets of %s registered by Amazon ECS or EC2 Auto Scaling", managed, group.arn)
		}
	}
	g.CountObjects(importreport.ReasonProviderManaged, "aws_lb_target_group_attachment", len(skipped))
	return nil
}

// ecsTargetGroups returns the target groups whose registrations ECS manages,
// including the replacement groups of blue/green deployments.
func ecsTargetGroups(svc *ecsSDKReader) (map[string]bool, error) {
	clusters, err := (&EcsGenerator{}).listECSClusters(svc, false)
	if err != nil {
		return nil, err
	}
	groups := map[string]bool{}
	add := func(loadBalancers []ecstypes.LoadBalancer) {
		for _, lb := range loadBalancers {
			groups[StringValue(lb.TargetGroupArn)] = true
			if lb.AdvancedConfiguration != nil {
				groups[StringValue(lb.AdvancedConfiguration.AlternateTargetGroupArn)] = true
			}
		}
	}
	for _, cluster := range clusters {
		seen := awsPageTokens{}
		p := ecs.NewListServicesPaginator(svc, &ecs.ListServicesInput{Cluster: &cluster.arn})
		for p.HasMorePages() {
			page, err := p.NextPage(context.TODO())
			if ecsClusterNotFound(err) {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("list ECS services for cluster %s: %w", cluster.name, err)
			}
			if err := seen.check("ListServices", page.NextToken, false); err != nil {
				return nil, err
			}
			// DescribeServices accepts at most ten services.
			for services := range slices.Chunk(page.ServiceArns, 10) {
				output, err := svc.DescribeServices(context.TODO(), &ecs.DescribeServicesInput{Cluster: &cluster.arn, Services: services})
				if ecsClusterNotFound(err) {
					break
				}
				if err != nil {
					return nil, fmt.Errorf("describe ECS services for cluster %s: %w", cluster.name, err)
				}
				if err := ecsCheckFailures(output.Failures); err != nil {
					return nil, err
				}
				for _, service := range output.Services {
					add(service.LoadBalancers)
					for _, taskSet := range service.TaskSets {
						add(taskSet.LoadBalancers)
					}
				}
			}
		}
	}
	return groups, nil
}

// autoScalingTargets maps each target group to the instances that an attached
// Auto Scaling group registers. Other instances in the group stay static.
func autoScalingTargets(svc *autoscalingSDKReader) (map[string]map[string]bool, error) {
	targets := map[string]map[string]bool{}
	seen := awsPageTokens{}
	p := autoscaling.NewDescribeAutoScalingGroupsPaginator(svc, &autoscaling.DescribeAutoScalingGroupsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return nil, err
		}
		if err := seen.check("DescribeAutoScalingGroups", page.NextToken, false); err != nil {
			return nil, err
		}
		for _, asg := range page.AutoScalingGroups {
			arns := slices.Clone(asg.TargetGroupARNs)
			for _, source := range asg.TrafficSources {
				arns = append(arns, StringValue(source.Identifier))
			}
			for _, arn := range arns {
				if targets[arn] == nil {
					targets[arn] = map[string]bool{}
				}
				for _, instance := range asg.Instances {
					targets[arn][StringValue(instance.InstanceId)] = true
				}
			}
		}
	}
	return targets, nil
}

func newALBTargetGroupAttachmentResource(targetGroupArn string, target *types.TargetDescription) (terraformutils.Resource, bool) {
	if target == nil {
		return terraformutils.Resource{}, false
	}
	targetID := StringValue(target.Id)
	if targetGroupArn == "" || targetID == "" {
		return terraformutils.Resource{}, false
	}
	attributes := map[string]string{
		"target_id":        targetID,
		"target_group_arn": targetGroupArn,
	}
	idParts := []string{targetGroupArn, targetID}
	if target.Port != nil {
		port := strconv.FormatInt(int64(*target.Port), 10)
		attributes["port"] = port
		idParts = append(idParts, port)
	}
	if availabilityZone := StringValue(target.AvailabilityZone); availabilityZone != "" {
		attributes["availability_zone"] = availabilityZone
		if target.Port == nil {
			idParts = append(idParts, "")
		}
		idParts = append(idParts, availabilityZone)
	}
	resourceName := strings.Join(idParts, ",")
	return terraformutils.NewResource(
		resourceName,
		resourceName,
		"aws_lb_target_group_attachment",
		"aws",
		attributes,
		AlbAllowEmptyValues,
		map[string]interface{}{},
	), true
}

// Generate TerraformResources from AWS API,
func (g *AlbGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*elasticloadbalancingv2SDKReader)(elasticloadbalancingv2.NewFromConfig(config))
	if err := g.loadLB(svc); err != nil {
		return err
	}
	groups, err := g.loadLBTargetGroup(svc)
	if err != nil {
		return err
	}
	return g.addTargetAttachments(config, groups)
}

func (g *AlbGenerator) PostConvertHook() error {
	terraformutils.EscapeResourceLiterals(g.Resources)
	for _, r := range g.Resources {
		delete(r.Item, "tags_all")
		// An unset optional control port reads back as zero, outside 1..65535.
		if r.InstanceInfo.Type == "aws_lb_target_group" && r.InstanceState.Attributes["target_control_port"] == "0" {
			delete(r.Item, "target_control_port")
		}
		if r.InstanceInfo.Type != "aws_lb_listener" {
			continue
		}
		// The provider refuses to plan an unset value of another mode, too.
		if blocks, _ := r.Item["mutual_authentication"].([]any); len(blocks) == 1 && r.InstanceState.Attributes["mutual_authentication.0.mode"] != "verify" {
			if block, _ := blocks[0].(map[string]any); block != nil {
				delete(block, "ignore_client_certificate_expiry")
			}
		}
		if r.InstanceState.Attributes["default_action.0.order"] == "0" {
			delete(r.Item["default_action"].([]interface{})[0].(map[string]interface{}), "order")
		}
	}

	for _, r := range g.Resources {
		if r.InstanceInfo.Type != "aws_lb_listener_rule" {
			continue
		}
		if r.InstanceState.Attributes["action.0.order"] == "0" {
			delete(r.Item["action"].([]interface{})[0].(map[string]interface{}), "order")
		}
	}

	for _, r := range g.Resources {
		if r.InstanceInfo.Type != "aws_lb" {
			continue
		}
		// Read returns both representations, but configuration requires one.
		// Keep the mappings for NLBs so fixed addresses are not discarded.
		if r.Item["subnet_mapping"] != nil && r.Item["subnets"] != nil {
			if r.InstanceState.Attributes["load_balancer_type"] == "network" {
				delete(r.Item, "subnets")
			} else {
				delete(r.Item, "subnet_mapping")
			}
		}
		for _, block := range []string{"access_logs", "connection_logs", "health_check_logs"} {
			if r.InstanceState.Attributes[block+".0.enabled"] == "false" && r.InstanceState.Attributes[block+".0.bucket"] == "" {
				delete(r.Item, block)
			}
		}
	}
	return nil
}
