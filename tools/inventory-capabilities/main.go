// SPDX-License-Identifier: Apache-2.0

// Command inventory-capabilities probes the catalog and readers in this build.
package main

import (
	"encoding/json"
	"log"
	"os"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/providers/aws"
)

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
