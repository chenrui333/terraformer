# SPDX-License-Identifier: Apache-2.0

from aws_documents import document_case


def case(key):
    return document_case(key, "neptune", "neptune1.3", instance_groups=True)
