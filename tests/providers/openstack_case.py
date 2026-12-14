# SPDX-License-Identifier: Apache-2.0

import json


def case(key):
    identity = "keystone.fixture.test"
    storage = "cinder.fixture.test"
    region = "RegionOne"
    project = "77000000000040008000000000000001"
    username = "inventory"
    password = "synthetic-keystone-qualification-password"
    token = "synthetic-keystone-subject-token"
    endpoint = f"https://{storage}/v3/{project}"
    collection = f"/v3/{project}/volumes"
    discovery = f"{collection}/detail"
    volumes = [
        {"id": f"80000000-0000-4000-8000-00000000000{i}", "name": name, "status": "available",
         "size": 10 * i, "availability_zone": "nova", "volume_type": "standard", "attachments": [],
         "metadata": {"purpose": name}}
        for i, name in enumerate(("archive", "scratch"), 1)
    ]
    details = {f"{collection}/{v['id']}": v for v in volumes}
    marker = volumes[0]["id"]

    def route(method, host, path, query, headers, body):
        if host == identity and method == "POST" and path == "/v3/auth/tokens":
            auth = json.loads(body)["auth"]
            user = auth["identity"]["password"]["user"]
            if (user.get("name") != username or user.get("password") != password
                    or auth["scope"]["project"].get("id") != project):
                return None
            catalog = [{"type": "volumev3", "name": "cinderv3", "endpoints": [
                {"interface": "public", "region": region, "region_id": region, "url": endpoint}]}]
            return 201, {"token": {"expires_at": "2099-01-01T00:00:00Z", "project": {"id": project},
                                   "catalog": catalog}}, {"X-Subject-Token": token}
        if host != storage or method != "GET" or headers.get("X-Auth-Token") != token:
            return None
        if path == discovery:
            if "marker" not in query:
                link = {"rel": "next", "href": f"https://{storage}{discovery}?marker={marker}"}
                return 200, {"volumes": volumes[:1], "volumes_links": [link]}
            if query["marker"] == [marker]:
                return 200, {"volumes": volumes[1:], "volumes_links": []}
        if path in details:
            return 200, {"volume": details[path]}
        return None

    return {
        "args": [key, "--resources=blockstorage", f"--regions={region}"],
        "env": {"OS_AUTH_URL": f"https://{identity}/v3", "OS_USERNAME": username, "OS_PASSWORD": password,
                "OS_PROJECT_ID": project, "OS_DOMAIN_ID": "default", "OS_IDENTITY_API_VERSION": "3"},
        "hosts": [identity, storage],
        "sensitive": [password, token],
        "expected": {"openstack_blockstorage_volume_v3": sorted(v["id"] for v in volumes)},
        "discovery": [discovery],
        "reads": list(details),
        "route": route,
    }
