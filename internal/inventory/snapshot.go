// SPDX-License-Identifier: Apache-2.0

// Package inventory models read-only observations, never provider state.
package inventory

import (
	"cmp"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"

	strict "sigs.k8s.io/json"
)

const (
	Version     = 1
	Complete    = "complete"
	Denied      = "denied"
	Unavailable = "unavailable"
	Incomplete  = "incomplete"
)

var awsRegion = regexp.MustCompile(`^((?:us|eu|ap|sa|ca|me|af|il|mx|cn)|us-gov|us-iso|us-isob|eu-isoe|us-isof|eusc-de)-[a-z]+-[1-9][0-9]*$`)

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

var awsReads = map[string]string{
	"aws_vpc": "ec2:DescribeVpcs", "aws_subnet": "ec2:DescribeSubnets", "aws_security_group": "ec2:DescribeSecurityGroups",
	"aws_iam_role": "iam:ListRoles", "aws_db_instance": "rds:DescribeDBInstances", "aws_rds_cluster": "rds:DescribeDBClusters",
}

// AWSReadPermission returns an empty string for unsupported or out-of-scope reads.
func AWSReadPermission(kind, region string) string {
	if (kind == "aws_iam_role") != (region == "global") {
		return ""
	}
	return awsReads[kind]
}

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
	OwnerAccount string            `json:"owner_account,omitempty"`
	Evidence     []string          `json:"evidence,omitempty"`
	Config       map[string]string `json:"config,omitempty"`
	Dependencies []string          `json:"dependencies,omitempty"`
	Links        []Link            `json:"links,omitempty"`
}

func (s *Snapshot) Normalize() error {
	if s.Version != Version || s.Provider == "" || s.Account == "" || s.Region == "" || len(s.Collections) == 0 {
		return errors.New("invalid inventory version or scope")
	}
	if s.Provider == "aws" && (len(s.Account) != 12 || strings.Trim(s.Account, "0123456789") != "" || s.Region != "global" && AWSPartition(s.Region) == "") {
		return errors.New("invalid AWS inventory scope")
	}
	slices.SortFunc(s.Collections, func(a, b Collection) int { return cmp.Compare(a.Type, b.Type) })
	for i := range s.Collections {
		c := &s.Collections[i]
		if c.Type == "" || i > 0 && s.Collections[i-1].Type == c.Type {
			return errors.New("missing or duplicate inventory type")
		}
		if s.Provider == "aws" && AWSReadPermission(c.Type, s.Region) == "" {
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
		slices.SortFunc(c.Resources, func(a, b Resource) int { return cmp.Compare(a.ID, b.ID) })
		for j := range c.Resources {
			r := &c.Resources[j]
			if r.ID == "" || strings.TrimSpace(r.ID) != r.ID || j > 0 && c.Resources[j-1].ID == r.ID {
				return errors.New("missing or duplicate resource identity")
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
			slices.SortFunc(r.Links, compareLink)
			r.Links = slices.Compact(r.Links)
		}
	}
	return nil
}

// Decode rejects duplicate and case-folded fields in both evidence and
// mappings. A second status must never turn a denied read into absence.
func Decode(input io.Reader, dst any) error {
	data, err := io.ReadAll(input)
	if err != nil {
		return errors.New("cannot read inventory input")
	}
	if problems, err := strict.UnmarshalStrict(data, dst); err != nil || len(problems) != 0 {
		return errors.New("invalid or ambiguous inventory input")
	}
	return nil
}

func Read(input io.Reader) (Snapshot, error) {
	var s Snapshot
	if Decode(input, &s) != nil {
		return Snapshot{}, errors.New("invalid inventory JSON")
	}
	return s, s.Normalize()
}
