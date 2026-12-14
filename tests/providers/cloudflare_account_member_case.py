# SPDX-License-Identifier: Apache-2.0
"""Account member refresh with role IDs and an email seeded from the user."""
from cloudflare_case import ACCOUNT_ID, cloudflare_case, page


def case(key):
    members = f"/client/v4/accounts/{ACCOUNT_ID}/members"
    member = {
        "id": "6" * 32,
        "user": {"id": "7" * 32, "email": "member@example.test", "two_factor_authentication_enabled": True},
        "status": "accepted",
        "roles": [{"id": "8" * 32, "name": "Account Read Only"}],
    }
    detail = f"{members}/{member['id']}"

    def get(path, query):
        if path == members:
            return page(query, 10, member)
        if path == detail and not query:
            return {"result": member}
        return None

    return cloudflare_case(
        key, "account_member", {"cloudflare_account_member": [member["id"]]},
        [members], [detail], get, account=True,
    )
