# SPDX-License-Identifier: Apache-2.0

from aws_documents import document_case


def case(key):
    return document_case(key, "docdb", "docdb5.0", instance_groups=False)
