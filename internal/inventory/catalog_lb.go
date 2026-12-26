// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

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
	// A caller-owned ARN does not rule out controller reconciliation. None
	// of these observations alone authorizes an automatic import suggestion.
	Register("aws_lb", Capability{Service: "alb", Fields: []string{"ip_address_type", "load_balancer_type", "scheme", "state", "private_link_inbound_rules"}, StateID: lazyregexp.New(`^` + prefix + `loadbalancer/` + lb + `$`)})
	Register("aws_lb_target_group", Capability{Service: "alb", Fields: []string{"ip_address_type", "port", "protocol", "target_type", "protocol_version",
		"health_check_enabled", "health_check_protocol", "health_check_port", "health_check_interval", "health_check_timeout", "healthy_threshold", "unhealthy_threshold", "health_check_matcher"}, StateID: lazyregexp.New(`^` + prefix + `targetgroup/` + name + `$`)})
	Register("aws_lb_listener", Capability{Service: "alb", Fields: []string{"port", "protocol", "ssl_policy", "mutual_authentication_mode", "default_action_types"}, StateID: lazyregexp.New(`^` + listener + `$`)})
	Register("aws_lb_listener_rule", Capability{Service: "alb", Fields: []string{"priority", "action_types", "condition_fields"}, StateID: lazyregexp.New(`^` + prefix + `listener-rule/` + routing + child + child + `$`)})
	Register("aws_lb_listener_certificate", Capability{Service: "alb", StateID: lazyregexp.New(`^` + prefix + `listener/` + routing + child + `_` + cert + `$`)})
	// DescribeTargetHealth can report a resolved port and AZ even when the
	// provider ID omits them. Adoption requires the port to be in state.
	Register("aws_lb_target_group_attachment", Capability{Service: "alb", Fields: []string{"availability_zone", "port", "target_type"}, StateID: lazyregexp.New(`^` + prefix + `targetgroup/` + name + `,[^,[:cntrl:]]+(?:,[1-9][0-9]{0,4}(?:,[a-z0-9-]+)?|,,[a-z0-9-]+)?$`)})
}
