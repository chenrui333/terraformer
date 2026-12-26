// SPDX-License-Identifier: Apache-2.0

package comparison

import (
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
)

type invalidMapping struct{ error }

func (invalidMapping) InvalidMapping() {}

type scope struct {
	Account string `json:"account"`
	Region  string `json:"region"`
}

type pair struct {
	LogicalID  string        `json:"logical_id"`
	Type       string        `json:"type"`
	Left       string        `json:"left"`
	Right      string        `json:"right"`
	LeftOwner  string        `json:"left_owner,omitempty"`
	RightOwner string        `json:"right_owner,omitempty"`
	Expected   []expectation `json:"expected,omitempty"`
}

type expectation struct {
	Field string `json:"field"`
	Left  string `json:"left"`
	Right string `json:"right"`
}

type identity struct{ typ, id string }

type mapping struct {
	pairs       map[string][]pair
	left, right map[identity]string
}

var publicLabel = lazyregexp.New(`^[a-z][a-z0-9_-]{0,62}$`)

func readMapping(input io.Reader, l, r inventory.Snapshot) (mapping, error) {
	if input == nil {
		return mapping{}, nil
	}
	var doc struct {
		Left  scope  `json:"left"`
		Right scope  `json:"right"`
		Pairs []pair `json:"pairs"`
	}
	if inventory.Decode(input, &doc) != nil || len(doc.Pairs) == 0 {
		return mapping{}, errors.New("invalid mapping JSON: expected a non-empty pairs list")
	}
	if doc.Left != (scope{l.Account, l.Region}) || doc.Right != (scope{r.Account, r.Region}) {
		return mapping{}, errors.New("mapping scopes do not match left and right snapshots")
	}
	m := mapping{
		pairs: make(map[string][]pair),
		left:  make(map[identity]string, len(doc.Pairs)),
		right: make(map[identity]string, len(doc.Pairs)),
	}
	labels := make(map[string]bool, len(doc.Pairs))
	for _, p := range doc.Pairs {
		a, b := identity{p.Type, p.Left}, identity{p.Type, p.Right}
		spec, ok := inventory.Lookup(p.Type)
		if p.Type == "principal" {
			spec.Global, ok = true, p.LeftOwner == "" && p.RightOwner == ""
		}
		if !ok || spec.Global != (l.Region == "global") {
			return mapping{}, errors.New("unsupported mapping type for snapshot scope")
		}
		if !publicLabel.MatchString(p.LogicalID) || p.Left == "" || p.Right == "" || strings.TrimSpace(p.Left) != p.Left || strings.TrimSpace(p.Right) != p.Right {
			return mapping{}, errors.New("invalid mapping type, logical ID or endpoint")
		}
		if !validOwner(p.LeftOwner, l.Account) || !validOwner(p.RightOwner, r.Account) {
			return mapping{}, errors.New("mapping owner must identify a foreign account")
		}
		if labels[p.LogicalID] || m.left[a] != "" || m.right[b] != "" {
			return mapping{}, errors.New("ambiguous mapping: logical IDs and typed endpoints must be unique per side")
		}
		labels[p.LogicalID] = true
		m.left[a], m.right[b] = p.LogicalID, p.LogicalID
		seen := make(map[string]bool)
		for _, e := range p.Expected {
			if !slices.Contains(spec.Fields, e.Field) || seen[e.Field] || strings.TrimSpace(e.Left) == "" || strings.TrimSpace(e.Right) == "" || e.Left == e.Right {
				return mapping{}, errors.New("expected differences require unique supported fields and distinct non-empty values")
			}
			seen[e.Field] = true
		}
		if p.Type != "principal" {
			m.pairs[p.Type] = append(m.pairs[p.Type], p)
		}
	}
	return m, nil
}

func validOwner(owner, account string) bool {
	return owner == "" || (owner != account && len(owner) == 12 && strings.Trim(owner, "0123456789") == "")
}
