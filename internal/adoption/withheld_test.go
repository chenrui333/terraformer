// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

var updateDocs = flag.Bool("update", false, "write the table of withheld proposals to docs/adoption.md")

const (
	withheldDocs  = "../../docs/adoption.md"
	withheldBegin = "<!-- withheld proposals: generated from internal/adoption/withheld.json -->\n"
	withheldEnd   = "<!-- end of withheld proposals -->\n"
)

type withheldProposals struct {
	Reasons map[string]string `json:"reasons"`
	Types   map[string]struct {
		Import []string `json:"import"`
		Move   []string `json:"move"`
	} `json:"types"`
}

// withheld.json explains each proposal that the code does not make. The code
// decides; this test keeps the file and the documentation in step with it.
func TestWithheldProposals(t *testing.T) {
	data, err := os.ReadFile("withheld.json")
	if err != nil {
		t.Fatal(err)
	}
	var withheld withheldProposals
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&withheld); err != nil {
		t.Fatal(err)
	}
	used := make(map[string]bool)
	for _, kind := range inventory.Kinds() {
		if !strings.HasPrefix(kind, "aws_") {
			continue
		}
		canImport, canMove := ProposalEligibility(kind)
		row, listed := withheld.Types[kind]
		delete(withheld.Types, kind)
		if listed == (canImport && canMove) || canImport != (len(row.Import) == 0) || canMove != (len(row.Move) == 0) {
			t.Errorf("%s: import %t and move %t do not match %+v", kind, canImport, canMove, row)
		}
		for _, codes := range [][]string{row.Import, row.Move} {
			if !slices.IsSorted(codes) || len(slices.Compact(slices.Clone(codes))) != len(codes) {
				t.Errorf("%s: list each reason once, in order: %v", kind, codes)
			}
			for _, code := range codes {
				used[code] = true
				if withheld.Reasons[code] == "" {
					t.Errorf("%s: unknown reason %q", kind, code)
				}
			}
		}
		// AWS Config records these late or not at all.
		recorded := kind == "aws_lambda_function" || kind == "aws_msk_cluster" || kind == "aws_msk_serverless_cluster"
		if !canImport && slices.Contains(row.Import, "partial_discovery") != (positiveMatchOnly(kind) || recorded) {
			t.Errorf("%s: partial discovery does not match the reader", kind)
		}
	}
	for kind := range withheld.Types {
		t.Errorf("%s is not an inventory type", kind)
	}
	for code := range withheld.Reasons {
		if !used[code] {
			t.Errorf("no proposal is withheld because of %s", code)
		}
	}
	if err := json.Unmarshal(data, &withheld); err != nil {
		t.Fatal(err)
	}
	docs, err := os.ReadFile(withheldDocs)
	if err != nil {
		t.Fatal(err)
	}
	before, rest, begun := strings.Cut(string(docs), withheldBegin)
	table, after, ended := strings.Cut(rest, withheldEnd)
	if !begun || !ended {
		t.Fatal("docs/adoption.md has no place for the withheld proposals")
	}
	want := withheld.markdown() + tagEvidence(t)
	if *updateDocs {
		if err := os.WriteFile(withheldDocs, []byte(before+withheldBegin+want+withheldEnd+after), 0o600); err != nil { //nolint:gosec // a constant path
			t.Fatal(err)
		}
	} else if table != want {
		t.Fatal("docs/adoption.md is stale; run go test ./internal/adoption -run TestWithheldProposals -update")
	}
}

// tag_evidence.json records why no manager's tag is evidence for a type: the
// CloudFormation type whose schema has cloudFormationSystemTags true, and the
// ACK resource that writes its default tags. Both were read on 2026-12-27.
func tagEvidence(t *testing.T) string {
	data, err := os.ReadFile("tag_evidence.json")
	if err != nil {
		t.Fatal(err)
	}
	var types map[string]struct{ CloudFormation, ACK string }
	if err := json.Unmarshal(data, &types); err != nil {
		t.Fatal(err)
	}
	for _, kind := range inventory.Kinds() {
		if vettedType(kind) != strings.HasPrefix(types[kind].CloudFormation, "AWS::") {
			t.Errorf("%s: record that CloudFormation tags exactly the types whose tags are evidence", kind)
		}
	}
	var out strings.Builder
	out.WriteString("| Type vetted by tags | CloudFormation type with system tags | ACK resource with default tags |\n| --- | --- | --- |\n")
	for _, kind := range slices.Sorted(maps.Keys(types)) {
		ack := "none"
		if types[kind].ACK != "" {
			ack = "`" + types[kind].ACK + "`"
		}
		fmt.Fprintf(&out, "| `%s` | `%s` | %s |\n", kind, types[kind].CloudFormation, ack)
	}
	out.WriteString("\n")
	return out.String()
}

func (w withheldProposals) markdown() string {
	imports, moves := make(map[string]int), make(map[string]int)
	var rows strings.Builder
	for _, kind := range slices.Sorted(maps.Keys(w.Types)) {
		row := w.Types[kind]
		cell := func(codes []string, counts map[string]int) string {
			if len(codes) == 0 {
				return "proposed"
			}
			for _, code := range codes {
				counts[code]++
			}
			return "`" + strings.Join(codes, "`, `") + "`"
		}
		fmt.Fprintf(&rows, "| `%s` | %s | %s |\n", kind, cell(row.Import, imports), cell(row.Move, moves))
	}
	var out strings.Builder
	out.WriteString("\n| Reason | Meaning | Imports | Moves |\n| --- | --- | ---: | ---: |\n")
	for _, code := range slices.Sorted(maps.Keys(w.Reasons)) {
		fmt.Fprintf(&out, "| `%s` | %s | %d | %d |\n", code, w.Reasons[code], imports[code], moves[code])
	}
	out.WriteString("\n| Type | Import | Move |\n| --- | --- | --- |\n" + rows.String() + "\n")
	return out.String()
}
