// SPDX-License-Identifier: Apache-2.0

// Package inventory models read-only observations, never provider state.
package inventory

import (
	"cmp"
	"encoding/binary"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/internal/sorting"
)

const (
	Version     = 1
	Version2    = 2
	Complete    = "complete"
	Denied      = "denied"
	Unavailable = "unavailable"
	Incomplete  = "incomplete"
)

var awsRegion = lazyregexp.New(`^((?:us|eu|ap|sa|ca|me|af|il|mx|cn)|us-gov|us-iso|us-isob|eu-isoe|us-isof|eusc-de)-[a-z]+-[1-9][0-9]*$`)

// AWSPartition returns the endpoint partition, or "" for invalid or global scope.
func AWSPartition(region string) string {
	match := awsRegion.FindStringSubmatch(region)
	if match == nil {
		return ""
	}
	switch match[1] {
	case "cn":
		return "aws-cn"
	case "us-gov":
		return "aws-us-gov"
	case "us-iso":
		return "aws-iso"
	case "us-isob":
		return "aws-iso-b"
	case "eu-isoe":
		return "aws-iso-e"
	case "us-isof":
		return "aws-iso-f"
	case "eusc-de":
		return "aws-eusc"
	default:
		return "aws"
	}
}

// A snapshot covers exactly one independently verified account and region.
type Snapshot struct {
	Version     int          `json:"version"`
	Provider    string       `json:"provider"`
	Account     string       `json:"account"`
	Region      string       `json:"region"`
	Provenance  *Provenance  `json:"provenance,omitempty"`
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
	OwnerAccount string            `json:"owner_account,omitempty"`
	Evidence     []string          `json:"evidence,omitempty"`
	Config       map[string]string `json:"config,omitempty"`
	Dependencies []string          `json:"dependencies,omitempty"`
	Links        []Link            `json:"links,omitempty"`
}

func (s *Snapshot) Normalize() error {
	if s.Version != Version && s.Version != Version2 {
		return errUnsupportedVersion
	}
	if s.Provider == "" || s.Account == "" || s.Region == "" || len(s.Collections) == 0 {
		return errors.New("invalid inventory scope")
	}
	if s.Provider == "aws" && (len(s.Account) != 12 || strings.Trim(s.Account, "0123456789") != "" || s.Region != "global" && AWSPartition(s.Region) == "") {
		return errors.New("invalid AWS inventory scope")
	}
	sorting.Func(s.Collections, func(a, b Collection) int { return cmp.Compare(a.Type, b.Type) })
	if err := s.normalizeProvenance(); err != nil {
		return err
	}
	for i := range s.Collections {
		c := &s.Collections[i]
		if c.Type == "" || i > 0 && s.Collections[i-1].Type == c.Type {
			return errors.New("missing or duplicate inventory type")
		}
		if spec, ok := Lookup(c.Type); s.Provider == "aws" && (!ok || spec.Global != (s.Region == "global")) {
			return errors.New("unsupported or out-of-scope AWS inventory type")
		}
		switch c.Status {
		case Denied, Unavailable:
			if len(c.Resources) != 0 {
				return errors.New("unobserved inventory collection contains resources")
			}
		case Complete, Incomplete:
		default:
			return errors.New("unknown discovery status")
		}
		if c.Resources == nil {
			return errors.New("missing inventory resource list")
		}
		sorting.Func(c.Resources, func(a, b Resource) int { return cmp.Compare(a.ID, b.ID) })
		for j := range c.Resources {
			r := &c.Resources[j]
			if r.ID == "" || strings.TrimSpace(r.ID) != r.ID || j > 0 && c.Resources[j-1].ID == r.ID {
				return errors.New("missing or duplicate resource identity")
			}
			if s.Provenance != nil && !r.inPartition(s.Provenance.Partition) {
				return errors.New("resource or relationship conflicts with AWS partition")
			}
			// Only explicit foreign owner IDs change the identity scope.
			if owner := r.OwnerAccount; owner != "" && (s.Provider != "aws" || owner == s.Account ||
				len(owner) != 12 || strings.Trim(owner, "0123456789") != "" || r.Ownership != "external") {
				return errors.New("invalid foreign inventory owner")
			}
			switch r.Ownership {
			case "account", "external", "unknown":
			default:
				return errors.New("unknown ownership classification")
			}
			slices.Sort(r.Evidence)
			slices.Sort(r.Dependencies)
			for _, ref := range r.Links {
				if ref.Type == "" || ref.ID == "" || ref.Relation == "" {
					return errors.New("incomplete inventory relationship")
				}
			}
			sorting.Func(r.Links, compareLink)
			r.Links = slices.Compact(r.Links)
		}
	}
	return nil
}

