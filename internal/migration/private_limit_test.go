// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func privateJSON(t *testing.T, code int) string {
	t.Helper()
	side := func() Report {
		r := Report{
			Version: 1, ExitCode: code, Reasons: []string{}, Edges: []Edge{}, Changes: []Change{},
			Observation: &Observation{Account: "111111111111", Region: "us-east-1", Partition: "aws"},
			Coverage:    []Coverage{{"aws_vpc", "complete", "complete"}},
			Nodes:       []Node{{Key: "aws/111111111111/us-east-1/aws_vpc/canary", Item: 1, Number: 1, Type: "aws_vpc", Ownership: "account", States: []int{}, Reasons: []string{"managed"}}},
		}
		if code != 0 {
			r.Reasons = []string{"source_review_required"}
		}
		return r
	}
	r, d := side(), side()
	r.Version, r.Destination = 2, &d
	var b strings.Builder
	if err := r.Render(&b, "json"); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestPrivateReviewLimit(t *testing.T) {
	data := privateJSON(t, 0)
	limit := int64(len(data) + 1)
	for _, suffix := range []string{"", " ", "  ", " x"} {
		var r Report
		_, err := decodeReview(strings.NewReader(data+suffix), &r, limit, nodeDecoder)
		if len(suffix) <= 1 {
			if err != nil || r.Destination == nil || r.Nodes[0].Key == "" {
				t.Fatalf("in-limit review: %v", err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Errorf("extra byte %q: %v", suffix, err)
		}
	}
	var r Report
	if _, err := decodeReview(strings.NewReader(data), &r, limit/2, nodeDecoder); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("limit inside JSON: %v", err)
	}
}

func TestPrivateReviewErrors(t *testing.T) {
	data := privateJSON(t, 0)
	for _, tc := range []struct{ input, want string }{
		{"", "truncated"},
		{data[:len(data)-2], "truncated"},
		{data + "canary", "invalid JSON"},
		{privateJSON(t, 4), "--show-identities"},
		{strings.Replace(data, `"partition":"aws"`, `"partition":""`, 1), "partition"},
		{strings.Replace(data, `"blocked":false`, `"blocked":true`, 1), "inconsistent"},
	} {
		_, err := ReadPrevious(strings.NewReader(tc.input))
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "canary") || strings.Contains(err.Error(), "--snapshot-version") {
			t.Errorf("want %q, got %v", tc.want, err)
		}
	}
	for _, prefix := range []string{"", data[:len(data)/2], data} {
		reader := io.MultiReader(strings.NewReader(prefix), iotest.ErrReader(errors.New("canary: device error")))
		if _, err := ReadPrevious(reader); err == nil || !strings.Contains(err.Error(), "cannot read") || strings.Contains(err.Error(), "canary") {
			t.Errorf("reader failure after %d bytes: %v", len(prefix), err)
		}
	}
	for _, code := range []int{0, 2, 3, 5, 6} {
		r, err := ReadPrevious(strings.NewReader(privateJSON(t, code)))
		if err != nil || r.Report.ExitCode != code || r.Report.Destination.ExitCode != code {
			t.Errorf("outcome %d: %v", code, err)
		}
	}
}
