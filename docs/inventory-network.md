# AWS network inventory

Request these types explicitly. Use a regional scan for EC2 and RAM and a separate `--region global` scan for Route 53. This is metadata for review, not a Terraform configuration or permission to adopt resources. Among these types, only an explicitly targeted public hosted zone or an internet gateway on a verified VPC can qualify for an [adoption suggestion](adoption.md). An account match does not establish who manages the configuration.

| Inventory type | Read permission | Evidence and limits |
| --- | --- | --- |
| `aws_route_table`, `aws_route_table_association` | `ec2:DescribeRouteTables` | Tables include the VPC, route count, propagation and target references. Main tables are protected. Only explicit subnet and gateway bindings produce association rows. `rtbassoc-…` is the state identity, not the composite import argument. |
| `aws_internet_gateway`, `aws_egress_only_internet_gateway` | `ec2:DescribeInternetGateways`, `ec2:DescribeEgressOnlyInternetGateways`, respectively | Attached VPCs. EC2 does not report the egress-only gateway owner or label the default VPC's internet gateway. Include `aws_vpc` in the scan to exclude the latter from adoption. A gateway whose tags name another manager is external; inventory records the kind of manager, not the tags. |
| `aws_nat_gateway`, `aws_eip` | `ec2:DescribeNatGateways`, `ec2:DescribeAddresses`, respectively | NAT state, connectivity, availability mode, address count, subnet, VPC, table, network interface and allocation references where present. The count is of reported address entries, not unique interfaces or usable IPs. NAT ownership is unknown. EIPs require allocation IDs; the attached interface's owner is not the allocation owner. Service-managed addresses are external. |
| `aws_network_acl` | `ec2:DescribeNetworkAcls` | VPC, associated subnets, entry count and default flag. Default ACLs are external. |
| `aws_vpc_security_group_ingress_rule`, `aws_vpc_security_group_egress_rule` | `ec2:DescribeSecurityGroupRules` | Direction-specific `sgr-…` identities, ports, protocol, CIDRs, group or prefix-list references, peer VPC and peering status. A group owner does not establish the VPC owner. Not the legacy `aws_security_group_rule` identity. A group owner cannot prove that a rule is not implicit or managed inline. |
| `aws_ec2_managed_prefix_list` | `ec2:DescribeManagedPrefixLists` | Family, capacity and state, not entries. AWS and IPAM-managed lists are protected. |
| `aws_vpc_endpoint`, `aws_vpc_endpoint_service` | `ec2:DescribeVpcEndpoints`, `ec2:DescribeVpcEndpointServiceConfigurations`, respectively | Network interfaces, private DNS flag, service region and service load balancer ARNs. Requester-managed endpoints are external. A service ID in an endpoint name does not identify the publisher account. The service link is inferred only when EC2 reports a service region; otherwise the ID is an unscoped dependency. No policies or allowed principals. |
| `aws_vpc_endpoint_service_allowed_principal` | `ec2:DescribeVpcEndpointServiceConfigurations`, `ec2:DescribeVpcEndpointServicePermissions` | Available publisher services only. Principal type, IAM account when present and reported permission type, not effective access or policy bodies. |
| `aws_vpc_peering_connection` | `ec2:DescribeVpcPeeringConnections` | Requester and accepter VPC IDs, regions and accounts. Requester ownership is distinct from acceptance. |
| `aws_ec2_transit_gateway`, `aws_ec2_transit_gateway_vpc_attachment` | `ec2:DescribeTransitGateways`, `ec2:DescribeTransitGatewayAttachments`, respectively | Default association and propagation table links. The VPC-filtered attachment list reports both owners and the table association when available. No per-subnet detail or acceptance claim. |
| `aws_ec2_transit_gateway_route_table` | `ec2:DescribeTransitGatewayRouteTables` | State, gateway, default association and propagation flags. Neither a default nor visibility proves ownership. |
| `aws_ec2_transit_gateway_route` | `ec2:DescribeTransitGatewayRouteTables`, `ec2:SearchTransitGatewayRoutes` | Static CIDR routes only, keyed by table and destination, including blackholes. No learned routes or prefix-list expansions. A truncated result without a continuation makes coverage incomplete. |
| `aws_ec2_transit_gateway_route_table_association`, `aws_ec2_transit_gateway_route_table_propagation` | `ec2:DescribeTransitGatewayRouteTables` plus `ec2:GetTransitGatewayRouteTableAssociations` or `ec2:GetTransitGatewayRouteTablePropagations`, respectively | Attachment bindings keyed by table and attachment. Includes state and resource type, not route table announcements. VPC attachments have inferred links; other attachment IDs remain untyped. [Adoption](adoption.md) matches both parts of the state ID. A denied child read leaves coverage incomplete. |
| `aws_ram_resource_share` | `ram:GetResourceShares` | Both owned and received shares, keyed by full ARN. Includes feature set, status and external-principal setting, not membership or acceptance. |
| `aws_ram_principal_association`, `aws_ram_resource_association` | `ram:GetResourceShares`, `ram:GetResourceShareAssociations` | Associated members of active, standard, self-owned shares only. Principal category and account or resource service. Only verified local subnets, transit gateways and managed prefix lists get resource links. Unsupported identities leave coverage incomplete. |
| `aws_ec2_transit_gateway_peering_attachment` | `ec2:DescribeTransitGatewayPeeringAttachments` | Regional requester and accepter gateway links with explicit accounts. Only available local requester attachments can be account-owned. Incomplete sides and Cloud WAN peers are excluded with incomplete coverage. No acceptance claim. |
| `aws_route53_zone` | `route53:ListHostedZones` | Zone ID without `/hostedzone/`, DNS name and private flag when available. Linked services are external. |
| `aws_route53_record` | `route53:ListHostedZones` and `route53:ListResourceRecordSets` | Lists every zone and record set. Zone, normalized DNS name, type and a digest of any routing identifier distinguish records. This is not a Terraform state ID. Includes TTL and alias flag, never record values, alias targets or raw routing identifiers. Apex NS/SOA, traffic-policy records and linked-service zones are protected; other record ownership is unknown. `delegation-ns` marks a child NS record, not proof of effective delegation or a match to any hosted zone. |

