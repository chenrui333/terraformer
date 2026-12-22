# SPDX-License-Identifier: Apache-2.0
"""SAML providers and service-linked roles without the rest of the IAM inventory."""

import json
from urllib.parse import quote

from aws_api import ACCOUNT, query_case


def case(key):
    saml = f"arn:aws:iam::{ACCOUNT}:saml-provider/fixture-idp"
    # IAM accepts metadata of at least 1,000 characters.
    metadata = f"""<?xml version="1.0" encoding="UTF-8"?>
<md:EntityDescriptor xmlns:md="urn:oasis:names:tc:SAML:2.0:metadata" entityID="https://id.example.test/saml">
  <md:IDPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol">
    <md:KeyDescriptor use="signing"><ds:KeyInfo xmlns:ds="http://www.w3.org/2000/09/xmldsig#"><ds:X509Data>
      <ds:X509Certificate>{"MIIDfixture" * 90}</ds:X509Certificate></ds:X509Data></ds:KeyInfo></md:KeyDescriptor>
    <md:SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST" Location="https://id.example.test/sso"/>
  </md:IDPSSODescriptor>
</md:EntityDescriptor>"""
    encoded = metadata.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")
    roles = {}
    for service, name in (("eks.amazonaws.com", "AWSServiceRoleForAmazonEKS"),
                          ("autoscaling.amazonaws.com", "AWSServiceRoleForAutoScaling_fixture")):
        trust = quote(json.dumps({"Version": "2012-10-17", "Statement": [{
            "Effect": "Allow", "Principal": {"Service": service}, "Action": "sts:AssumeRole"}]}))
        roles[name] = (service, f"""<Path>/aws-service-role/{service}/</Path><RoleName>{name}</RoleName>
          <RoleId>AROAFIXTUREEXAMPLE00{len(roles)}</RoleId><Description>Fixture service role</Description>
          <Arn>arn:aws:iam::{ACCOUNT}:role/aws-service-role/{service}/{name}</Arn><CreateDate>2024-01-01T00:00:00Z</CreateDate>
          <AssumeRolePolicyDocument>{trust}</AssumeRolePolicyDocument><MaxSessionDuration>3600</MaxSessionDuration>""")
    names = list(roles)
    tags = "<Tags><member><Key>Environment</Key><Value>fixture</Value></member></Tags>"

    def respond(action, params):
        if action == "ListSAMLProviders" and not params:
            return f"<SAMLProviderList><member><Arn>{saml}</Arn></member></SAMLProviderList>"
        if action == "GetSAMLProvider" and params == {"SAMLProviderArn": saml}:
            return (f"<SAMLMetadataDocument>{encoded}</SAMLMetadataDocument><CreateDate>2024-01-01T00:00:00Z</CreateDate>"
                    f"<ValidUntil>2034-01-01T00:00:00Z</ValidUntil>{tags}")
        path = {"PathPrefix": "/aws-service-role/"}
        if action == "ListRoles" and params in (path, {**path, "Marker": "roles-2"}):
            last = "Marker" in params
            cursor = "<IsTruncated>false</IsTruncated>" if last else "<IsTruncated>true</IsTruncated><Marker>roles-2</Marker>"
            return f"<Roles><member>{roles[names[last]][1]}</member></Roles>{cursor}"
        if action == "GetRole" and params == {"RoleName": params.get("RoleName")} and params["RoleName"] in roles:
            return f"<Role>{roles[params['RoleName']][1]}{tags}</Role>"
        return None

    def identity(kind, attrs):
        if attrs["tags"] != {"Environment": "fixture"}:
            raise RuntimeError(f"{kind} lost its tags")
        if kind == "aws_iam_saml_provider":
            if attrs["saml_metadata_document"] != metadata or attrs["name"] != "fixture-idp":
                raise RuntimeError("SAML metadata lost")
        else:
            suffix = "fixture" if attrs["name"].endswith("_fixture") else ""
            if attrs["aws_service_name"] != roles[attrs["name"]][0] or (attrs["custom_suffix"] or "") != suffix:
                raise RuntimeError("service-linked role ownership lost")
        return attrs["id"]

    result = query_case(
        key, "iam", "iam", respond,
        flags=["--filter=Type=iam_saml_provider;Name=name;Value=fixture-idp",
               f"--filter=Type=iam_service_linked_role;Name=name;Value={':'.join(names)}"],
        expected={"aws_iam_saml_provider": [saml], "aws_iam_service_linked_role": sorted(
            f"arn:aws:iam::{ACCOUNT}:role/aws-service-role/{service}/{name}" for name, (service, _) in roles.items())},
        discovery=["ListSAMLProviders", "ListRoles"], reads=["GetSAMLProvider", "GetRole"],
    )
    result["identity"] = identity
    result["deny_individually"] = result["discovery"]
    return result
