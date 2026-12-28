// SPDX-License-Identifier: Apache-2.0
//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	elb "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	for _, kind := range []string{"aws_lb", "aws_lb_listener", "aws_lb_listener_rule", "aws_lb_listener_certificate"} {
		registerInventory(kind, "elasticloadbalancing:DescribeLoadBalancers", readLBInventory)
	}
	for _, kind := range []string{"aws_lb_target_group", "aws_lb_target_group_attachment"} {
		registerInventory(kind, "elasticloadbalancing:DescribeTargetGroups", readLBInventory)
	}
}

type lbInventory struct {
	svc                        *elasticloadbalancingv2SDKReader
	collection                 *inventory.Collection
	account, region, partition string
	seen                       map[string]bool
}

var errLBInventory = errors.New("inconsistent load balancing inventory response")

func readLBInventory(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	s := lbInventory{
		svc: (*elasticloadbalancingv2SDKReader)(elb.NewFromConfig(cfg)), collection: c,
		account: account, region: cfg.Region, partition: inventory.AWSPartition(cfg.Region), seen: map[string]bool{},
	}
	if c.Type == "aws_lb_target_group" || c.Type == "aws_lb_target_group_attachment" {
		return inventoryPages(ctx, c, s.groups(ctx))
	}
	return inventoryPages(ctx, c, func(marker *string) (*string, error) {
		p, err := s.svc.DescribeLoadBalancers(ctx, &elb.DescribeLoadBalancersInput{Marker: marker})
		if err != nil {
			return nil, err
		}
		if p.LoadBalancers == nil {
			return nil, errLBInventory
		}
		ids := make([]string, 0, len(p.LoadBalancers))
		for i := range p.LoadBalancers {
			lb := &p.LoadBalancers[i]
			id := aws.ToString(lb.LoadBalancerArn)
			switch lb.Type {
			case types.LoadBalancerTypeEnumGateway:
				c.Status = inventory.Incomplete
				continue
			case types.LoadBalancerTypeEnumApplication:
				if !strings.Contains(id, ":loadbalancer/app/") {
					return nil, errLBInventory
				}
			case types.LoadBalancerTypeEnumNetwork:
				if !strings.Contains(id, ":loadbalancer/net/") {
					return nil, errLBInventory
				}
			default:
				return nil, errLBInventory
			}
			ids = append(ids, id)
		}
		managed, err := s.tags(ctx, "aws_lb", ids)
		if err != nil {
			return nil, err
		}
		for i := range p.LoadBalancers {
			lb := &p.LoadBalancers[i]
			if lb.Type == types.LoadBalancerTypeEnumGateway {
				continue
			}
			id := aws.ToString(lb.LoadBalancerArn)
			if c.Type != "aws_lb" {
				if c.Type == "aws_lb_listener_rule" && lb.Type == types.LoadBalancerTypeEnumNetwork && lb.IpAddressType == "ipv4" {
					continue
				}
				if err := s.listeners(ctx, id, managed[id].kubernetes()); err != nil {
					if s.childDenied(err) {
						continue
					}
					return nil, err
				}
				continue
			}
			r := lbObservation(id, false, managed[id])
			r.Name = aws.ToString(lb.LoadBalancerName)
			r.Config = map[string]string{"load_balancer_type": string(lb.Type), "scheme": string(lb.Scheme), "ip_address_type": string(lb.IpAddressType)}
			var state types.LoadBalancerStateEnum
			if lb.State != nil {
				state = lb.State.Code
				r.Config["state"] = string(state)
			}
			if r.Ownership == "account" && state != types.LoadBalancerStateEnumActive && state != types.LoadBalancerStateEnumActiveImpaired {
				r.Ownership = "unknown"
				r.Evidence = append(r.Evidence, "not-active")
			}
			if lb.VpcId != nil {
				lbLink(&r, "aws_vpc", *lb.VpcId, "vpc")
			}
			// The setting filters PrivateLink traffic to a network load
			// balancer through its security groups. Without either it is moot.
			inventory.SetOptional(r.Config, "private_link_inbound_rules", aws.ToString(lb.EnforceSecurityGroupInboundRulesOnPrivateLinkTraffic),
				lb.Type == types.LoadBalancerTypeEnumApplication || len(lb.SecurityGroups) == 0)
			for _, zone := range lb.AvailabilityZones {
				lbLink(&r, "aws_subnet", aws.ToString(zone.SubnetId), "subnet")
				for _, address := range zone.LoadBalancerAddresses {
					networkVisibleTarget(&r, "allocation", "aws_eip", aws.ToString(address.AllocationId))
				}
			}
			for _, sg := range lb.SecurityGroups {
				lbLink(&r, "aws_security_group", sg, "security-group")
			}
			c.Resources = append(c.Resources, r)
		}
		return p.NextMarker, nil
	})
}

