// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"cmp"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
)

// Capability describes the public projection, not the raw API response.
// StateID recognizes inventory keys comparable to state, including keys
// projected from multiple state fields. Nil means no safe projection.
// ImportByID additionally requires that the inventory key works for import, or
// that adoption derives the import ID from it alone.
type Capability struct {
	Service string
	Global  bool
	Fields  []string
	// The fields as one constant. Lists are filled by code, in every binary.
	fields     string
	StateID    *lazyregexp.Regexp
	ImportByID bool
	// Partial means that a complete scan proves what exists, but not that an
	// unobserved object is gone: the service hides some objects, or the scan
	// rests on a count that the service reports.
	Partial bool
}

var catalog = map[string]Capability{}

// Register declares one type at package initialization. Loading snapshots
// never needs to initialize an SDK client or register a Terraform plugin.
func Register(kind string, spec Capability) {
	if kind == "" || spec.Service == "" || spec.ImportByID && spec.StateID == nil {
		panic("invalid inventory capability: " + kind)
	}
	if _, ok := catalog[kind]; ok {
		panic("duplicate inventory capability: " + kind)
	}
	if spec.fields != "" {
		spec.Fields = strings.Fields(spec.fields)
	}
	catalog[kind] = spec
}

// Lookup returns the immutable descriptor for an inventory type.
func Lookup(kind string) (Capability, bool) { spec, ok := catalog[kind]; return spec, ok }

// Kinds returns stable type names for consumers such as command help.
func Kinds() []string {
	kinds := make([]string, 0, len(catalog))
	for k := range catalog {
		kinds = append(kinds, k)
	}
	slices.Sort(kinds)
	return kinds
}

// Link points from an observation to its dependency. Omitted scope fields
// inherit the source scope. A global target must specify region "global".
// A relationship is not evidence that the source manages the destination.
type Link struct {
	Relation string `json:"relation"`
	Type     string `json:"type"`
	ID       string `json:"id"`
	Account  string `json:"account,omitempty"`
	Region   string `json:"region,omitempty"`
	Inferred bool   `json:"inferred,omitempty"`
}

func compareLink(a, b Link) int {
	if c := cmp.Or(cmp.Compare(a.Relation, b.Relation), cmp.Compare(a.Type, b.Type), cmp.Compare(a.Account, b.Account), cmp.Compare(a.Region, b.Region), cmp.Compare(a.ID, b.ID)); c != 0 {
		return c
	}
	if a.Inferred == b.Inferred {
		return 0
	}
	if a.Inferred {
		return 1
	}
	return -1
}
