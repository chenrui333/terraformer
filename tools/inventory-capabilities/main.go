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
	Linked, Comparable, Match, Import, Move bool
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
		ok, err := comparableCollection(kind, spec.Global)
		if err != nil {
			log.Fatalf("compare %s: %v", kind, err)
		}
		row.Comparable = ok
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

// Exercise the real offline comparison path without inventing resource IDs.
// Acceptance of an empty collection does not prove field-level parity.
func comparableCollection(kind string, global bool) (bool, error) {
	region := "us-east-1"
	if global {
		region = "global"
	}
	data, err := json.Marshal(inventory.Snapshot{
		Version: inventory.Version, Provider: "aws", Account: "123456789012", Region: region,
		Collections: []inventory.Collection{{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{}}},
	})
	if err != nil {
		return false, err
	}
	report, err := comparison.Compare(bytes.NewReader(data), bytes.NewReader(data), nil)
	if err != nil {
		return false, err
	}
	if len(report.Findings) != 0 {
		return false, fmt.Errorf("identical complete collections produced %d findings", len(report.Findings))
	}
	return len(report.Migration) == 1 && report.Migration[0].Type == kind, nil
}