PrivateLink permission and RAM membership keys combine the parent ID with a digest of the member identity (including permission type for PrivateLink). They are not Terraform state IDs; adoption matches the parent and member recorded in state. Ownership refers to the publishing service or share, not the target principal. Denied child reads leave coverage incomplete.

Only active peering connections in the requester account and region can be account-owned. Same-account observations in the accepter region are marked `unknown` with `accepter-side` evidence. Otherwise account-owned peerings and RAM shares must be active, and transit gateways and attachments must be available. Inactive, failed or deleted objects remain visible as `unknown` with `not-active` evidence. Foreign and managed objects remain external.

The same `not-active` safeguard covers route table bindings that are not associated, endpoints and endpoint services that are not available, and prefix lists outside completed create, modify or restore states. PrivateLink load balancer links require a valid regional ARN of the advertised kind. A denied record read makes the record collection incomplete, but other hosted zones are still scanned.

Route targets are dependencies, not separate route resources. Links with an explicit owner use that account. Links without owner evidence are marked `inferred` and refer to the observation visible in the scan, not necessarily the owning account. Do not infer reachability or effective policy from links or counts. Changes to destinations, ACL entries, prefix-list contents or DNS values may be invisible. Review incomplete and denied collections before interpreting missing objects. Treat snapshots as sensitive: they include DNS names, account identifiers, network topology and CIDRs.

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
| `aws_vpn_gateway` | `ec2:DescribeVpnGateways` | Gateway state and type, attached VPCs. Route tables can point back to the gateway through routes and propagation. |
| `aws_customer_gateway` | `ec2:DescribeCustomerGateways` | State and type only. Neither gateway API establishes account ownership. |
| `aws_vpc_endpoint_connection_notification` | `ec2:DescribeVpcEndpointConnectionNotifications` | Notification state, endpoint or service, and destination SNS topic. The topic's account does not identify the notification owner. |
| `aws_networkfirewall_firewall` | `network-firewall:ListFirewalls`, `network-firewall:DescribeFirewall` | Standard firewalls, status, deletion protection, policy, VPC and subnets or transit gateway. Excludes the separate internet gateway firewall type. |
| `aws_networkfirewall_firewall_policy` | `network-firewall:ListFirewallPolicies`, `network-firewall:DescribeFirewallPolicy` | State and references to stateful and stateless groups. AWS-managed group ARNs remain dependencies, not account-owned inventory. |
| `aws_networkfirewall_rule_group` | `network-firewall:ListRuleGroups` | Account-scope group ARNs and types. No rule bodies. |
| `aws_route53_health_check` | `route53:ListHealthChecks` | Type, disabled flag when returned and calculated checks' child IDs. Service-linked checks are external. |
| `aws_route53_query_log` | `route53:ListQueryLoggingConfigs` | Hosted zone and regional CloudWatch Logs destination. |
| `aws_route53_delegation_set` | `route53:ListReusableDelegationSets` | Reusable set IDs and name server counts. |

These types are for observation and state comparison, not automatic adoption. Gateway scans never call `DescribeVpnConnections` or collect tunnel configuration, pre-shared keys, device names or customer gateway addresses. Health check search strings and request paths are omitted. Treat snapshots as sensitive: they still contain resource identifiers and network topology.

If a firewall detail read is denied, the collection is incomplete even when listing succeeds. Missing links in an incomplete collection are not evidence that no relationship exists. Cross-account and cross-region links may point outside the selected snapshots.
