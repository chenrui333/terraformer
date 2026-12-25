// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestAWSComparisonCoverage(t *testing.T) {
	for _, kind := range inventory.Kinds() {
		if !strings.HasPrefix(kind, "aws_") {
			continue
		}
		t.Run(kind, func(t *testing.T) {
			spec, _ := inventory.Lookup(kind)
			var row capability
			if err := row.probeComparison(kind, spec); err != nil {
				t.Fatal(err)
			}
			if !row.Empty || !row.Comparable || row.DriftFields != len(spec.Fields) {
				t.Fatalf("want empty and nonempty coverage with %d fields, got %+v", len(spec.Fields), row)
			}
		})
	}
}
