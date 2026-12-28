# Regional AWS load balancing inventory

The `alb` family observes Application and Network Load Balancers. Select each type separately. These are read-only observations, not generated configuration or automatic import recommendations.

| Type | Identity and relationships |
| --- | --- |
| `aws_lb` | Load balancer ARN and state; VPC, subnets, security groups, inferred Elastic IP allocations and PrivateLink inbound rule enforcement when returned. No address values. |
| `aws_lb_target_group` | Group ARN, including unattached groups; protocol version, health check settings except the path, VPC and associated load balancers |
| `aws_lb_listener` | Listener ARN; mutual authentication mode, default action types, load balancer, forwarding groups and default certificate |
| `aws_lb_listener_rule` | Non-default rule ARN on ALBs and dual-stack NLBs; listener, priority, action types, condition fields such as `path-pattern`, and forwarding groups |
| `aws_lb_listener_certificate` | `listenerARN_certificateARN` for additional SNI certificates only. The default stays on the listener even when repeated in the SNI list. ACM links are regional; IAM server certificate links use global ARNs, not IAM's opaque state IDs. |
| `aws_lb_target_group_attachment` | `groupARN,targetID[,port][,zone]` with an empty port slot when only the zone is set. Links to the group and instance or ALB targets. IP and Lambda identities are recorded without guessing resource ownership. AWS may resolve omitted ports and zones. [Adoption](adoption.md#when-state-and-inventory-ids-differ) requires the port in state, except for Lambda, and accepts an omitted zone only for a single registration. |

All scans require `elasticloadbalancing:DescribeTags` for ownership checks. Load balancer scans use `DescribeLoadBalancers`; child scans add `DescribeListeners` and, only for the selected type, `DescribeRules` or `DescribeListenerCertificates`. Group scans use `DescribeTargetGroups`; registrations add `DescribeTargetHealth`. Missing tag coverage, later denials, inconsistent identities, unsupported actions and Gateway Load Balancer or GENEVE parents prevent complete coverage. A denied listener, rule, certificate or target health read leaves coverage incomplete, but does not hide readable siblings. Gateway Load Balancer and listener ARNs are recognized in bound Terraform state without claiming that inventory covers them. Classic ELB is a different API.

Only `active` and `active_impaired` load balancers can be classified as account-owned. Other states remain visible as unknown unless controller evidence establishes external management. Targets with `Target.DeregistrationInProgress` are no longer counted as registrations. ELB does not identify owners for VPC, subnet, security group or instance IDs, so those links are inferred; in a shared VPC, check the owning account separately.

Controller stack, resource, service, ingress, EKS cluster or owned Kubernetes cluster tags mark objects and their children external. Registrations inherit `kubernetes-target-group` evidence. A shared cluster tag or a `k8s-` name does not prove management. Untagged TargetGroupBindings, ECS services and Auto Scaling groups can replace targets; other registrations remain unknown. A caller-account ARN identifies an AWS account, not the tool managing a resource.

Only routing relationships and selected metadata are compared. OIDC, Cognito and JWT actions contribute `authentication-action` evidence, never settings or credentials. AWS does not return the OIDC secret needed to reconstruct configuration. Condition values, query strings, redirects, response bodies, transforms, health check paths, raw tags and certificate contents are not exported. A complete list does not establish routing equivalence or safe adoption.

## Classic Load Balancers

`aws_elb` requires `elasticloadbalancing:DescribeLoadBalancers` and uses the load balancer name. It records whether the balancer is internal, the number of listeners and the health check timing, and links its subnets and security groups. The health check target, DNS name and instances are not recorded. The response has no tags, so inventory cannot show whether a Kubernetes service created the balancer.
