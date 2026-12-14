# SPDX-License-Identifier: Apache-2.0

from aws_api import query_case


def case(key):
    name = "fixture-workers"
    tag = "<tagSet><item><key>Environment</key><value>fixture</value></item></tagSet>"
    group = f"""<item><groupName>{name}</groupName><groupId>pg-0123456789abcdef0</groupId>
      <state>available</state><strategy>partition</strategy><partitionCount>3</partitionCount>{tag}</item>"""

    def respond(action, params):
        if action != "DescribePlacementGroups":
            return None
        if params == {"Filter.1.Name": "tag:Environment", "Filter.1.Value.1": "fixture"}:
            deleting = f"""<item><groupName>fixture-old</groupName><groupId>pg-0123456789abcdef1</groupId>
              <state>deleting</state><strategy>cluster</strategy>{tag}</item>"""
            return f"<placementGroupSet>{group}{deleting}</placementGroupSet>"
        if params == {"GroupName.1": name}:
            return f"<placementGroupSet>{group}</placementGroupSet>"
        return None

    return query_case(
        key, "ec2", "ec2", respond,
        flags=["--filter=Type=placement_group;Name=tags.Environment;Value=fixture"],
        expected={"aws_placement_group": [name]},
        discovery=["DescribePlacementGroups"], reads=["DescribePlacementGroups"],
    )
