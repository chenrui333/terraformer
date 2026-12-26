// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"bytes"
	"encoding/json"
	"strconv"
	"testing"
	"time"
)

// Too many claims are counted, never cut to a partial list.
func TestClaimBound(t *testing.T) {
	claims := func(n int) []Claim {
		list := make(claimList)
		for i := range n {
			list.add("state_only", nil, digest(strconv.Itoa(i)), "x")
		}
		return list.sorted()
	}
	review := func(count int) []byte {
		side := func() Report {
			o := &Observation{Account: "111111111111", Region: "us-east-1", Partition: "aws", Completed: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
			o.record([]Claim{}, maxClaims)
			return Report{Version: 1, Reasons: []string{}, Edges: []Edge{}, Changes: []Change{}, Observation: o,
				Coverage: []Coverage{{"aws_vpc", "complete", "complete"}},
				Nodes:    []Node{{Key: "aws/111111111111/us-east-1/aws_vpc/a", Item: 1, Number: 1, Type: "aws_vpc", Ownership: "account", States: []int{}, Reasons: []string{"managed"}}}}
		}
		r, d := side(), side()
		r.Version, r.Destination = 2, &d
		r.flag("state_only", 6)
		r.Observation.Claims = nil
		r.Observation.record(claims(count), maxClaims)
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for count, omitted := range map[int]int{maxClaims: 0, maxClaims + 1: maxClaims + 1} {
		data := review(count)
		r, err := ReadPrevious(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%d claims: %v", count, err)
		}
		if o := r.Report.Observation; o.ClaimsOmitted != omitted || omitted != 0 && o.Claims != nil || omitted == 0 && len(o.Claims) != count {
			t.Errorf("%d claims: kept %d, omitted %d", count, len(o.Claims), o.ClaimsOmitted)
		}
		if len(data) > 32<<20 {
			t.Errorf("%d claims take %d bytes", count, len(data))
		}
	}
}
