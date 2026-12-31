// SPDX-License-Identifier: Apache-2.0

package migration

import "testing"

// A resource that only a context shows can wait for owners, too.
func TestStateWithoutLineageLeavesContextUnsettled(t *testing.T) {
	subnet := &Node{Key: "aws/111111111111/us-east-1/aws_subnet/subnet-1", Type: "aws_subnet"}
	former := Former{Key: subnet.Key, Type: subnet.Type, Reason: "blocked_dependency", Newer: [2]bool{true, true}}
	for _, nameless := range []bool{false, true} {
		s := &Settled{sides: [2]*Report{{}, {}}}
		s.Lost.Nameless[1] = nameless
		want := Solved
		if nameless {
			want = Unsettled
		}
		if got := s.Judge(former, subnet); got != want {
			t.Errorf("state without a lineage %t: %v, want %v", nameless, got, want)
		}
	}
}
