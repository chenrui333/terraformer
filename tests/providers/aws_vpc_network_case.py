# SPDX-License-Identifier: Apache-2.0
"""Owned VPC attachments, flow log configuration, and inline prefix-list entries."""

from aws_api import ACCOUNT, REGION, adoptable, query_case


def case(key):
    suffix = "0123456789abcdef0"
    vpc, dhcp, flow, gateway, prefix = (f"{kind}-{suffix}" for kind in ("vpc", "dopt", "fl", "eigw", "pl"))
    foreign = "210987654321"
    log_format = "${version} ${account-id} ${srcaddr} ${action}"
    tags = "<tagSet><item><key>Name</key><value>fixture</value></item></tagSet>"

    def options(identity, domain):
        return f"""<item><dhcpOptionsId>{identity}</dhcpOptionsId><ownerId>{ACCOUNT}</ownerId>
          <dhcpConfigurationSet><item><key>domain-name</key><valueSet><item><value>{domain}</value></item></valueSet></item>
          <item><key>domain-name-servers</key><valueSet><item><value>AmazonProvidedDNS</value></item></valueSet></item>
          </dhcpConfigurationSet>{tags}</item>"""

    def network(identity, owner, option):
        return f"""<item><vpcId>{identity}</vpcId><ownerId>{owner}</ownerId><state>available</state>
          <dhcpOptionsId>{option}</dhcpOptionsId></item>"""

    def log(identity, target):
        return f"""<item><flowLogId>{identity}</flowLogId><flowLogStatus>ACTIVE</flowLogStatus><resourceId>{target}</resourceId>
          <logDestinationType>s3</logDestinationType><logDestination>arn:aws:s3:::fixture-flow-logs</logDestination>
          <logFormat>{log_format}</logFormat><trafficType>ALL</trafficType><maxAggregationInterval>600</maxAggregationInterval>
          {tags}</item>"""

    def egress(identity, target, status):
        return f"""<item><egressOnlyInternetGatewayId>{identity}</egressOnlyInternetGatewayId>
          <attachmentSet><item><vpcId>{target}</vpcId><state>{status}</state></item></attachmentSet>{tags}</item>"""

    def managed(identity, owner, extra=""):
        return f"""<item><prefixListId>{identity}</prefixListId><prefixListName>fixture</prefixListName>
          <prefixListArn>arn:aws:ec2:{REGION}:{owner}:prefix-list/{identity}</prefixListArn>
          <addressFamily>IPv4</addressFamily><maxEntries>8</maxEntries><version>2</version><ownerId>{owner}</ownerId>
          <state>modify-complete</state>{extra}{tags}</item>"""

    # Every first page contains only ineligible objects. These must not terminate a scan.
    pages = {
        "DescribeVpcs": ("vpcSet", {"VpcId.1": vpc}, network(vpc, ACCOUNT, dhcp),
                         network("vpc-shared", foreign, dhcp) + network("vpc-default", ACCOUNT, "dopt-default")),
        "DescribeDhcpOptions": ("dhcpOptionsSet", {"DhcpOptionsId.1": dhcp}, options(dhcp, "corp.example"),
                                options("dopt-default", f"{REGION}.compute.internal")),
        "DescribeFlowLogs": ("flowLogSet", {"FlowLogId.1": flow}, log(flow, vpc), log("fl-shared", "vpc-shared")),
        "DescribeEgressOnlyInternetGateways": ("egressOnlyInternetGatewaySet", {"EgressOnlyInternetGatewayId.1": gateway},
                                              egress(gateway, vpc, "attached"), egress("eigw-other", "vpc-shared", "attached")
                                              + egress("eigw-gone", vpc, "detaching")),
        "DescribeManagedPrefixLists": ("prefixListSet", {"PrefixListId.1": prefix}, managed(prefix, ACCOUNT),
                                       managed("pl-shared", foreign) + managed("pl-system", "AWS")
                                       + managed("pl-ipam", ACCOUNT, "<ipamPrefixListResolverSyncEnabled>true</ipamPrefixListResolverSyncEnabled>")),
    }

    def respond(action, params):
        if action == "GetManagedPrefixListEntries" and params == {"PrefixListId": prefix}:
            return "<entrySet><item><cidr>10.0.0.0/16</cidr><description>internal</description></item></entrySet>"
        if action not in pages:
            return None
        name, lookup, valid, excluded = pages[action]
        filters = {"Filter.1.Name": "owner-id", "Filter.1.Value.1": ACCOUNT} if action == "DescribeVpcs" else {}
        if params == filters:
            return f"<{name}>{excluded}</{name}><nextToken>second</nextToken>"
        if params in (lookup, {**filters, "NextToken": "second"}):
            return f"<{name}>{valid}</{name}>"
        return None

    def identity(kind, attrs):
        if kind == "aws_vpc_dhcp_options_association":
            if attrs["dhcp_options_id"] != dhcp or attrs["vpc_id"] != vpc:
                raise RuntimeError("wrong DHCP binding")
        elif kind == "aws_vpc_dhcp_options":
            if attrs["domain_name"] != "corp.example" or attrs["domain_name_servers"] != ["AmazonProvidedDNS"]:
                raise RuntimeError("wrong DHCP configuration")
        elif kind == "aws_ec2_managed_prefix_list":
            if attrs["entry"] != [{"cidr": "10.0.0.0/16", "description": "internal"}]:
                raise RuntimeError("missing inline prefix entry")
        elif attrs["vpc_id"] != vpc or (kind == "aws_flow_log" and attrs["log_format"] != log_format):
            raise RuntimeError("wrong VPC or log format")
        return attrs["id"]

    def check_hcl(files):
        text = "\n".join(files.values())
        if log_format.replace("${", "$${") not in text or "10.0.0.0/16" not in text:
            raise RuntimeError("lost flow log template or prefix list entry")

    result = query_case(key, "vpc_network", "ec2", respond, discovery=list(pages),
                        reads=[*pages, "GetManagedPrefixListEntries"],
                        expected={"aws_vpc_dhcp_options": [dhcp], "aws_vpc_dhcp_options_association": [f"{dhcp}-{vpc}"],
                                  "aws_egress_only_internet_gateway": [gateway], "aws_flow_log": [flow],
                                  "aws_ec2_managed_prefix_list": [prefix]})
    result.update(identity=identity, check_hcl=check_hcl)

    def scan(action, params):
        if action == "DescribeVpcs":
            return f"<vpcSet>{network(vpc, ACCOUNT, dhcp).replace('</item>', '<isDefault>false</isDefault></item>')}</vpcSet>"
        name, _, valid, _ = pages[action]
        return f"<{name}>{valid}</{name}>"

    return adoptable(result, {"aws_vpc_dhcp_options": [dhcp], "aws_egress_only_internet_gateway": [gateway], "aws_flow_log": [flow],
                              "aws_ec2_managed_prefix_list": [prefix]}, parents=["aws_vpc"],
                     scan=query_case(key, "", "ec2", scan, expected={}, discovery=[], reads=[]))