func (s *lbInventory) valid(kind, id string) bool {
	spec, _ := inventory.Lookup(kind)
	a, err := arn.Parse(id)
	return err == nil && a.Partition == s.partition && a.Region == s.region && a.AccountID == s.account && spec.StateID.MatchString(id)
}

// Check parents too: duplicate empty parents would otherwise silently pass
// normalization of a child-only scan. A tag response must cover the exact batch.
func (s *lbInventory) tags(ctx context.Context, kind string, ids []string) (map[string]lbTags, error) {
	managed := make(map[string]lbTags, len(ids))
	for _, id := range ids {
		if !s.valid(kind, id) || s.seen[id] {
			return nil, errLBInventory
		}
		s.seen[id] = true
	}
	for batch := range slices.Chunk(ids, 20) {
		p, err := s.svc.DescribeTags(ctx, &elb.DescribeTagsInput{ResourceArns: batch})
		if err != nil {
			return nil, errLBInventory
		}
		if len(p.TagDescriptions) != len(batch) {
			return nil, errLBInventory
		}
		for _, d := range p.TagDescriptions {
			id := aws.ToString(d.ResourceArn)
			if _, duplicate := managed[id]; duplicate || !slices.Contains(batch, id) || d.Tags == nil {
				return nil, errLBInventory
			}
			tags := make(lbTags, len(d.Tags))
			for _, tag := range d.Tags {
				if _, repeated := tags[aws.ToString(tag.Key)]; repeated || aws.ToString(tag.Key) == "" {
					return nil, errLBInventory
				}
				tags[*tag.Key] = aws.ToString(tag.Value)
			}
			managed[id] = tags
		}
	}
	return managed, nil
}

type lbTags map[string]string

func (tags lbTags) kubernetes() bool {
	for key, value := range tags {
		if inventory.KubernetesTag(key, value) {
			return true
		}
	}
	return false
}

// A controller that owns the parent also owns the child. Pass nil tags for a
// child without tags of its own.
func lbObservation(id string, managed bool, tags lbTags) inventory.Resource {
	if managed || tags.kubernetes() {
		return inventory.Resource{ID: id, Ownership: "external", Evidence: []string{"kubernetes-controller-tag"}}
	}
	r := inventory.Resource{ID: id, Ownership: "account", Evidence: []string{"caller-account"}}
	r.VetControllers(tags)
	return r
}

func lbLink(r *inventory.Resource, kind, id, relation string) {
	// ELB returns bare EC2 IDs without owners. A shared VPC can belong
	// to another account; retain the visible ID without asserting scope.
	inferred := kind == "aws_vpc" || kind == "aws_subnet" || kind == "aws_security_group" || kind == "aws_instance"
	r.Links = append(r.Links, inventory.Link{Type: kind, ID: id, Relation: relation, Inferred: inferred})
}

func lbPort(config map[string]string, port *int32) {
	if port != nil {
		config["port"] = strconv.FormatInt(int64(*port), 10)
	}
}

