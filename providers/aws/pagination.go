// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
)

func awsHasMorePages(nextToken *string) bool {
	return aws.ToString(nextToken) != ""
}

// Track tokens per scan. The SDK's StopOnDuplicateToken silently accepts a
// partial result and does not catch cycles longer than one page.
type awsPageTokens map[string]struct{}

func (seen awsPageTokens) check(operation string, next *string, truncated bool) error {
	if !awsHasMorePages(next) {
		if truncated {
			return fmt.Errorf("%s: truncated page without a continuation token", operation)
		}
		return nil
	}
	if _, ok := seen[*next]; ok {
		return fmt.Errorf("%s: repeated continuation token", operation)
	}
	seen[*next] = struct{}{}
	return nil
}
