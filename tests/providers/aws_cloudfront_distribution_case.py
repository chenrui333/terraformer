# SPDX-License-Identifier: Apache-2.0
"""A standard CloudFront distribution with a private S3 origin and custom policies."""

from aws_api import ACCOUNT, XML, api_case


def case(key):
    api = "/2020-05-31"
    distributions = f"{api}/distribution"
    controls = f"{api}/origin-access-control"
    tags = f"{api}/tagging"
    dist = "EDIST123EXAMPLE"
    control = "EOAC123EXAMPLE"
    cache = "eca773b8-9d27-44c5-96a0-f72456fe1ade"
    origin = "951f40b0-0bed-4d76-bdff-b2e3986d3cd1"
    response = "a53d1d64-649f-4701-b7f6-c1769b10bce2"
    arn = f"arn:aws:cloudfront::{ACCOUNT}:distribution/{dist}"
    modified = "<LastModifiedTime>2026-01-02T03:04:05Z</LastModifiedTime>"
    methods = "<Quantity>2</Quantity><Items><Method>GET</Method><Method>HEAD</Method></Items>"
    behavior = f"""<TargetOriginId>private-assets</TargetOriginId>
      <ViewerProtocolPolicy>redirect-to-https</ViewerProtocolPolicy><Compress>true</Compress>
      <AllowedMethods>{methods}<CachedMethods>{methods}</CachedMethods></AllowedMethods>
      <CachePolicyId>{cache}</CachePolicyId><OriginRequestPolicyId>{origin}</OriginRequestPolicyId>
      <ResponseHeadersPolicyId>{response}</ResponseHeadersPolicyId><SmoothStreaming>false</SmoothStreaming>"""
    config = f"""<Aliases><Quantity>0</Quantity></Aliases><DefaultRootObject>index.html</DefaultRootObject>
      <Origins><Quantity>1</Quantity><Items><Origin><Id>private-assets</Id>
      <DomainName>fixture-assets.s3.us-west-2.amazonaws.com</DomainName><OriginAccessControlId>{control}</OriginAccessControlId>
      <S3OriginConfig><OriginAccessIdentity/></S3OriginConfig><ConnectionAttempts>3</ConnectionAttempts>
      <ConnectionTimeout>10</ConnectionTimeout></Origin></Items></Origins><OriginGroups><Quantity>0</Quantity></OriginGroups>
      <DefaultCacheBehavior>{behavior}</DefaultCacheBehavior><CacheBehaviors><Quantity>1</Quantity><Items>
      <CacheBehavior><PathPattern>/images/*</PathPattern>{behavior}</CacheBehavior></Items></CacheBehaviors>
      <Comment>Fixture assets</Comment><PriceClass>PriceClass_100</PriceClass><Enabled>true</Enabled>
      <ViewerCertificate><CloudFrontDefaultCertificate>true</CloudFrontDefaultCertificate>
      <MinimumProtocolVersion>TLSv1</MinimumProtocolVersion></ViewerCertificate>
      <Restrictions><GeoRestriction><RestrictionType>none</RestrictionType><Quantity>0</Quantity></GeoRestriction></Restrictions>
      <HttpVersion>http2</HttpVersion><IsIPV6Enabled>true</IsIPV6Enabled><Staging>false</Staging>"""
    summary = f"""<Id>{dist}</Id><ARN>{arn}</ARN><Status>Deployed</Status>{modified}
      <DomainName>d123example.cloudfront.net</DomainName>"""
    signing = """<Name>fixture-assets</Name><Description>Private assets</Description>
      <OriginAccessControlOriginType>s3</OriginAccessControlOriginType>
      <SigningProtocol>sigv4</SigningProtocol><SigningBehavior>always</SigningBehavior>"""
    reads = {
        f"{distributions}/{dist}": f"""<Distribution>{summary}<InProgressInvalidationBatches>0</InProgressInvalidationBatches>
          <DistributionConfig><CallerReference>assets-v1</CallerReference>{config}</DistributionConfig></Distribution>""",
        f"{api}/distributions/{dist}/monitoring-subscription": """<MonitoringSubscription><RealtimeMetricsSubscriptionConfig>
          <RealtimeMetricsSubscriptionStatus>Enabled</RealtimeMetricsSubscriptionStatus>
          </RealtimeMetricsSubscriptionConfig></MonitoringSubscription>""",
        f"{controls}/{control}": f"""<OriginAccessControl><Id>{control}</Id>
          <OriginAccessControlConfig>{signing}</OriginAccessControlConfig></OriginAccessControl>""",
    }
    cookies = "<CookiesConfig><CookieBehavior>none</CookieBehavior></CookiesConfig>"
    headers = "<HeadersConfig><HeaderBehavior>none</HeaderBehavior></HeadersConfig>"
    query_strings = "<QueryStringsConfig><QueryStringBehavior>none</QueryStringBehavior></QueryStringsConfig>"
    policies = {
        "cache-policy": ("CachePolicy", cache, f"""<MinTTL>0</MinTTL><DefaultTTL>300</DefaultTTL><MaxTTL>3600</MaxTTL>
          <ParametersInCacheKeyAndForwardedToOrigin><EnableAcceptEncodingGzip>true</EnableAcceptEncodingGzip>
          <EnableAcceptEncodingBrotli>true</EnableAcceptEncodingBrotli>{cookies}{headers}{query_strings}
          </ParametersInCacheKeyAndForwardedToOrigin>"""),
        "origin-request-policy": ("OriginRequestPolicy", origin, f"""{cookies}{query_strings}
          <HeadersConfig><HeaderBehavior>whitelist</HeaderBehavior><Headers><Quantity>1</Quantity>
          <Items><Name>Origin</Name></Items></Headers></HeadersConfig>"""),
        "response-headers-policy": ("ResponseHeadersPolicy", response, """<SecurityHeadersConfig>
          <ContentTypeOptions><Override>true</Override></ContentTypeOptions>
          <FrameOptions><FrameOption>DENY</FrameOption><Override>true</Override></FrameOptions></SecurityHeadersConfig>"""),
    }
    lists = {}
    for slug, (kind, policy_id, fields) in policies.items():
        path = f"{api}/{slug}"
        policy = (f"<{kind}><Id>{policy_id}</Id>{modified}<{kind}Config><Name>fixture-{slug}</Name>"
                  f"{fields}</{kind}Config></{kind}>")
        reads[f"{path}/{policy_id}"] = policy
        lists[path] = (f"<{kind}List><Quantity>1</Quantity><Items><{kind}Summary><Type>custom</Type>"
                       f"{policy}</{kind}Summary></Items></{kind}List>")

    def handle(method, host, path, query, body):
        if method != "GET" or body:
            return None
        if path == distributions:
            if not query:
                entries = ("<DistributionSummary><Id>TENANT</Id><ConnectionMode>tenant-only</ConnectionMode>"
                           "<Status>Deployed</Status></DistributionSummary><DistributionSummary>"
                           "<Id>PENDING</Id><Status>InProgress</Status></DistributionSummary>")
                cursor = "<Quantity>2</Quantity><IsTruncated>true</IsTruncated><NextMarker>PENDING</NextMarker>"
            elif query == {"Marker": ["PENDING"]}:
                entries = f"<DistributionSummary>{summary}{config}</DistributionSummary>"
                cursor = "<Quantity>1</Quantity><IsTruncated>false</IsTruncated>"
            else:
                return None
            return 200, f"<DistributionList><Items>{entries}</Items>{cursor}</DistributionList>", XML
        if path == controls and not query:
            return 200, (f"<OriginAccessControlList><Items><OriginAccessControlSummary><Id>{control}</Id>{signing}"
                         "</OriginAccessControlSummary></Items><Quantity>1</Quantity>"
                         "<IsTruncated>false</IsTruncated></OriginAccessControlList>"), XML
        if path in lists and query == {"Type": ["custom"]}:
            return 200, lists[path], XML
        if path in reads and not query:
            return 200, reads[path], {**XML, "ETag": "fixture-version"}
        if path == tags and query == {"Resource": [arn]}:
            return 200, "<Tags><Items><Tag><Key>Environment</Key><Value>fixture</Value></Tag></Items></Tags>", XML
        return None

    def identity(kind, attrs):
        if kind == "aws_cloudfront_distribution":
            if attrs["origin"][0]["origin_access_control_id"] != control or attrs["tags"] != {"Environment": "fixture"}:
                raise RuntimeError("distribution lost signed origin or tags")
            for field in ("default_cache_behavior", "ordered_cache_behavior"):
                item = attrs[field][0]
                if (item["cache_policy_id"], item["origin_request_policy_id"], item["response_headers_policy_id"]) != (cache, origin, response):
                    raise RuntimeError(f"{field} lost custom policy references")
        return attrs["id"]

    result = api_case(
        key, "cloudfront", "cloudfront", handle,
        expected={"aws_cloudfront_distribution": [dist], "aws_cloudfront_monitoring_subscription": [dist],
                  "aws_cloudfront_origin_access_control": [control], "aws_cloudfront_cache_policy": [cache],
                  "aws_cloudfront_origin_request_policy": [origin], "aws_cloudfront_response_headers_policy": [response]},
        discovery=[distributions, controls, *lists], reads=[*reads, tags],
        flags=["--filter=Type=cloudfront_distribution;Name=enabled;Value=true",
               "--filter=Type=cloudfront_monitoring_subscription;Name=monitoring_subscription.0.realtime_metrics_subscription_config.0.realtime_metrics_subscription_status;Value=Enabled",
               f"--filter=cloudfront_origin_access_control={control}",
               *(f"--filter=cloudfront_{slug.replace('-', '_')}={entry[1]}" for slug, entry in policies.items())],
    )
    result["identity"] = identity
    return result
