# SPDX-License-Identifier: Apache-2.0
"""Requested certificates of every key type; imported private keys are unreadable."""

from aws_api import ACCOUNT, REGION
from aws_json import json_case


def case(key):
    prefix = f"arn:aws:acm:{REGION}:{ACCOUNT}:certificate/"
    public, private, email, imported, managed, expired = (
        prefix + f"0f3c1a5{digit}-5d1e-4a63-8c43-0b8ed1a4c3d2" for digit in range(6))
    authority = f"arn:aws:acm-pca:{REGION}:{ACCOUNT}:certificate-authority/6d8972f3-1b1c-4c3e-9d6f-0123456789ab"
    key_types = {"RSA_1024", "RSA_2048", "RSA_3072", "RSA_4096", "EC_prime256v1", "EC_secp384r1", "EC_secp521r1"}
    curve = "EC-prime256v1"  # DescribeCertificate spells algorithms with hyphens.
    logging = {"CertificateTransparencyLoggingPreference": "ENABLED", "Export": "DISABLED"}

    def validation(domain, method):
        record = {"Name": f"_a79865eb4cd1a6ab990a45779b4e0b96.{domain}.", "Type": "CNAME",
                  "Value": "_424c7224e9b0146f9a8808af955727d0.acm-validations.aws."}
        return {"DomainName": domain, "ValidationDomain": domain, "ValidationStatus": "SUCCESS", "ValidationMethod": method,
                **({"ResourceRecord": record} if method == "DNS" else {"ValidationEmails": [f"admin@{domain}"]})}

    details = {
        public: {"DomainName": "*.example.test", "SubjectAlternativeNames": ["*.example.test", "example.test"],
                 "Type": "AMAZON_ISSUED", "KeyAlgorithm": curve, "Options": logging,
                 "DomainValidationOptions": [validation("*.example.test", "DNS"), validation("example.test", "DNS")]},
        private: {"DomainName": "db.internal.test", "SubjectAlternativeNames": ["db.internal.test"], "Type": "PRIVATE",
                  "KeyAlgorithm": "RSA-4096", "CertificateAuthorityArn": authority,
                  "Options": {**logging, "CertificateTransparencyLoggingPreference": "DISABLED"}},
        email: {"DomainName": "legacy.example.test", "SubjectAlternativeNames": ["legacy.example.test"],
                "Type": "AMAZON_ISSUED", "KeyAlgorithm": "RSA-2048", "Options": logging,
                "DomainValidationOptions": [validation("legacy.example.test", "EMAIL")]},
    }
    excluded = {
        imported: {"DomainName": "uploaded.example.test", "Type": "IMPORTED", "Status": "ISSUED"},
        managed: {"DomainName": "tenant.example.test", "Type": "AMAZON_ISSUED", "Status": "ISSUED", "ManagedBy": "CLOUDFRONT"},
        expired: {"DomainName": "late.example.test", "Type": "AMAZON_ISSUED", "Status": "VALIDATION_TIMED_OUT"},
    }

    def summary(arn):
        fields = excluded.get(arn) or {**details[arn], "Status": "ISSUED"}
        return {"CertificateArn": arn, **{name: fields[name] for name in ("DomainName", "Type", "Status", "ManagedBy")
                                          if name in fields}}

    def respond(action, request):
        if action == "ListCertificates":
            # ACM lists RSA 1024 and 2048 keys only unless every type is requested.
            if set(request.get("Includes", {}).get("keyTypes", [])) != key_types or len(request["Includes"]) != 1:
                return None
            token = request.get("NextToken")
            if set(request) - {"Includes", "NextToken"} or token not in (None, "certificates-2"):
                return None
            page = [private, email, managed] if token else [imported, expired, public]
            return {"CertificateSummaryList": [summary(arn) for arn in page],
                    **({} if token else {"NextToken": "certificates-2"})}
        arn = request.get("CertificateArn")
        if arn not in details or len(request) != 1:
            return None
        if action == "DescribeCertificate":
            return {"Certificate": {"CertificateArn": arn, "Status": "ISSUED", "NotBefore": 1700000000,
                                    "NotAfter": 4000000000, "RenewalEligibility": "INELIGIBLE", **details[arn]}}
        if action == "ListTagsForCertificate":
            return {"Tags": [{"Key": "Environment", "Value": "fixture"}]}
        return None

    def identity(kind, attrs):
        want = details[attrs["id"]]
        if (attrs["domain_name"] != want["DomainName"] or attrs["tags"] != {"Environment": "fixture"}
                or sorted(attrs["subject_alternative_names"]) != sorted(want["SubjectAlternativeNames"])):
            raise RuntimeError("certificate names or tags lost")
        if (attrs["certificate_authority_arn"] or "") != want.get("CertificateAuthorityArn", ""):
            raise RuntimeError("private authority lost")
        if attrs["private_key"] or attrs["certificate_body"]:
            raise RuntimeError("requested certificate gained key material")
        return attrs["id"]

    result = json_case(key, "acm", "CertificateManager", respond,
                       expected={"aws_acm_certificate": sorted(details)}, discovery=["ListCertificates"],
                       reads=["DescribeCertificate", "ListTagsForCertificate"])
    result["identity"] = identity
    return result
