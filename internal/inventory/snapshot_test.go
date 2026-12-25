// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"strings"
	"testing"
)

func TestInventoryRejectsAmbiguousScope(t *testing.T) {
	const snapshot = `{"version":1,"provider":"aws","account":"111111111111","region":"us-east-1","collections":[{"type":"aws_vpc","status":"complete","resources":[{"id":"vpc-a","ownership":"account"}]}]}`
	for _, tc := range []struct{ before, after string }{
		{"111111111111", "11111111111a"}, {"us-east-1", "us east"},
		{"us-east-1", "global"}, {"aws_vpc", "aws_iam_role"}, {"aws_vpc", "aws_other"},
		{"vpc-a", " vpc-a"}, {"vpc-a", " "}, {"complete", "denied"},
		{`"id":"vpc-a"`, `"id":"vpc-a","id":"vpc-b"`},
		{`"resources":[`, `"resources":[{"id":"vpc-a","ownership":"external"},`},
	} {
		input := strings.Replace(snapshot, tc.before, tc.after, 1)
		if _, err := Read(strings.NewReader(input)); err == nil {
			t.Errorf("accepted %s replaced with %q", tc.before, tc.after)
		}
	}
}
