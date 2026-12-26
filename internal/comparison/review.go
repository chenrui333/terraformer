// SPDX-License-Identifier: Apache-2.0

package comparison

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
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
	unobserved      hash.Hash
}

func (r *Review) omit(left, right, field string) {
	if r.unobserved == nil {
		r.unobserved = sha256.New()
	}
	fmt.Fprintf(r.unobserved, "%q", []string{left, right, field})
}

// Unobserved identifies the exact set of fields that a migration comparison
// observed on neither side. It is empty if there are none.
func (r *Review) Unobserved() string {
	if r.unobserved == nil {
		return ""
	}
	return hex.EncodeToString(r.unobserved.Sum(nil))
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
