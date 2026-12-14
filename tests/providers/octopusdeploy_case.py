# SPDX-License-Identifier: Apache-2.0


def case(key):
    hostname = "octopus.fixture.test"
    address = f"https://{hostname}"
    api_key = "API-SYNTHETICOCTOPUSQUALIFICATION"
    space = {"Id": "Spaces-1", "Name": "Default", "IsDefault": True}
    collection = f"/api/{space['Id']}/environments"
    environments = [
        {"Id": f"Environments-{i}", "SpaceId": space["Id"], "Name": name, "Slug": name.lower(),
         "Description": f"Fixture {name}", "SortOrder": i, "AllowDynamicInfrastructure": i == 1,
         "UseGuidedFailure": i == 2, "EnvironmentTags": [], "ExtensionSettings": []}
        for i, name in enumerate(("Development", "Staging"), 1)
    ]
    details = {f"{collection}/{env['Id']}": env for env in environments}

    def route(method, host, path, query, headers, body):
        if method != "GET" or host != hostname or headers.get("X-Octopus-ApiKey") != api_key:
            return None
        if path in ("/api", "/api/"):
            return 200, {"Application": "Octopus Deploy", "Version": "2026.4.1", "ApiVersion": "3.0.0",
                         "InstallationId": "00000000-0000-4000-8000-000000000001",
                         "Links": {"Self": "/api", "Spaces": "/api/spaces{/id}",
                                   "Environments": "/api/environments{/id}"}}
        if path == "/api/spaces":
            return 200, {"Items": [space], "TotalResults": 1, "Links": {}}
        if path == "/api/configuration/feature-toggles":
            return 200, {"FeatureToggles": []}
        if path == collection:
            if "skip" not in query:
                return 200, {"Items": environments[:1], "TotalResults": 2,
                             "Links": {"Page.Next": f"{collection}?skip=1"}}
            if query["skip"] == ["1"]:
                return 200, {"Items": environments[1:], "TotalResults": 2, "Links": {}}
        if path in details:
            return 200, details[path]
        return None

    return {
        "args": [key, "--resources=environments"],
        "env": {"OCTOPUS_CLI_SERVER": address, "OCTOPUS_CLI_API_KEY": api_key,
                "OCTOPUS_URL": address, "OCTOPUS_API_KEY": api_key},
        "hosts": [hostname],
        "sensitive": [api_key],
        "expected": {"octopusdeploy_environment": sorted(env["Id"] for env in environments)},
        "discovery": [collection],
        "reads": list(details),
        "route": route,
    }