// Once a parent page has succeeded even a first child denial is incomplete,
// not a denial of the root permission listed for the collection.
func (s *lbInventory) childDenied(err error) bool {
	s.collection.Status = inventory.Incomplete
	return awsDenied(err) && !awsCredentialRefreshFailed(err)
}

func (s *lbInventory) listeners(ctx context.Context, parent string, managed bool) error {
	c := s.collection
	return inventoryPages(ctx, c, func(marker *string) (*string, error) {
		p, err := s.svc.DescribeListeners(ctx, &elb.DescribeListenersInput{LoadBalancerArn: &parent, Marker: marker})
		if err != nil {
			return nil, err
		}
		if p.Listeners == nil {
			return nil, errLBInventory
		}
		ids := make([]string, len(p.Listeners))
		for i := range p.Listeners {
			l := &p.Listeners[i]
			id := aws.ToString(l.ListenerArn)
			if aws.ToString(l.LoadBalancerArn) != parent || !strings.HasPrefix(id, strings.Replace(parent, ":loadbalancer/", ":listener/", 1)+"/") || l.Protocol == "" {
				return nil, errLBInventory
			}
			ids[i] = id
		}
		tags, err := s.tags(ctx, "aws_lb_listener", ids)
		if err != nil {
			return nil, err
		}
		for i, id := range ids {
			l := &p.Listeners[i]
			external := managed || tags[id].kubernetes()
			if c.Type == "aws_lb_listener_rule" {
				if err := s.rules(ctx, id, external); err != nil {
					if s.childDenied(err) {
						continue
					}
					return nil, err
				}
				continue
			}
			r := lbObservation(id, managed, tags[id])
			if listenerSupportsCertificates(l.Protocol) {
				if len(l.Certificates) != 1 {
					return nil, errLBInventory
				}
				def := aws.ToString(l.Certificates[0].CertificateArn)
				if err := s.certificateLink(&r, id, def, "default-certificate"); err != nil {
					return nil, err
				}
				if c.Type == "aws_lb_listener_certificate" {
					if err := s.certificates(ctx, id, def, external); err != nil {
						if s.childDenied(err) {
							continue
						}
						return nil, err
					}
				}
			}
			if c.Type != "aws_lb_listener" {
				continue
			}
			lbLink(&r, "aws_lb", parent, "load-balancer")
			r.Config = map[string]string{"protocol": string(l.Protocol)}
			lbPort(r.Config, l.Port)
			secure := listenerSupportsCertificates(l.Protocol)
			inventory.SetOptional(r.Config, "ssl_policy", aws.ToString(l.SslPolicy), !secure)
			// Client certificates are off by default and need a secure listener.
			mode := ""
			if secure {
				mode = "off"
				if l.MutualAuthentication != nil {
					mode = aws.ToString(l.MutualAuthentication.Mode)
				}
			}
			inventory.SetOptional(r.Config, "mutual_authentication_mode", mode, !secure)
			if err := s.actions(&r, l.DefaultActions); err != nil {
				return nil, err
			}
			r.Config["default_action_types"] = lbActionTypes(l.DefaultActions)
			c.Resources = append(c.Resources, r)
		}
		return p.NextMarker, nil
	})
}