// Bound container growth separately: even a short array of empty objects
// can inflate considerably.
var inventoryValues = json.UnmarshalFromFunc(func(d *jsontext.Decoder, _ any) error {
	kind, n := d.StackIndex(d.StackDepth())
	if kind == jsontext.KindBeginArray && n >= 1<<20 || kind == jsontext.KindBeginObject && n >= 2<<20 {
		return errors.New("too many inventory entries")
	}
	// Only config entries define null as an unknown observation. Keep
	// the key with an empty value so comparison still reports unknown.
	// Elsewhere null could silently turn an inferred link into a direct one.
	if d.PeekKind() == jsontext.KindNull && d.StackPointer().Parent().LastToken() != "config" {
		return errors.New("null inventory value")
	}
	return errors.ErrUnsupported
})

// Decode rejects duplicate and case-folded fields in both evidence and
// mappings. A second status must never turn a denied read into absence.
func Decode(input io.Reader, dst any) error {
	return decodeLimited(input, dst, 512<<20)
}

// configs decodes the settings of each resource. Many resources of an account
// have the same ones, so equal maps are shared. Nothing may modify them.
type configs struct {
	seen map[string]map[string]string
	next config
	keys []string
	text []byte
}

// config has the wire format of Resource.Config, but not its decoder.
type config map[string]string

// Settings that never repeat must not fill memory with their text.
const maxConfigs = 1024

func (c *configs) decode(d *jsontext.Decoder, dst *map[string]string) error {
	clear(c.next)
	if err := json.UnmarshalDecode(d, &c.next); err != nil {
		return err
	}
	c.keys, c.text = c.keys[:0], c.text[:0]
	for key := range c.next {
		c.keys = append(c.keys, key)
	}
	slices.Sort(c.keys)
	for _, key := range c.keys {
		for _, s := range [...]string{key, c.next[key]} {
			c.text = append(binary.AppendUvarint(c.text, uint64(len(s))), s...)
		}
	}
	shared, ok := c.seen[string(c.text)]
	if !ok {
		shared = make(map[string]string, len(c.next))
		maps.Copy(shared, c.next)
		if len(c.seen) == maxConfigs {
			clear(c.seen)
		}
		c.seen[string(c.text)] = shared
	}
	*dst = shared
	return nil
}

func decodeLimited(input io.Reader, dst any, limit int64) error {
	// Stream into the fixed-depth schema. Read one extra byte so a valid
	// prefix ending at the limit cannot hide trailing input.
	r := &io.LimitedReader{R: input, N: limit + 1}
	shared := configs{seen: make(map[string]map[string]string), next: make(config)}
	err := json.UnmarshalRead(r, dst, json.RejectUnknownMembers(true), json.WithUnmarshalers(
		json.JoinUnmarshalers(json.UnmarshalFromFunc(shared.decode), inventoryValues)))
	if r.N == 0 {
		return errors.New("inventory input exceeds size limit")
	}
	if err != nil {
		return errors.New("invalid or ambiguous inventory input")
	}
	return nil
}

func Read(input io.Reader) (Snapshot, error) {
	var s Snapshot
	if Decode(input, &s) != nil {
		if s.Version > Version2 {
			return Snapshot{}, errUnsupportedVersion
		}
		return Snapshot{}, errors.New("invalid inventory JSON")
	}
	if err := s.Normalize(); err != nil {
		return Snapshot{}, err
	}
	// The decoder doubles a list until it fits. Snapshots live long enough to
	// return the rest, which is up to half of a large inventory's links.
	for i := range s.Collections {
		c := &s.Collections[i]
		c.Resources = slices.Clone(c.Resources)
		for j := range c.Resources {
			if r := &c.Resources[j]; len(r.Links) < cap(r.Links) {
				r.Links = slices.Clone(r.Links)
			}
		}
	}
	return s, nil
}
