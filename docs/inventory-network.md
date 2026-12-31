# AWS network inventory

Request these types explicitly. Use a regional scan for EC2 and RAM and a separate `--region global` scan for Route 53. This is metadata for review, not a Terraform configuration or permission to adopt resources. Several of these types can qualify for an [adoption suggestion](adoption.md) for an explicit target. An account match does not establish who manages the configuration.

| Inventory type | Read permission | Evidence and limits |
| --- | --- | --- |
| `aws_route_table`, `aws_route_table_association` | `ec2:DescribeRouteTables` | Tables include the VPC, route count, propagation and target references. Main tables are protected. Only explicit subnet and gateway bindings produce association rows. `rtbassoc-…` is the state identity, not the composite import argument. |
| `aws_internet_gateway`, `aws_egress_only_internet_gateway` | `ec2:DescribeInternetGateways`, `ec2:DescribeEgressOnlyInternetGateways`, respectively | Whether the gateway is attached, and the attached VPCs. EC2 does not report the egress-only gateway owner; include `aws_vpc` to let adoption use the VPC owner. EC2 also does not label the default VPC's internet gateway. Include `aws_vpc` in the scan to exclude the latter from adoption. A gateway whose tags name another manager is external; inventory records the kind of manager, not the tags. |
| `aws_vpc_dhcp_options` | `ec2:DescribeDhcpOptions` | Domain name, whether Amazon's DNS server is used, DNS, NTP and NetBIOS server counts, NetBIOS node type and IPv6 lease time. Server addresses are not recorded. A set whose tags name another manager is external. EC2 does not label the default set. One that exactly matches the Region's default is external, and any other set without recognizably custom settings is `unknown`. |
| `aws_vpc_dhcp_options_association` | `ec2:DescribeVpcs`, `ec2:DescribeDhcpOptions` | The options set and VPC of each binding, owned by the VPC owner. The state ID is `dopt-…-vpc-…`, but `terraform import` takes the VPC ID. Bindings to a default or undecided set are not account-owned. A VPC without an options set has no binding. If the options cannot be read, bindings remain visible as `unknown` and coverage is incomplete. |
| `aws_nat_gateway`, `aws_eip` | `ec2:DescribeNatGateways`, `ec2:DescribeAddresses`, respectively | NAT state, connectivity, availability mode, address count, subnet, VPC, table, network interface and allocation references where present. The count is of reported address entries, not unique interfaces or usable IPs. EC2 does not name the owner of a NAT gateway. Include `aws_vpc` in the scan to let adoption use the VPC owner. EIPs require allocation IDs; the attached interface's owner is not the allocation owner. Service-managed addresses are external. |
| `aws_network_acl` | `ec2:DescribeNetworkAcls` | VPC, associated subnets, entry count and default flag. Default ACLs are external. |
| `aws_vpc_security_group_ingress_rule`, `aws_vpc_security_group_egress_rule` | `ec2:DescribeSecurityGroupRules` | Direction-specific `sgr-…` identities, ports, protocol, CIDRs, group or prefix-list references, peer VPC and peering status. A group owner does not establish the VPC owner. A group owner cannot prove that a rule is not implicit or managed inline, so ownership is unknown. State of the group lists its rules whether or not they are inline. An `aws_security_group_rule` with one source [matches by its recorded rule ID](adoption.md#when-state-and-inventory-ids-differ). |
| `aws_ec2_managed_prefix_list` | `ec2:DescribeManagedPrefixLists` | Family, capacity and state, not entries. AWS and IPAM-managed lists are protected. |
| `aws_vpc_endpoint`, `aws_vpc_endpoint_service` | `ec2:DescribeVpcEndpoints`, `ec2:DescribeVpcEndpointServiceConfigurations`, respectively | Network interfaces, private DNS flag, service region, IP address types and service load balancer ARNs. `service` is the AWS service name without its region, such as `com.amazonaws.s3`, or `(not set)` for a private service. Requester-managed endpoints are external. A service ID in an endpoint name does not identify the publisher account. The service link is inferred only when EC2 reports a service region; otherwise the ID is an unscoped dependency. No policies or allowed principals. |
| `aws_vpc_endpoint_service_allowed_principal` | `ec2:DescribeVpcEndpointServiceConfigurations`, `ec2:DescribeVpcEndpointServicePermissions` | Available publisher services only. Principal type, IAM account when present, reported permission type and the permission ID as the name, not effective access or policy bodies. |
| `aws_vpc_peering_connection` | `ec2:DescribeVpcPeeringConnections` | Requester and accepter VPC IDs, regions and accounts. Requester ownership is distinct from acceptance. |
| `aws_ec2_transit_gateway`, `aws_ec2_transit_gateway_vpc_attachment` | `ec2:DescribeTransitGateways`, `ec2:DescribeTransitGatewayAttachments`, respectively | Gateway ASN, DNS, ECMP, security group referencing, shared attachment acceptance and default route table settings. Default association and propagation table links. The VPC-filtered attachment list reports both owners and the table association when available. No per-subnet detail or acceptance claim. |
| `aws_ec2_transit_gateway_route_table` | `ec2:DescribeTransitGatewayRouteTables` | State, gateway, default association and propagation flags. Neither a default nor visibility proves ownership. |
| `aws_ec2_transit_gateway_policy_table` | `ec2:DescribeTransitGatewayPolicyTables` | State and gateway. EC2 names no owner. |
| `aws_ec2_transit_gateway_policy_table_association` | `ec2:DescribeTransitGatewayPolicyTables`, `ec2:GetTransitGatewayPolicyTableAssociations` | State and attachment type, one read per table. EC2 names no owner. |
| `aws_ec2_transit_gateway_prefix_list_reference` | `ec2:DescribeTransitGatewayRouteTables`, `ec2:GetTransitGatewayPrefixListReferences` | State and blackhole flag, one read per route table. Links to the table and the prefix list. EC2 names no owner. |
| `aws_ec2_transit_gateway_route` | `ec2:DescribeTransitGatewayRouteTables`, `ec2:SearchTransitGatewayRoutes` | Static CIDR routes only, keyed by table and destination, including blackholes. No learned routes or prefix-list expansions. A truncated result without a continuation makes coverage incomplete. |
| `aws_ec2_transit_gateway_route_table_association`, `aws_ec2_transit_gateway_route_table_propagation` | `ec2:DescribeTransitGatewayRouteTables` plus `ec2:GetTransitGatewayRouteTableAssociations` or `ec2:GetTransitGatewayRouteTablePropagations`, respectively | Attachment bindings keyed by table and attachment. Includes state and resource type, not route table announcements. VPC attachments have inferred links; other attachment IDs remain untyped. [Adoption](adoption.md) matches both parts of the state ID. A denied child read leaves coverage incomplete. |
| `aws_ram_resource_share` | `ram:GetResourceShares` | Both owned and received shares, keyed by full ARN. Includes feature set, status and external-principal setting, not membership or acceptance. |
| `aws_ram_principal_association`, `aws_ram_resource_association` | `ram:GetResourceShares`, `ram:GetResourceShareAssociations` | Associated members of active, standard, self-owned shares only. Principal category and account or resource service. Only verified local subnets, transit gateways and managed prefix lists get resource links. Unsupported identities leave coverage incomplete. |
| `aws_ec2_transit_gateway_peering_attachment` | `ec2:DescribeTransitGatewayPeeringAttachments` | Regional requester and accepter gateway links with explicit accounts. Only available local requester attachments can be account-owned. Incomplete sides and Cloud WAN peers are excluded with incomplete coverage. No acceptance claim. |
| `aws_route53_zone` | `route53:ListHostedZones` | Zone ID without `/hostedzone/`, DNS name and private flag when available. Linked services are external. |
| `aws_route53_record` | `route53:ListHostedZones` and `route53:ListResourceRecordSets` | Lists every zone and record set. Zone, normalized DNS name, type and a digest of any routing identifier distinguish records. This is not a Terraform state ID. Includes TTL, alias flag, routing policy, weight, failover role and target health evaluation, never record values, alias targets or raw routing identifiers. Apex NS/SOA, traffic-policy records and linked-service zones are protected; other record ownership is unknown. `delegation-ns` marks a child NS record, not proof of effective delegation or a match to any hosted zone. |

PrivateLink permission and RAM membership keys combine the parent ID with a digest of the member identity (including permission type for PrivateLink). They are not Terraform state IDs; adoption matches the parent and member recorded in state. Ownership refers to the publishing service or share, not the target principal. Denied child reads leave coverage incomplete.

Only active peering connections in the requester account and region can be account-owned. Same-account observations in the accepter region are marked `unknown` with `accepter-side` evidence. Otherwise account-owned peerings and RAM shares must be active, and transit gateways and attachments must be available. Inactive, failed or deleted objects remain visible as `unknown` with `not-active` evidence. Foreign and managed objects remain external.

The same `not-active` safeguard covers route table bindings that are not associated, endpoints and endpoint services that are not available, and prefix lists outside completed create, modify or restore states. PrivateLink load balancer links require a valid regional ARN of the advertised kind. A denied record read makes the record collection incomplete, but other hosted zones are still scanned.

VPCs record secondary IPv4 ranges. Subnets record IPv6 assignment, DNS64 and IPv6-only flags. VPC DNS attributes need a separate read for each VPC and are not collected. Security groups record the number of rules in each direction and `public_ingress`, which is true if any inbound rule allows exactly `0.0.0.0/0` or `::/0`. It does not detect wide ranges split into parts. Scan the rule types to compare individual rules.

Route targets are dependencies, not separate route resources. Links with an explicit owner use that account. Links without owner evidence are marked `inferred` and refer to the observation visible in the scan, not necessarily the owning account. Do not infer reachability or effective policy from links or counts. Changes to destinations, ACL entries, prefix-list contents or DNS values may be invisible. Review incomplete and denied collections before interpreting missing objects. Treat snapshots as sensitive: they include DNS names, account identifiers, network topology and CIDRs.

## Route 53 Resolver

Resolver is regional. Scan it with the VPCs it serves:

```sh
terraformer inventory aws --profile audit --region us-east-1 --types aws_vpc,aws_route53_resolver_endpoint,aws_route53_resolver_rule,aws_route53_resolver_rule_association,aws_route53_resolver_query_log_config,aws_route53_resolver_query_log_config_association,aws_route53_resolver_firewall_rule_group,aws_route53_resolver_firewall_rule_group_association > resolver.json
```

| Type | Read permissions | What the scan records |
| --- | --- | --- |
| `aws_route53_resolver_endpoint` | `route53resolver:ListResolverEndpoints` | Status, direction, address type, protocols, number of addresses and metric flags. Links to the VPC and security groups. No addresses. |
| `aws_route53_resolver_rule` | `route53resolver:ListResolverRules` | Status, type, domain name, sharing and number of forwarding targets, not their addresses. Rules that another account shares are external, and so are the rules that AWS defines. `share_status` decides this, because AWS documents the reported owner as the account that a rule is shared with. |
| `aws_route53_resolver_rule_association` | `route53resolver:ListResolverRuleAssociations` | Status, with links to the rule and VPC. |
| `aws_route53_resolver_query_log_config` | `route53resolver:ListResolverQueryLogConfigs` | Status, sharing and destination service. Links to a log group; a bucket ARN names no account or region. |
| `aws_route53_resolver_query_log_config_association` | `route53resolver:ListResolverQueryLogConfigAssociations` | Status, with links to the configuration and VPC. |
| `aws_route53_resolver_firewall_rule_group` | `route53resolver:ListFirewallRuleGroups`, `route53resolver:GetFirewallRuleGroup` | Status, sharing and number of rules, not the rules or domains. |
| `aws_route53_resolver_firewall_rule_group_association` | `route53resolver:ListFirewallRuleGroupAssociations` | Status, priority and mutation protection. Links to the group and VPC. Associations that Firewall Manager creates are external. |
| `aws_route53_resolver_firewall_rule` | `route53resolver:ListFirewallRuleGroups`, `route53resolver:ListFirewallRules` | Action, priority, block response and protection settings of the rules in groups that the account owns. At least one read per group, and one more for each further page. Links to the group and domain list. The override domain is not recorded. |
| `aws_route53_resolver_firewall_domain_list` | `route53resolver:ListFirewallDomainLists`, `route53resolver:GetFirewallDomainList` | Status and number of domains, not the domains. One detail read for each list of the account. Lists that AWS or Firewall Manager maintains are external and get no detail read. |
| `aws_route53_resolver_config`, `aws_route53_resolver_firewall_config`, `aws_route53_resolver_dnssec_config` | `route53resolver:ListResolverConfigs`, `route53resolver:ListFirewallConfigs`, `route53resolver:ListResolverDnssecConfigs`, respectively | Reverse DNS rules, fail-open mode or DNSSEC validation, and a link to the VPC. A default value can be one that nobody chose, so its ownership is unknown. A VPC without DNSSEC validation has no row. |

AWS returns no owner for rule and query log associations, so their ownership is unknown. A shared rule or log configuration does not show who made the association. With [`--inspect-managers`](inventory.md#looking-for-other-managers), firewall domain lists, firewall rule groups and query log configurations of this account can get a [proposal](adoption.md). The other types never suggest an import.

## VPN gateways, PrivateLink notifications, firewalls and DNS checks

Run [inventory scans](inventory.md) separately for regional networking and global Route 53. Select both ends of a relationship to inspect them together. A link does not trigger a read of the target, prove ownership or authorize import.

```sh
terraformer inventory aws --profile audit --region us-east-1 --types aws_vpn_gateway,aws_customer_gateway,aws_vpc,aws_route_table > gateways.json
terraformer inventory aws --profile audit --region us-east-1 --types aws_vpc_endpoint_connection_notification,aws_vpc_endpoint,aws_vpc_endpoint_service > privatelink.json
terraformer inventory aws --profile audit --region us-east-1 --types aws_networkfirewall_firewall,aws_networkfirewall_firewall_policy,aws_networkfirewall_rule_group,aws_subnet,aws_vpc,aws_ec2_transit_gateway > firewalls.json
terraformer inventory aws --profile audit --region global --types aws_route53_health_check,aws_route53_query_log,aws_route53_delegation_set,aws_route53_zone > dns.json
```

| Type | Read permissions | What to look for |
| --- | --- | --- |
| `aws_vpn_gateway` | `ec2:DescribeVpnGateways` | Gateway state, type and ASN, attached VPCs. Route tables can point back to the gateway through routes and propagation. |
| `aws_customer_gateway` | `ec2:DescribeCustomerGateways` | State, type and BGP ASN only. Neither gateway API establishes account ownership. |
| `aws_vpc_endpoint_connection_notification` | `ec2:DescribeVpcEndpointConnectionNotifications` | Notification state, endpoint or service, and destination SNS topic. The topic's account does not identify the notification owner. |
| `aws_networkfirewall_firewall` | `network-firewall:ListFirewalls`, `network-firewall:DescribeFirewall` | Standard firewalls, status, deletion, policy change and subnet change protection, policy, VPC and subnets or transit gateway. Excludes the separate internet gateway firewall type. |
| `aws_networkfirewall_firewall_policy` | `network-firewall:ListFirewallPolicies`, `network-firewall:DescribeFirewallPolicy` | State, stateful rule order, default actions and references to stateful and stateless groups. Custom actions appear as `custom`, without their names. AWS-managed group ARNs remain dependencies, not account-owned inventory. |
| `aws_networkfirewall_rule_group` | `network-firewall:ListRuleGroups` | Account-scope group ARNs and types. No rule bodies. |
| `aws_route53_health_check` | `route53:ListHealthChecks` | Type, disabled and inverted flags when returned, port, request interval, failure threshold and calculated checks' child IDs. Service-linked checks are external. |
| `aws_route53_query_log` | `route53:ListQueryLoggingConfigs` | Hosted zone and regional CloudWatch Logs destination. |
| `aws_route53_delegation_set` | `route53:ListReusableDelegationSets` | Reusable set IDs and name server counts. |

These types are for observation and state comparison, not automatic adoption. Gateway scans never call `DescribeVpnConnections` or collect tunnel configuration, pre-shared keys, device names or customer gateway addresses. Health check search strings and request paths are omitted. Treat snapshots as sensitive: they still contain resource identifiers and network topology.

If a firewall detail read is denied, the collection is incomplete even when listing succeeds. Missing links in an incomplete collection are not evidence that no relationship exists. Cross-account and cross-region links may point outside the selected snapshots.

## API Gateway and WAF

| Type | Permission | State ID | What the scan records |
| --- | --- | --- | --- |
| `aws_api_gateway_rest_api` | `apigateway:GET` on `/restapis` | API ID | API key source, endpoint and address type, whether the default endpoint is disabled, compression and the number of binary media types. Links to VPC endpoints. The response contains the resource policy, which inventory discards. |
| `aws_apigatewayv2_api` | `apigateway:GET` on `/apis` | API ID | Protocol, address type, default endpoint, selection expressions and whether CORS is configured. An API that another service manages is external. |
| `aws_wafv2_web_acl` | `wafv2:ListWebACLs`, `wafv2:GetWebACL` | Web ACL ID | Scope, default action, number of rules and capacity |
| `aws_wafv2_ip_set` | `wafv2:ListIPSets`, `wafv2:GetIPSet` | IP set ID | Scope, address version and the number of addresses, not the addresses |

A scan of `us-east-1` also covers the web ACLs and IP sets for CloudFront. Those that Firewall Manager controls are external. Rules can match on secrets, so only their number is recorded.
