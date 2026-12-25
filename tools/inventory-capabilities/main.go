// SPDX-License-Identifier: Apache-2.0

// Command inventory-capabilities probes the catalog and readers in this build.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/providers/aws"
)

type capability struct {
	Linked, Empty, Comparable, Match, Import, Move bool
	DriftFields                                    int
}

func main() {
	linked := aws.InventoryTypes()
	rows := make(map[string]capability)
	for _, kind := range inventory.Kinds() {
		if !strings.HasPrefix(kind, "aws_") {
			continue
		}
		spec, _ := inventory.Lookup(kind)
		canImport, canMove := adoption.ProposalEligibility(kind)
		row := capability{Linked: slices.Contains(linked, kind), Match: spec.StateID != nil, Import: canImport, Move: canMove}
		if err := row.probeComparison(kind, spec); err != nil {
			log.Fatalf("compare %s: %v", kind, err)
		}
		rows[kind] = row
	}
	for _, kind := range linked {
		if _, ok := rows[kind]; !ok {
			log.Fatalf("reader without AWS catalog entry: %s", kind)
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(rows); err != nil {
		log.Fatal(err)
	}
}

// Use the public snapshot decoder and comparator, not provider state IDs or
// reader fixtures. Each mutation must produce exactly one attributable signal.
func (row *capability) probeComparison(kind string, spec inventory.Capability) error {
	region := "us-east-1"
	if spec.Global {
		region = "global"
	}
	snapshot := inventory.Snapshot{
		Version: inventory.Version, Provider: "aws", Account: "123456789012", Region: region,
		Collections: []inventory.Collection{{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{}}},
	}
	empty, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	report, err := comparison.Compare(bytes.NewReader(empty), bytes.NewReader(empty), nil)
	if err != nil {
		return err
	}
	if len(report.Migration) != 1 || report.Migration[0].Type != kind || report.Compared != 0 || len(report.Findings) != 0 {
		return fmt.Errorf("unexpected empty collection review")
	}
	row.Empty = true

	resource := inventory.Resource{ID: "probe", Ownership: "account", Config: make(map[string]string, len(spec.Fields))}
	for _, field := range spec.Fields {
		resource.Config[field] = "before"
	}
	// These types require a resolved VPC even for an otherwise identical pair.
	if kind == "aws_subnet" || kind == "aws_security_group" {
		resource.Links = []inventory.Link{{Relation: "vpc", Type: "aws_vpc", ID: "parent"}}
		snapshot.Collections = append(snapshot.Collections, inventory.Collection{
			Type: "aws_vpc", Status: inventory.Complete, Resources: []inventory.Resource{{ID: "parent", Ownership: "account"}},
		})
		empty, err = json.Marshal(snapshot)
		if err != nil {
			return err
		}
	}
	snapshot.Collections[0].Resources = []inventory.Resource{resource}
	baseline, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	check := func(right []byte, field string, paired int, parity comparison.Parity) error {
		report, err := comparison.Compare(bytes.NewReader(baseline), bytes.NewReader(right), nil)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(report.Migration, func(r comparison.Review) bool { return r.Type == kind })
		if i < 0 || report.Migration[i].Compared != paired || report.Migration[i].Configuration != parity {
			return fmt.Errorf("unexpected pair or field counts for %q", field)
		}
		if field == "" {
			if len(report.Findings) != 0 {
				return fmt.Errorf("identical observations produced findings")
			}
			return nil
		}
		if len(report.Findings) != 1 {
			return fmt.Errorf("expected one drift finding for %q, got %d", field, len(report.Findings))
		}
		f := report.Findings[0]
		if f.Kind != "drift" || f.Type != kind || f.Field != field || f.Left != 1 || f.Right != paired {
			return fmt.Errorf("incorrect drift finding for %q: %+v", field, f)
		}
		return nil
	}
	if err := check(baseline, "", 1, comparison.Parity{Equal: len(spec.Fields)}); err != nil {
		return err
	}
	if err := check(empty, "presence", 0, comparison.Parity{}); err != nil {
		return err
	}
	row.Comparable = true
	for _, field := range spec.Fields {
		resource.Config[field] = "after"
		changed, err := json.Marshal(snapshot)
		resource.Config[field] = "before"
		if err != nil {
			return err
		}
		if err := check(changed, field, 1, comparison.Parity{Equal: len(spec.Fields) - 1, Drift: 1}); err != nil {
			return err
		}
		row.DriftFields++
	}
	return nil
}
