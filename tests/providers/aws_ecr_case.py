# SPDX-License-Identifier: Apache-2.0
"""ECR policies belong to a repository, not the registry or a creation template."""
import json

from aws_api import ACCOUNT, REGION
from aws_json import json_case


def case(key):
    name, empty = "team/worker", "team/empty"
    repos = {n: {"repositoryName": n, "registryId": ACCOUNT,
                 "repositoryArn": f"arn:aws:ecr:{REGION}:{ACCOUNT}:repository/{n}",
                 "repositoryUri": f"{ACCOUNT}.dkr.ecr.{REGION}.amazonaws.com/{n}",
                 "imageTagMutability": "IMMUTABLE", "imageScanningConfiguration": {"scanOnPush": True},
                 "encryptionConfiguration": {"encryptionType": "AES256"}} for n in (name, empty)}
    policy = {"Version": "2012-10-17", "Statement": [{"Sid": "Read", "Effect": "Allow",
              "Principal": {"AWS": f"arn:aws:iam::{ACCOUNT}:role/team/reader"}, "Action": "ecr:BatchGetImage",
              "Condition": {"StringEquals": {"aws:PrincipalTag/team": "${aws:username}"}}}]}
    lifecycle = {"rules": [{"rulePriority": 1, "description": "Expire untagged images", "action": {"type": "expire"},
                 "selection": {"tagStatus": "untagged", "countType": "sinceImagePushed", "countUnit": "days", "countNumber": 7}}]}

    def respond(action, params):
        if action == "DescribeRepositories":
            if not params:
                return {"repositories": [repos[empty]], "nextToken": "more"}
            if params == {"nextToken": "more"}:
                return {"repositories": [repos[name]]}
            for n in repos:
                if params == {"repositoryNames": [n]}:
                    return {"repositories": [repos[n]]}
        if action == "ListTagsForResource" and any(params == {"resourceArn": r["repositoryArn"]} for r in repos.values()):
            return {"tags": [{"Key": "team", "Value": "workers"}]}
        if params not in ({"repositoryName": name}, {"repositoryName": name, "registryId": ACCOUNT}):
            return None
        base = {"repositoryName": name, "registryId": ACCOUNT}
        if action == "GetRepositoryPolicy":
            return {**base, "policyText": json.dumps(policy)}
        if action == "GetLifecyclePolicy":
            return {**base, "lifecyclePolicyText": json.dumps(lifecycle)}
        return None

    def identity(kind, attrs):
        if kind == "aws_ecr_repository":
            if (attrs["name"] != attrs["id"] or attrs["arn"] != repos[attrs["id"]]["repositoryArn"] or
                    attrs["image_tag_mutability"] != "IMMUTABLE" or not attrs["image_scanning_configuration"][0]["scan_on_push"]
                    or attrs["tags"] != {"team": "workers"}):
                raise RuntimeError("wrong repository configuration")
        elif attrs["repository"] != name or json.loads(attrs["policy"]) != (lifecycle if kind == "aws_ecr_lifecycle_policy" else policy):
            raise RuntimeError("wrong ECR policy or parent")
        return attrs["id"]

    fixture = json_case(
        key, "ecr", "AmazonEC2ContainerRegistry_V20150921", respond,
        flags=["--filter=Type=ecr_repository;Name=tags.team;Value=workers", f"--filter=ecr_repository_policy={name}",
               f"--filter=ecr_lifecycle_policy={name}"],
        expected={"aws_ecr_repository": [empty, name], "aws_ecr_repository_policy": [name], "aws_ecr_lifecycle_policy": [name]},
        discovery=["DescribeRepositories", "GetRepositoryPolicy", "GetLifecyclePolicy"],
        reads=["DescribeRepositories", "ListTagsForResource", "GetRepositoryPolicy", "GetLifecyclePolicy"],
    )
    fixture["identity"] = identity
    return fixture
