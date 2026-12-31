// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	const (
		prefix = `arn:aws[a-z0-9-]*:elasticloadbalancing:[a-z0-9-]+:[0-9]{12}:`
		name   = `[a-zA-Z0-9-]{1,32}/[a-f0-9]{16}`
		// Gateway Load Balancers and their listeners are valid in bound
		// state even though discovery marks their coverage incomplete.
		lb       = `(?:app|net|gwy)/` + name
		routing  = `(?:app|net)/` + name
		child    = `/[a-f0-9]{16}`
		listener = prefix + `listener/` + lb + child
		cert     = `arn:aws[a-z0-9-]*:(?:acm:[a-z0-9-]+:[0-9]{12}:certificate/[a-f0-9-]{36}|iam::[0-9]{12}:server-certificate/[!-~]+)`
	)
	// Tags can rule out a controller for a load balancer. ACK does not tag its
	// target groups, and deployments rewrite listeners and rules without one.
	register("aws_lb", "alb", `^`+prefix+`loadbalancer/`+lb+`$`, "ip_address_type load_balancer_type scheme state private_link_inbound_rules", importByID)
	register("aws_lb_target_group", "alb", `^`+prefix+`targetgroup/`+name+`$`, "ip_address_type port protocol target_type protocol_version health_check_enabled health_check_protocol health_check_port health_check_interval health_check_timeout healthy_threshold unhealthy_threshold health_check_matcher", 0)
	register("aws_lb_listener", "alb", `^`+listener+`$`, "port protocol ssl_policy mutual_authentication_mode default_action_types", 0)
	register("aws_lb_listener_rule", "alb", `^`+prefix+`listener-rule/`+routing+child+child+`$`, "priority action_types condition_fields", 0)
	register("aws_lb_listener_certificate", "alb", `^`+prefix+`listener/`+routing+child+`_`+cert+`$`, "", 0)
	// DescribeTargetHealth can report a resolved port and AZ even when the
	// provider ID omits them. Adoption requires the port to be in state.
	register("aws_lb_target_group_attachment", "alb", `^`+prefix+`targetgroup/`+name+`,[^,[:cntrl:]]+(?:,[1-9][0-9]{0,4}(?:,[a-z0-9-]+)?|,,[a-z0-9-]+)?$`, "availability_zone port target_type", 0)
}