func (s *lbInventory) rules(ctx context.Context, parent string, managed bool) error {
	c := s.collection
	return inventoryPages(ctx, c, func(marker *string) (*string, error) {
		p, err := s.svc.DescribeRules(ctx, &elb.DescribeRulesInput{ListenerArn: &parent, Marker: marker})
		if err != nil {
			return nil, err
		}
		if p.Rules == nil {
			return nil, errLBInventory
		}
		ids := make([]string, 0, len(p.Rules))
		for i := range p.Rules {
			rule := &p.Rules[i]
			if rule.IsDefault == nil {
				return nil, errLBInventory
			}
			if *rule.IsDefault {
				continue
			}
			id := aws.ToString(rule.RuleArn)
			if !strings.HasPrefix(id, strings.Replace(parent, ":listener/", ":listener-rule/", 1)+"/") {
				return nil, errLBInventory
			}
			ids = append(ids, id)
		}
		tags, err := s.tags(ctx, c.Type, ids)
		if err != nil {
			return nil, err
		}
		for i := range p.Rules {
			rule := &p.Rules[i]
			if *rule.IsDefault {
				continue
			}
			id := aws.ToString(rule.RuleArn)
			r := lbObservation(id, managed, tags[id])
			lbLink(&r, "aws_lb_listener", parent, "listener")
			priority, err := strconv.Atoi(aws.ToString(rule.Priority))
			if err != nil || priority < 1 || priority > 50000 {
				return nil, errLBInventory
			}
			r.Config = map[string]string{"priority": strconv.Itoa(priority)}
			if err := s.actions(&r, rule.Actions); err != nil {
				return nil, err
			}
			r.Config["action_types"] = lbActionTypes(rule.Actions)
			conditions := make([]string, len(rule.Conditions))
			for i := range rule.Conditions {
				conditions[i] = aws.ToString(rule.Conditions[i].Field)
			}
			inventory.SetOptional(r.Config, "condition_fields", dataSet(conditions), false)
			c.Resources = append(c.Resources, r)
		}
		return p.NextMarker, nil
	})
}

// Authentication always precedes the final action, so order adds nothing.
func lbActionTypes(actions []types.Action) string {
	kinds := make([]types.ActionTypeEnum, len(actions))
	for i := range actions {
		kinds[i] = actions[i].Type
	}
	return dataSet(kinds)
}

// Health check paths can contain tokens and stay out.
func lbHealthCheck(config map[string]string, tg *types.TargetGroup) {
	dataBool(config, "health_check_enabled", tg.HealthCheckEnabled)
	// Only Lambda groups can turn checks off. They have no protocol or port.
	off := tg.HealthCheckEnabled != nil && !*tg.HealthCheckEnabled
	function := off || tg.TargetType == types.TargetTypeEnumLambda
	inventory.SetOptional(config, "health_check_protocol", string(tg.HealthCheckProtocol), function)
	inventory.SetOptional(config, "health_check_port", aws.ToString(tg.HealthCheckPort), function)
	dataInt(config, "health_check_interval", tg.HealthCheckIntervalSeconds, off)
	dataInt(config, "health_check_timeout", tg.HealthCheckTimeoutSeconds, off)
	dataInt(config, "healthy_threshold", tg.HealthyThresholdCount, off)
	dataInt(config, "unhealthy_threshold", tg.UnhealthyThresholdCount, off)
	codes := ""
	if m := tg.Matcher; m != nil {
		codes = cmp.Or(aws.ToString(m.HttpCode), aws.ToString(m.GrpcCode))
	}
	inventory.SetOptional(config, "health_check_matcher", codes, off || tg.HealthCheckProtocol == types.ProtocolEnumTcp)
}

// Never retain condition values, authentication settings, redirect URLs,
// transforms or response bodies. Only explicit forwarding ARNs are links.
func (s *lbInventory) actions(r *inventory.Resource, actions []types.Action) error {
	if len(actions) == 0 {
		return errLBInventory
	}
	for i := range actions {
		a := &actions[i]
		switch a.Type {
		case types.ActionTypeEnumAuthenticateOidc, types.ActionTypeEnumAuthenticateCognito, types.ActionTypeEnumJwtValidation:
			r.Evidence = append(r.Evidence, "authentication-action")
		case types.ActionTypeEnumForward:
			if a.TargetGroupArn == nil && (a.ForwardConfig == nil || len(a.ForwardConfig.TargetGroups) == 0) {
				return errLBInventory
			}
			if a.TargetGroupArn != nil {
				if !s.valid("aws_lb_target_group", *a.TargetGroupArn) {
					return errLBInventory
				}
				lbLink(r, "aws_lb_target_group", *a.TargetGroupArn, "forwards-to")
			}
			if a.ForwardConfig != nil {
				for _, tg := range a.ForwardConfig.TargetGroups {
					id := aws.ToString(tg.TargetGroupArn)
					if !s.valid("aws_lb_target_group", id) {
						return errLBInventory
					}
					lbLink(r, "aws_lb_target_group", id, "forwards-to")
				}
			}
		case types.ActionTypeEnumRedirect, types.ActionTypeEnumFixedResponse:
		default:
			return errLBInventory
		}
	}
	return nil
}

