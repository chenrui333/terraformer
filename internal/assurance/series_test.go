// SPDX-License-Identifier: Apache-2.0

package assurance

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/chenrui333/terraformer/internal/migration"
)

// Nothing constrains the text of an old file, so only known words may leave it.
func TestSeriesCopiesNoText(t *testing.T) {
	review := func(day int, nodes ...migration.Node) migration.Report {
		r := report(2, []string{"configuration_drift"}, nodes...)
		for _, side := range []*migration.Report{&r, r.Destination} {
			side.Observation = &migration.Observation{Account: "111111111111", Region: "us-east-1", Partition: "aws", Completed: time.Date(2027, 3, day, 0, 0, 0, 0, time.UTC)}
			side.Coverage = []migration.Coverage{{Type: "aws_vpc", Source: "complete", Destination: "complete"}}
		}
		r.Destination.Nodes, r.Destination.Reasons = []migration.Node{node(1, "other", "managed")}, []string{"managed"}
		return r
	}
	old := review(1, node(1, "canary-gone", "configuration_drift", "canary-from-file"), node(2, "canary-kept", "external"))
	now := review(2, node(1, "canary-kept", "configuration_drift"))
	in := Input{Current: now, History: NewSeries(), AsOf: time.Date(2027, 3, 2, 12, 0, 0, 0, time.UTC)}
	previous, err := migration.IndexReview(old)
	if err != nil {
		t.Fatal(err)
	}
	current, err := migration.IndexReview(now)
	if err != nil {
		t.Fatal(err)
	}
	in.Indexed = &current
	if err := errors.Join(in.History.Add(previous, in.Supplied, false), in.Order()); err != nil {
		t.Fatal(err)
	}
	r := Assess(in)
	states := make(map[string]string)
	for _, f := range r.Progress.Findings {
		states[f.Reason+" "+f.State] = f.Type
	}
	if len(states) != 3 || states["configuration_drift resource_gone"] != "aws_vpc" || states["external solved"] != "aws_vpc" || states["configuration_drift new"] != "aws_vpc" {
		t.Errorf("%+v", r.Progress.Findings)
	}
	for _, format := range []string{"json", "markdown", "html"} {
		var out bytes.Buffer
		if err := r.Render(&out, format); err != nil || strings.Contains(out.String(), "canary") || strings.Contains(out.String(), "111111111111") {
			t.Errorf("%s: %v %s", format, err, out.String())
		}
	}
}
