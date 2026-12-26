// SPDX-License-Identifier: Apache-2.0

package comparison

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// Review summarizes one inventory type in the input scopes. Only observations
// count toward parity. No readiness value authorizes a migration.
type Review struct {
	Type            string `json:"type"`
	Service         string `json:"service"`
	Left            string `json:"left_coverage"`
	Right           string `json:"right_coverage"`
	Compared        int    `json:"compared"`
	OwnershipReview int    `json:"ownership_review"`
	Configuration   Parity `json:"configuration"`
	Readiness       string `json:"readiness"`
	unobserved      [sha256.Size]byte
}

// omit combines gaps without regard to order: pairs are visited by label, which
// says nothing about the evidence. No gap repeats within a type.
func (r *Review) omit(left, right, field string) {
	for i, b := range sha256.Sum256(fmt.Appendf(nil, "%q", []string{left, right, field})) {
		r.unobserved[i] ^= b
	}
}

// Unobserved identifies the exact set of fields that a migration comparison
// observed on neither side. It is empty if there are none.
func (r *Review) Unobserved() string {
	if r.Configuration.Unobserved == 0 {
		return ""
	}
	return hex.EncodeToString(r.unobserved[:])
}

// Parity counts fields across paired rows, not resources.
type Parity struct {
	Equal      int `json:"equal"`
	Expected   int `json:"expected"`
	Drift      int `json:"drift"`
	Unknown    int `json:"unknown"`
	Unobserved int `json:"unobserved"`
}

func (r Review) readiness(findings []Finding) string {
	var ambiguous, drift bool
	for _, f := range findings {
		switch f.Kind {
		case "unknown":
			return "incomplete"
		case "ambiguous":
			ambiguous = true
		case "drift":
			drift = true
		}
	}
	switch {
	case ambiguous:
		return "resolve_identity"
	case drift:
		return "review_changes"
	case r.OwnershipReview > 0:
		return "review_ownership"
	case r.Compared == 0:
		return "no_pairs"
	case r.Configuration.Unobserved > 0:
		return "partial_projection"
	default:
		return "observations_aligned"
	}
}