func (s *lbInventory) certificateLink(r *inventory.Resource, listener, id, relation string) error {
	spec, _ := inventory.Lookup("aws_lb_listener_certificate")
	if !spec.StateID.MatchString(listener + "_" + id) {
		return errLBInventory
	}
	a, err := arn.Parse(id)
	if err != nil || a.Partition != s.partition || a.AccountID != s.account {
		return errLBInventory
	}
	link := inventory.Link{ID: id, Relation: relation, Type: "aws_acm_certificate"}
	if a.Service == "iam" {
		link.Type = "aws_iam_server_certificate"
		link.Region = "global"
	} else if a.Region != s.region {
		return errLBInventory
	}
	r.Links = append(r.Links, link)
	return nil
}

func (s *lbInventory) certificates(ctx context.Context, parent, def string, managed bool) error {
	c := s.collection
	foundDefault := false
	err := inventoryPages(ctx, c, func(marker *string) (*string, error) {
		p, err := s.svc.DescribeListenerCertificates(ctx, &elb.DescribeListenerCertificatesInput{ListenerArn: &parent, Marker: marker})
		if err != nil {
			return nil, err
		}
		if p.Certificates == nil {
			return nil, errLBInventory
		}
		for _, cert := range p.Certificates {
			id := aws.ToString(cert.CertificateArn)
			if cert.IsDefault == nil {
				return nil, errLBInventory
			}
			if *cert.IsDefault {
				if foundDefault || id != def {
					return nil, errLBInventory
				}
				foundDefault = true
				continue
			}
			if id == def {
				continue
			} // the default can also be in the SNI list
			r := lbObservation(parent+"_"+id, managed, nil)
			lbLink(&r, "aws_lb_listener", parent, "listener")
			if err := s.certificateLink(&r, parent, id, "certificate"); err != nil {
				return nil, err
			}
			c.Resources = append(c.Resources, r)
		}
		return p.NextMarker, nil
	})
	if err == nil && !foundDefault {
		return errLBInventory
	}
	return err
}

