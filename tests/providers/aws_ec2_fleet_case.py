# SPDX-License-Identifier: Apache-2.0
"""A Spot fleet and an On-Demand fleet, without fleets that the provider would replace."""

from aws_api import query_case
from aws_xml import items, xml


def case(key):
    spot, steady, optimized, pinned, deleted = (f"fleet-11111111-2222-3333-4444-55555555555{digit}" for digit in range(5))
    template = {"LaunchTemplateId": "lt-0123456789abcdef0", "Version": "3"}

    def override(kind, zone, **extra):
        return {"instanceType": kind, "subnetId": f"subnet-0123456789abcdef{zone}", **extra}

    def fleet(identity, overrides, spot_options, capacity, state="active", **extra):
        # EC2 writes the first letter of each element in lower case.
        return {"fleetId": identity, "fleetState": state, "activityStatus": "fulfilled", "type": "maintain",
                "excessCapacityTerminationPolicy": "termination", "fulfilledCapacity": 4, "fulfilledOnDemandCapacity": 0,
                "terminateInstancesWithExpiration": False, "replaceUnhealthyInstances": True,
                "launchTemplateConfigs": items("item", {
                    "launchTemplateSpecification": {name[0].lower() + name[1:]: value for name, value in template.items()},
                    "overrides": items("item", *overrides)}),
                "targetCapacitySpecification": capacity, "spotOptions": spot_options,
                "onDemandOptions": {"allocationStrategy": "lowestPrice"},
                "validFrom": "1970-01-01T00:00:00Z", "validUntil": "1970-01-01T00:00:00Z",
                "tagSet": items("item", {"key": "Environment", "value": "fixture"}), **extra}

    pools = {"allocationStrategy": "lowestPrice", "instanceInterruptionBehavior": "terminate", "instancePoolsToUseCount": 2}
    spare = {"totalTargetCapacity": 4, "onDemandTargetCapacity": 0, "spotTargetCapacity": 4, "defaultTargetCapacityType": "spot"}
    owned = {
        spot: fleet(spot, [override("m6i.large", 0, weightedCapacity=1.0), override("m6a.large", 1, weightedCapacity=2.0)], pools, spare),
        steady: fleet(steady, [override("c7g.large", 0)], {**pools, "allocationStrategy": "diversified", "instancePoolsToUseCount": None},
                      {"totalTargetCapacity": 2, "onDemandTargetCapacity": 2, "spotTargetCapacity": 0, "defaultTargetCapacityType": "on-demand"},
                      state="modifying"),
    }
    skipped = [
        fleet(optimized, [override("m6i.large", 0)], {"allocationStrategy": "price-capacity-optimized"}, spare),
        fleet(pinned, [override("m6i.large", 0, imageId="ami-0123456789abcdef0")], pools, spare),
        fleet(deleted, [override("m6i.large", 0)], pools, spare, state="deleted_running"),
    ]

    def respond(action, params):
        if action != "DescribeFleets":
            return None
        if not params:
            return xml(fleetSet=items("item", *skipped), nextToken="fleets-2")
        if params == {"NextToken": "fleets-2"}:
            return xml(fleetSet=items("item", *owned.values()))
        if set(params) == {"FleetId.1"} and params["FleetId.1"] in owned:
            return xml(fleetSet=items("item", owned[params["FleetId.1"]]))
        return None

    def identity(kind, attrs):
        config = attrs["launch_template_config"][0]
        template_spec = config["launch_template_specification"][0]
        if (template_spec["launch_template_id"], template_spec["version"]) != (template["LaunchTemplateId"], template["Version"]):
            raise RuntimeError("fleet lost its launch template")
        kinds = [entry["instance_type"] for entry in config["override"]]
        if kinds != {spot: ["m6i.large", "m6a.large"], steady: ["c7g.large"]}[attrs["id"]]:
            raise RuntimeError("fleet lost its instance types")
        if attrs["target_capacity_specification"][0]["total_target_capacity"] != {spot: 4, steady: 2}[attrs["id"]]:
            raise RuntimeError("fleet lost its target capacity")
        return attrs["id"]

    def check_hcl(files):
        text = "\n".join(files.values())
        # Current capacity is optional and computed, but it is not a setting.
        if "fulfilled_capacity" in text or "fleet_state" in text:
            raise RuntimeError("configured the current state of a fleet")

    result = query_case(key, "ec2", "ec2", respond, expected={"aws_ec2_fleet": [spot, steady]},
                        flags=["--filter=Type=ec2_fleet;Name=tags.Environment;Value=fixture"],
                        discovery=["DescribeFleets"], reads=["DescribeFleets"])
    result.update(identity=identity, check_hcl=check_hcl, imports={("aws_ec2_fleet", spot): spot, ("aws_ec2_fleet", steady): steady},
                  outcome={("unsupported", "aws_ec2_fleet"): 2, ("deleted", "aws_ec2_fleet"): 1})
    return result
