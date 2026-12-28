# SPDX-License-Identifier: Apache-2.0
"""A database whose partitioned table has an index of its own, and a crawler."""

from aws_api import ACCOUNT, REGION, unchanged_after
from aws_json import json_case


def case(key):
    role = f"arn:aws:iam::{ACCOUNT}:role/fixture-crawler"
    database = {"Name": "fixture_sales", "CatalogId": ACCOUNT, "Description": "Sales ${year}", "LocationUri": "s3://fixture-lake/sales/",
                "Parameters": {"owner": "data"}, "CreateTime": 1700000000,
                "CreateTableDefaultPermissions": [{"Principal": {"DataLakePrincipalIdentifier": "IAM_ALLOWED_PRINCIPALS"}, "Permissions": ["ALL"]}]}
    table = {
        "Name": "orders", "DatabaseName": database["Name"], "CatalogId": ACCOUNT, "TableType": "EXTERNAL_TABLE", "Retention": 0,
        "CreateTime": 1700000000, "UpdateTime": 1700000000, "Parameters": {"classification": "parquet", "EXTERNAL": "TRUE"},
        "PartitionKeys": [{"Name": "day", "Type": "string"}, {"Name": "shop", "Type": "string"}],
        "StorageDescriptor": {
            "Columns": [{"Name": "id", "Type": "bigint"}, {"Name": "total", "Type": "decimal(10,2)", "Comment": "Net"}],
            "Location": "s3://fixture-lake/sales/orders/", "Compressed": False, "NumberOfBuckets": -1, "StoredAsSubDirectories": False,
            "InputFormat": "org.apache.hadoop.hive.ql.io.parquet.MapredParquetInputFormat",
            "OutputFormat": "org.apache.hadoop.hive.ql.io.parquet.MapredParquetOutputFormat",
            "SerdeInfo": {"SerializationLibrary": "org.apache.hadoop.hive.ql.io.parquet.serde.ParquetHiveSerDe",
                          "Parameters": {"serialization.format": "1"}}},
    }
    crawler = {
        "Name": "fixture-nightly", "Role": role, "DatabaseName": database["Name"], "State": "READY", "TablePrefix": "raw_",
        "Targets": {"S3Targets": [{"Path": "s3://fixture-lake/raw/", "Exclusions": ["**.tmp"]}]},
        "Schedule": {"ScheduleExpression": "cron(15 2 * * ? *)", "State": "SCHEDULED"},
        "SchemaChangePolicy": {"UpdateBehavior": "UPDATE_IN_DATABASE", "DeleteBehavior": "LOG"},
        "RecrawlPolicy": {"RecrawlBehavior": "CRAWL_EVERYTHING"}, "LineageConfiguration": {"CrawlerLineageSettings": "DISABLE"},
        "Classifiers": [],
    }

    def index(name, *keys):
        return {"IndexName": name, "Keys": [{"Name": key, "Type": "string"} for key in keys], "IndexStatus": "ACTIVE"}

    indexes = {"PartitionIndexDescriptorList": [index("by_day", "day")]}
    empty = {"GetJobs", "GetTriggers", "GetClassifiers", "GetConnections", "ListWorkflows", "GetSecurityConfigurations", "GetDevEndpoints",
             "GetMLTransforms", "ListRegistries", "ListSchemas", "ListDataQualityRulesets", "GetDataCatalogEncryptionSettings",
             "GetUserDefinedFunctions"}
    absent = 400, {"__type": "EntityNotFoundException", "Message": "Not found"}

    def respond(operation, request):
        if operation in empty:
            return {}
        if operation in ("GetResourcePolicy", "GetTableOptimizer"):
            return absent
        if operation == "GetTags":
            return {"Tags": {"Environment": "fixture"}}
        if operation == "GetCrawlers":
            return {"Crawlers": [crawler]}
        if operation == "GetCrawler" and request == {"Name": crawler["Name"]}:
            return {"Crawler": crawler}
        if operation == "GetDatabases":
            return {"DatabaseList": [database]}
        if operation == "GetDatabase" and request.get("Name") == database["Name"]:
            return {"Database": database}
        if request.get("DatabaseName") != database["Name"]:
            return None
        if operation == "GetTables":
            return {"TableList": [table]}
        if operation == "GetTable" and request.get("Name") == table["Name"]:
            return {"Table": table}
        if operation == "GetPartitionIndexes" and request.get("TableName") == table["Name"]:
            return indexes
        return None

    def identity(kind, attrs):
        if kind == "aws_glue_catalog_table" and (
                [column["name"] for column in attrs["storage_descriptor"][0]["columns"]] != ["id", "total"]
                or [column["name"] for column in attrs["partition_keys"]] != ["day", "shop"]):
            raise RuntimeError("table lost its columns or partition keys")
        if kind == "aws_glue_partition_index" and attrs["partition_index"][0]["keys"] != ["day"]:
            raise RuntimeError("partition index lost its keys")
        return attrs["id"]

    def check_hcl(files):
        text = "\n".join(files.values())
        if text.count("partition_index {") != 1:
            raise RuntimeError("a partition index has two owners")

    prefix = f"{ACCOUNT}:{database['Name']}"
    result = json_case(
        key, "glue", "AWSGlue", respond,
        expected={"aws_glue_catalog_database": [prefix], "aws_glue_catalog_table": [f"{prefix}:orders"],
                  "aws_glue_partition_index": [f"{prefix}:orders:by_day"], "aws_glue_crawler": [crawler["Name"]]},
        discovery=["GetDatabases", "GetTables", "GetCrawlers", "GetPartitionIndexes"],
        reads=["GetDatabase", "GetTable", "GetCrawler", "GetPartitionIndexes"])
    result.update(identity=identity, check_hcl=check_hcl, check_changes=unchanged_after({
        "a partition index is added": (indexes, {"PartitionIndexDescriptorList": [index("by_day", "day"), index("by_shop", "shop")]}),
    }))
    return result
