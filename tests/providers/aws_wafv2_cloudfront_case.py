# SPDX-License-Identifier: Apache-2.0

from aws_wafv2 import waf_case


def case(key):
    return waf_case(key, "CLOUDFRONT")
