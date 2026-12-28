# SPDX-License-Identifier: Apache-2.0

from aws_api import ACCOUNT, REGION, adoptable, query_case


def case(key):
    subnet_group = "fixture-private"
    parameter_group = "fixture-postgres"
    arn = f"arn:aws:rds:{REGION}:{ACCOUNT}"
    subnet_arn = f"{arn}:subgrp:{subnet_group}"
    parameter_arn = f"{arn}:pg:{parameter_group}"
    subnets = "".join(f"""<Subnet><SubnetIdentifier>subnet-0123456789abcdef{i}</SubnetIdentifier>
      <SubnetAvailabilityZone><Name>{REGION}{zone}</Name></SubnetAvailabilityZone>
      <SubnetStatus>Active</SubnetStatus></Subnet>""" for i, zone in enumerate("ab"))
    subnet_xml = f"""<DBSubnetGroups><DBSubnetGroup>
      <DBSubnetGroupName>{subnet_group}</DBSubnetGroupName><DBSubnetGroupArn>{subnet_arn}</DBSubnetGroupArn>
      <DBSubnetGroupDescription>Private subnets</DBSubnetGroupDescription><VpcId>vpc-0123456789abcdef0</VpcId>
      <SubnetGroupStatus>Complete</SubnetGroupStatus><Subnets>{subnets}</Subnets>
      <SupportedNetworkTypes><NetworkType>IPV4</NetworkType></SupportedNetworkTypes>
      </DBSubnetGroup></DBSubnetGroups>"""
    parameter_xml = f"""<DBParameterGroups><DBParameterGroup>
      <DBParameterGroupName>{parameter_group}</DBParameterGroupName><DBParameterGroupArn>{parameter_arn}</DBParameterGroupArn>
      <Description>Fixture logging</Description><DBParameterGroupFamily>postgres16</DBParameterGroupFamily>
      </DBParameterGroup></DBParameterGroups>"""
    cluster_group = "fixture-aurora"
    cluster_arn = f"{arn}:cluster-pg:{cluster_group}"
    cluster_xml = f"""<DBClusterParameterGroups><DBClusterParameterGroup>
      <DBClusterParameterGroupName>{cluster_group}</DBClusterParameterGroupName>
      <DBClusterParameterGroupArn>{cluster_arn}</DBClusterParameterGroupArn>
      <Description>Aurora logging</Description><DBParameterGroupFamily>aurora-postgresql16</DBParameterGroupFamily>
      </DBClusterParameterGroup></DBClusterParameterGroups>"""
    inventory = {
        "DescribeDBClusters": "<DBClusters/>", "DescribeDBClusterSnapshots": "<DBClusterSnapshots/>",
        "DescribeDBInstances": ("<DBInstances><DBInstance><DBInstanceIdentifier>fixture-old</DBInstanceIdentifier>"
                                "<DBInstanceStatus>deleting</DBInstanceStatus></DBInstance></DBInstances>"),
        "DescribeDBSnapshots": "<DBSnapshots/>", "DescribeDBProxies": "<DBProxies/>",
        "DescribeOptionGroups": "<OptionGroupsList/>", "DescribeEventSubscriptions": "<EventSubscriptionsList/>",
        "DescribeGlobalClusters": "<GlobalClusters/>", "DescribeDBClusterEndpoints": "<DBClusterEndpoints/>",
        "DescribeDBClusterParameterGroups": cluster_xml,
        "DescribeDBSubnetGroups": subnet_xml,
        # The first page contains only a provider-managed default group.
        "DescribeDBParameterGroups": """<DBParameterGroups><DBParameterGroup>
          <DBParameterGroupName>default.postgres16</DBParameterGroupName>
          <DBParameterGroupArn>ARN:pg:default.postgres16</DBParameterGroupArn>
          <DBParameterGroupFamily>postgres16</DBParameterGroupFamily></DBParameterGroup></DBParameterGroups>
          <Marker>groups-2</Marker>""".replace("ARN", arn),
    }

    def respond(action, params):
        if not params:
            return inventory.get(action)
        if action == "DescribeDBSubnetGroups" and params == {"DBSubnetGroupName": subnet_group}:
            return subnet_xml
        if action == "DescribeDBParameterGroups" and params in (
            {"Marker": "groups-2"}, {"DBParameterGroupName": parameter_group},
        ):
            return parameter_xml
        if action == "DescribeDBParameters" and params in (
            {"DBParameterGroupName": parameter_group, "Source": "user"}, {"DBParameterGroupName": parameter_group},
        ):
            return """<Parameters><Parameter><ParameterName>log_min_duration_statement</ParameterName>
              <ParameterValue>1000</ParameterValue><Source>user</Source><ApplyType>dynamic</ApplyType>
              <ApplyMethod>immediate</ApplyMethod><IsModifiable>true</IsModifiable></Parameter>
              <Parameter><ParameterName>max_connections</ParameterName><ParameterValue>200</ParameterValue>
              <Source>user</Source><ApplyType>static</ApplyType><ApplyMethod>pending-reboot</ApplyMethod>
              <IsModifiable>true</IsModifiable></Parameter></Parameters>"""
        if action == "DescribeDBClusterParameterGroups" and params == {"DBClusterParameterGroupName": cluster_group}:
            return cluster_xml
        if action == "DescribeDBClusterParameters" and params.get("DBClusterParameterGroupName") == cluster_group:
            if params.get("Source") == "system":
                return "<Parameters/>"
            if params.get("Source") == "user":
                return """<Parameters><Parameter><ParameterName>log_statement</ParameterName>
                  <ParameterValue>ddl</ParameterValue><Source>user</Source><ApplyType>dynamic</ApplyType>
                  <ApplyMethod>immediate</ApplyMethod><IsModifiable>true</IsModifiable></Parameter>
                  <Parameter><ParameterName>rds.logical_replication</ParameterName><ParameterValue>1</ParameterValue>
                  <Source>user</Source><ApplyType>static</ApplyType><ApplyMethod>pending-reboot</ApplyMethod>
                  <IsModifiable>true</IsModifiable></Parameter></Parameters>"""
        if action == "ListTagsForResource" and params.get("ResourceName") in (subnet_arn, parameter_arn, cluster_arn):
            return "<TagList><Tag><Key>Environment</Key><Value>fixture</Value></Tag></TagList>"
        return None

    def identity(kind, attrs):
        if kind != "aws_db_subnet_group":
            wanted = {
                parameter_group: [("log_min_duration_statement", "1000", "immediate"), ("max_connections", "200", "pending-reboot")],
                cluster_group: [("log_statement", "ddl", "immediate"), ("rds.logical_replication", "1", "pending-reboot")],
            }
            if sorted((p["name"], p["value"], p["apply_method"]) for p in attrs["parameter"]) != wanted[attrs["id"]]:
                raise RuntimeError("lost parameter override or reboot semantics")
        return attrs["id"]

    result = query_case(
        key, "rds", "rds", respond,
        expected={"aws_db_subnet_group": [subnet_group], "aws_db_parameter_group": [parameter_group],
                  "aws_rds_cluster_parameter_group": [cluster_group]},
        discovery=["DescribeDBClusters", "DescribeDBInstances", "DescribeDBSubnetGroups", "DescribeDBParameterGroups",
                   "DescribeDBClusterParameterGroups", "DescribeDBClusterEndpoints", "DescribeDBClusterSnapshots",
                   "DescribeDBProxies", "DescribeDBSnapshots", "DescribeOptionGroups", "DescribeEventSubscriptions",
                   "DescribeGlobalClusters"],
        reads=["DescribeDBSubnetGroups", "DescribeDBParameterGroups", "DescribeDBParameters",
               "DescribeDBClusterParameterGroups", "DescribeDBClusterParameters", "ListTagsForResource"],
    )
    result["identity"] = identity
    return adoptable(result, {"aws_db_parameter_group": [parameter_group], "aws_rds_cluster_parameter_group": [cluster_group]},
                     inspect_tags=True)
