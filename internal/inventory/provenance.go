// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
)

// Provenance records the scan, not a resource identity or comparison field.
// EndpointRegion scopes the SDK session even for a global collection.
type Provenance struct {
	Partition          string            `json:"partition"`
	EndpointRegion     string            `json:"endpoint_region"`
	StartedAt          time.Time         `json:"started_at"`
	CompletedAt        time.Time         `json:"completed_at"`
	TerraformerVersion string            `json:"terraformer_version"`
	SourceCommit       string            `json:"source_commit,omitempty"`
	SelectedTypes      []string          `json:"selected_types"`
	ReadPermissions    map[string]string `json:"read_permissions"`
}

var (
	errUnsupportedVersion = errors.New("unsupported inventory version; expected 1 or 2")
	commitID              = lazyregexp.New(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	readPermission        = lazyregexp.New(`^[a-z0-9-]+:[A-Za-z0-9]+$`)
)

func (s *Snapshot) normalizeProvenance() error {
	p := s.Provenance
	if s.Version == Version {
		if p != nil {
			return errors.New("version 1 inventory cannot contain provenance")
		}
		return nil
	}
	if s.Provider != "aws" || p == nil || p.Partition == "" || AWSPartition(p.EndpointRegion) != p.Partition ||
		s.Region != "global" && s.Region != p.EndpointRegion {
		return errors.New("invalid version 2 AWS inventory partition or endpoint region")
	}
	// An offset can move a four-digit year outside RFC 3339 in UTC.
	p.StartedAt, p.CompletedAt = p.StartedAt.UTC(), p.CompletedAt.UTC()
	if p.StartedAt.IsZero() || p.CompletedAt.IsZero() || p.CompletedAt.Before(p.StartedAt) ||
		p.StartedAt.Year() < 0 || p.CompletedAt.Year() > 9999 {
		return errors.New("invalid inventory collection time range")
	}
	if strings.TrimSpace(p.TerraformerVersion) == "" || p.SourceCommit != "" && !commitID.MatchString(p.SourceCommit) {
		return errors.New("invalid inventory build provenance")
	}
	if len(p.SelectedTypes) != len(s.Collections) || len(p.ReadPermissions) != len(s.Collections) {
		return errors.New("inventory provenance does not cover all collections")
	}
	slices.Sort(p.SelectedTypes)
	for i, c := range s.Collections {
		permission := p.ReadPermissions[c.Type]
		if p.SelectedTypes[i] != c.Type || !readPermission.MatchString(permission) || c.Permission != "" && c.Permission != permission {
			return errors.New("inventory collection conflicts with selected types or read permissions")
		}
	}
	return nil
}

func (r *Resource) inPartition(partition string) bool {
	matches := func(id string) bool {
		return !strings.HasPrefix(id, "arn:") || strings.HasPrefix(id, "arn:"+partition+":")
	}
	if !matches(r.ID) {
		return false
	}
	for _, dep := range r.Dependencies {
		if !matches(dep) {
			return false
		}
	}
	for _, link := range r.Links {
		if !matches(link.ID) || link.Region != "" && link.Region != "global" && AWSPartition(link.Region) != partition {
			return false
		}
	}
	return true
}

// CheckAWSScopes protects consumers whose keys do not contain a partition.
// Regional v1 has a known endpoint partition; global v1 has no such evidence.
func CheckAWSScopes(snapshots ...Snapshot) error {
	var partition string
	var legacyGlobal, explicit bool
	for _, s := range snapshots {
		if s.Provider != "aws" {
			continue
		}
		var current string
		switch s.Version {
		case Version:
			if s.Region == "global" {
				legacyGlobal = true
				continue
			}
			current = AWSPartition(s.Region)
		case Version2:
			if s.Provenance == nil {
				return errors.New("missing version 2 inventory provenance")
			}
			explicit = true
			current = s.Provenance.Partition
		default:
			return errUnsupportedVersion
		}
		if current == "" || partition != "" && partition != current {
			return errors.New("AWS inventory partitions differ or are unknown")
		}
		partition = current
	}
	if legacyGlobal && explicit {
		return errors.New("global version 1 inventory has no partition; rescan with --snapshot-version 2")
	}
	return nil
}

// ReadChecked verifies the exact bytes consumed, not a re-encoded snapshot.
func ReadChecked(input io.Reader, expected string) (Snapshot, error) {
	if len(expected) != sha256.Size*2 {
		return Snapshot{}, errors.New("expected a 64-digit SHA-256 checksum")
	}
	want, err := hex.DecodeString(expected)
	if err != nil {
		return Snapshot{}, errors.New("invalid inventory SHA-256 checksum")
	}
	h := sha256.New()
	s, err := Read(io.TeeReader(input, h))
	if err != nil {
		return Snapshot{}, err
	}
	if !bytes.Equal(want, h.Sum(nil)) {
		return Snapshot{}, errors.New("inventory SHA-256 checksum mismatch")
	}
	return s, nil
}
