// SPDX-License-Identifier: Apache-2.0

// Package inventory models read-only observations, never provider state.
package inventory

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"slices"
)

const (
	Version     = 1
	Complete    = "complete"
	Denied      = "denied"
	Unavailable = "unavailable"
	Incomplete  = "incomplete"
)

// A snapshot covers exactly one independently verified account and region.
type Snapshot struct {
	Version     int          `json:"version"`
	Provider    string       `json:"provider"`
	Account     string       `json:"account"`
	Region      string       `json:"region"`
	Collections []Collection `json:"collections"`
}

// Complete with zero resources establishes absence for this scope only.
type Collection struct {
	Type       string     `json:"type"`
	Status     string     `json:"status"`
	Permission string     `json:"permission,omitempty"`
	Resources  []Resource `json:"resources"`
}

// ID is a canonical remote identifier, not a proposed Terraform address.
// Config contains only type-specific public comparison fields.
type Resource struct {
	ID           string            `json:"id"`
	Name         string            `json:"name,omitempty"`
	Ownership    string            `json:"ownership"`
	Evidence     []string          `json:"evidence,omitempty"`
	Config       map[string]string `json:"config,omitempty"`
	Dependencies []string          `json:"dependencies,omitempty"`
}

func (s *Snapshot) Normalize() error {
	if s.Version != Version || s.Provider == "" || s.Account == "" || s.Region == "" || len(s.Collections) == 0 {
		return errors.New("invalid inventory version or scope")
	}
	slices.SortFunc(s.Collections, func(a, b Collection) int { return cmp.Compare(a.Type, b.Type) })
	for i := range s.Collections {
		c := &s.Collections[i]
		if c.Type == "" || i > 0 && s.Collections[i-1].Type == c.Type {
			return errors.New("missing or duplicate inventory type")
		}
		switch c.Status {
		case Complete, Denied, Unavailable, Incomplete:
		default:
			return errors.New("unknown discovery status")
		}
		if c.Resources == nil {
			return errors.New("missing inventory resource list")
		}
		slices.SortFunc(c.Resources, func(a, b Resource) int { return cmp.Compare(a.ID, b.ID) })
		for j := range c.Resources {
			r := &c.Resources[j]
			if r.ID == "" || j > 0 && c.Resources[j-1].ID == r.ID {
				return errors.New("missing or duplicate resource identity")
			}
			switch r.Ownership {
			case "account", "external", "unknown":
			default:
				return errors.New("unknown ownership classification")
			}
			slices.Sort(r.Evidence)
			slices.Sort(r.Dependencies)
		}
	}
	return nil
}

func Read(input io.Reader) (Snapshot, error) {
	var s Snapshot
	d := json.NewDecoder(input)
	d.DisallowUnknownFields()
	if d.Decode(&s) != nil || d.Decode(new(any)) != io.EOF {
		return Snapshot{}, errors.New("invalid inventory JSON")
	}
	return s, s.Normalize()
}
