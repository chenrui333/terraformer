# SPDX-License-Identifier: Apache-2.0
"""The password policy of an account."""

from aws_api import query_case
from aws_xml import xml


def case(key):
    policy = {"MinimumPasswordLength": 14, "RequireSymbols": True, "RequireNumbers": True, "RequireUppercaseCharacters": True,
              "RequireLowercaseCharacters": False, "AllowUsersToChangePassword": True, "ExpirePasswords": True, "MaxPasswordAge": 90,
              "PasswordReusePrevention": 24, "HardExpiry": False}

    def respond(action, params):
        return xml(PasswordPolicy=policy) if action == "GetAccountPasswordPolicy" and not params else None

    def identity(kind, attrs):
        if (attrs["minimum_password_length"], attrs["max_password_age"], attrs["password_reuse_prevention"], attrs["require_lowercase_characters"]) != (14, 90, 24, False):
            raise RuntimeError("password policy lost a requirement")
        return attrs["id"]

    result = query_case(
        key, "iam", "iam", respond, flags=["--filter=Type=iam_account_password_policy;Name=minimum_password_length;Value=14"],
        expected={"aws_iam_account_password_policy": ["iam-account-password-policy"]},
        discovery=["GetAccountPasswordPolicy"], reads=["GetAccountPasswordPolicy"])
    result["identity"] = identity
    return result