func (s *lbInventory) groups(ctx context.Context) func(*string) (*string, error) {
	return func(marker *string) (*string, error) {
		p, err := s.svc.DescribeTargetGroups(ctx, &elb.DescribeTargetGroupsInput{Marker: marker})
		if err != nil {
			return nil, err
		}
		if p.TargetGroups == nil {
			return nil, errLBInventory
		}
		ids := make([]string, 0, len(p.TargetGroups))
		for i := range p.TargetGroups {
			tg := &p.TargetGroups[i]
			if tg.Protocol == types.ProtocolEnumGeneve {
				s.collection.Status = inventory.Incomplete
				continue
			}
			ids = append(ids, aws.ToString(tg.TargetGroupArn))
		}
		managed, err := s.tags(ctx, "aws_lb_target_group", ids)
		if err != nil {
			return nil, err
		}
		for i := range p.TargetGroups {
			tg := &p.TargetGroups[i]
			if tg.Protocol == types.ProtocolEnumGeneve {
				continue
			}
			id := aws.ToString(tg.TargetGroupArn)
			if tg.TargetType == "" {
				return nil, errLBInventory
			}
			if s.collection.Type == "aws_lb_target_group_attachment" {
				if err := s.targets(ctx, id, tg.TargetType, managed[id].kubernetes()); err != nil {
					if s.childDenied(err) {
						continue
					}
					return nil, err
				}
				continue
			}
			r := lbObservation(id, false, managed[id])
			r.Name = aws.ToString(tg.TargetGroupName)
			r.Config = map[string]string{"target_type": string(tg.TargetType), "protocol": string(tg.Protocol), "ip_address_type": string(tg.IpAddressType)}
			lbPort(r.Config, tg.Port)
			// Lambda targets use neither a protocol nor a port. Only HTTP
			// target groups have a protocol version.
			function := tg.TargetType == types.TargetTypeEnumLambda
			inventory.SetOptional(r.Config, "protocol", string(tg.Protocol), function)
			inventory.SetOptional(r.Config, "port", r.Config["port"], function)
			inventory.SetOptional(r.Config, "protocol_version", aws.ToString(tg.ProtocolVersion),
				function || tg.Protocol != "" && tg.Protocol != types.ProtocolEnumHttp && tg.Protocol != types.ProtocolEnumHttps)
			lbHealthCheck(r.Config, tg)
			if tg.VpcId != nil {
				lbLink(&r, "aws_vpc", *tg.VpcId, "vpc")
			}
			for _, lb := range tg.LoadBalancerArns {
				if !s.valid("aws_lb", lb) || strings.Contains(lb, ":loadbalancer/gwy/") {
					return nil, errLBInventory
				}
				lbLink(&r, "aws_lb", lb, "load-balancer")
			}
			s.collection.Resources = append(s.collection.Resources, r)
		}
		return p.NextMarker, nil
	}
}

func (s *lbInventory) targets(ctx context.Context, parent string, kind types.TargetTypeEnum, managed bool) error {
	p, err := s.svc.DescribeTargetHealth(ctx, &elb.DescribeTargetHealthInput{TargetGroupArn: &parent})
	if err != nil {
		return err
	}
	if p.TargetHealthDescriptions == nil {
		return errLBInventory
	}
	for i := range p.TargetHealthDescriptions {
		description := &p.TargetHealthDescriptions[i]
		t := description.Target
		if t == nil {
			return errLBInventory
		}
		// Draining targets are already absent from provider attachment state.
		if description.TargetHealth != nil && description.TargetHealth.Reason == types.TargetHealthReasonEnumDeregistrationInProgress {
			continue
		}
		id, zone := aws.ToString(t.Id), aws.ToString(t.AvailabilityZone)
		if id == "" || strings.Contains(id, ",") || strings.Contains(zone, ",") {
			return errLBInventory
		}
		r := inventory.Resource{ID: parent + "," + id, Ownership: "unknown", Config: map[string]string{"target_type": string(kind)}}
		if managed {
			r.Ownership = "external"
			r.Evidence = []string{"kubernetes-target-group"}
		}
		lbLink(&r, "aws_lb_target_group", parent, "registered-with")
		switch kind {
		case types.TargetTypeEnumInstance:
			lbLink(&r, "aws_instance", id, "target")
		case types.TargetTypeEnumAlb:
			if !s.valid("aws_lb", id) || !strings.Contains(id, ":loadbalancer/app/") {
				return errLBInventory
			}
			lbLink(&r, "aws_lb", id, "target")
		case types.TargetTypeEnumIp, types.TargetTypeEnumLambda:
		default:
			return errLBInventory
		}
		lbPort(r.Config, t.Port)
		if t.Port != nil || zone != "" {
			r.ID += "," + r.Config["port"]
		}
		if zone != "" {
			r.ID += "," + zone
		}
		// The identity above keeps only reported parts of the target.
		inventory.SetOptional(r.Config, "port", r.Config["port"], kind == types.TargetTypeEnumLambda)
		inventory.SetOptional(r.Config, "availability_zone", zone, kind != types.TargetTypeEnumIp)
		s.collection.Resources = append(s.collection.Resources, r)
	}
	return nil
}
