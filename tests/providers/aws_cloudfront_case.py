# SPDX-License-Identifier: Apache-2.0

from xml.etree import ElementTree

from aws_api import ACCOUNT, XML, api_case


def case(key):
    api = "/2020-05-31"
    anycast = f"{api}/anycast-ip-list"
    groups = f"{api}/connection-groups"
    stores = f"{api}/key-value-store"
    tags = f"{api}/tagging"
    ip_id = "ALIST123EXAMPLE"
    group_id = "CGROUP123EXAMPLE"
    store_id = "12345678-1234-4321-abcd-0123456789ab"
    arn = f"arn:aws:cloudfront::{ACCOUNT}:"
    modified = "<LastModifiedTime>2026-01-02T03:04:05Z</LastModifiedTime>"
    ip = f"""<Id>{ip_id}</Id><Name>fixture-ips</Name><Arn>{arn}anycast-ip-list/{ip_id}</Arn>
      <IpCount>3</IpCount><IpAddressType>ipv4</IpAddressType><Status>Deployed</Status>{modified}"""
    group = f"""<Id>{group_id}</Id><Name>fixture-edge</Name><Arn>{arn}connection-group/{group_id}</Arn>
      <CreatedTime>2026-01-01T03:04:05Z</CreatedTime>{modified}<Status>Deployed</Status>
      <AnycastIpListId>{ip_id}</AnycastIpListId><IsDefault>false</IsDefault><Enabled>true</Enabled>
      <RoutingEndpoint>d111111abcdef8.cloudfront.net</RoutingEndpoint>"""
    store = f"""<Id>{store_id}</Id><Name>fixture-store</Name><ARN>{arn}key-value-store/{store_id}</ARN>
      <Comment>Edge configuration</Comment><Status>READY</Status>{modified}"""
    ips = ''.join(f"<AnycastIp>192.0.2.{i}</AnycastIp>" for i in range(1, 4))
    reads = {
        f"{anycast}/{ip_id}": f"<AnycastIpList>{ip}<AnycastIps>{ips}</AnycastIps></AnycastIpList>",
        f"{api}/connection-group/{group_id}": f"<ConnectionGroup>{group}<Ipv6Enabled>false</Ipv6Enabled></ConnectionGroup>",
        f"{stores}/fixture-store": f"<KeyValueStore>{store}</KeyValueStore>",
    }
    resources = {arn + name for name in (f"anycast-ip-list/{ip_id}", f"connection-group/{group_id}",
                                         f"key-value-store/{store_id}")}

    def handle(method, host, path, query, body):
        if method == "POST" and path == groups and not query:
            request = ElementTree.fromstring(body)
            marker = request.findtext("{*}Marker")
            if marker is None:
                item = "<Id>DEFAULT</Id><Name>default</Name><IsDefault>true</IsDefault><Status>Deployed</Status>"
                cursor = "<NextMarker>page2</NextMarker>"
            elif marker == "page2":
                item = group + "<ETag>group-version</ETag>"
                cursor = ""
            else:
                return None
            return 200, (f"<ListConnectionGroupsResult><ConnectionGroups><ConnectionGroupSummary>{item}"
                         f"</ConnectionGroupSummary></ConnectionGroups>{cursor}</ListConnectionGroupsResult>"), XML
        if method != "GET" or body:
            return None
        if path == anycast:
            if not query:
                item = "<Id>PENDING</Id><Name>pending</Name><IpCount>3</IpCount><Status>Deploying</Status>"
                cursor = "<IsTruncated>true</IsTruncated><NextMarker>page2</NextMarker>"
            elif query == {"Marker": ["page2"]}:
                item = ip + "<ETag>ip-version</ETag>"
                cursor = "<IsTruncated>false</IsTruncated>"
            else:
                return None
            return 200, (f"<AnycastIpListCollection><Quantity>1</Quantity><Items><AnycastIpListSummary>{item}"
                         f"</AnycastIpListSummary></Items>{cursor}</AnycastIpListCollection>"), XML
        if path == stores and not query:
            return 200, (f"<KeyValueStoreList><Quantity>1</Quantity><Items><KeyValueStore>{store}"
                         "</KeyValueStore></Items></KeyValueStoreList>"), XML
        if path in reads and not query:
            return 200, reads[path], {**XML, "ETag": "fixture-version"}
        if path == tags and set(query) == {"Resource"} and query["Resource"][0] in resources:
            return 200, "<Tags><Items><Tag><Key>Environment</Key><Value>fixture</Value></Tag></Items></Tags>", XML
        return None

    return api_case(
        key, "cloudfront", "cloudfront", handle,
        expected={"aws_cloudfront_anycast_ip_list": [ip_id], "aws_cloudfront_connection_group": [group_id],
                  "aws_cloudfront_key_value_store": [store_id]},
        discovery=[anycast, groups, stores], reads=[*reads, tags],
        flags=["--filter=Type=cloudfront_anycast_ip_list;Name=name;Value=fixture-ips",
               "--filter=Type=aws_cloudfront_connection_group;Name=name;Value=fixture-edge",
               "--filter=Type=cloudfront_key_value_store;Name=comment;Value=Edge configuration"],
    )
