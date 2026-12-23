// SPDX-License-Identifier: Apache-2.0

// Package adoption reconciles local state identities with read-only inventory.
package adoption

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/inventory"
	strict "sigs.k8s.io/json"
)

// Deliberately project only identity and scope. Never include decoder errors,
// paths, attributes, opaque provider data or deposed keys in diagnostics.
type rawState struct {
	Version   int `json:"version"`
	Resources []struct {
		Module    string            `json:"module"`
		Mode      string            `json:"mode"`
		Type      string            `json:"type"`
		Name      string            `json:"name"`
		Provider  string            `json:"provider"`
		Instances []json.RawMessage `json:"instances"`
	} `json:"resources"`
}

type instance struct {
	Provider   string `json:"provider"`
	Index      any    `json:"index_key"`
	Deposed    string `json:"deposed"`
	Status     string `json:"status"`
	Attributes struct {
		ID         string `json:"id"`
		ARN        string `json:"arn"`
		Region     string `json:"region"`
		Owner      string `json:"owner_id"`
		Account    string `json:"account_id"`
		Identifier string `json:"identifier"`
		ResourceID string `json:"resource_id"`
	} `json:"attributes"`
}

const (
	label   = `[a-zA-Z_][a-zA-Z_0-9-]*`
	index   = `(?:\[(?:0|[1-9][0-9]*|"[a-zA-Z0-9_./:@+ -]*")\])?`
	modules = `(?:module\.` + label + index + `\.)*`
)

var (
	provider       = regexp.MustCompile(`^` + modules + `provider\["registry\.(?:terraform\.io|opentofu\.org)/hashicorp/aws"\](?:\.` + label + index + `)?$`)
	address        = regexp.MustCompile(`^(` + modules + `(aws_[a-z_]+)\.` + label + `)(` + index + `)$`)
	regionPattern  = regexp.MustCompile(`^(?:global|[a-z]{2}(?:-[a-z]+)+-[1-9][0-9]?)$`)
	accountPattern = regexp.MustCompile(`^[0-9]{12}$`)
	ids            = map[string]*regexp.Regexp{
		"aws_vpc":            regexp.MustCompile(`^vpc-(?:[0-9a-f]{8}|[0-9a-f]{17})$`),
		"aws_subnet":         regexp.MustCompile(`^subnet-(?:[0-9a-f]{8}|[0-9a-f]{17})$`),
		"aws_security_group": regexp.MustCompile(`^sg-(?:[0-9a-f]{8}|[0-9a-f]{17})$`),
		"aws_db_instance":    regexp.MustCompile(`^db-[A-Z0-9]{26}$`),
		"aws_rds_cluster":    regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`),
		"aws_iam_role":       regexp.MustCompile(`^[a-zA-Z0-9_+=,.@-]{1,64}$`),
	}
)

func validID(typ, id string) bool {
	p := ids[typ]
	if p == nil || !p.MatchString(id) {
		return false
	}
	return typ != "aws_rds_cluster" || (!strings.HasSuffix(id, "-") && !strings.Contains(id, "--"))
}

// Default resources own the same EC2 objects, but are not interchangeable
// Terraform types for purposes of a move.
func canonical(typ string) string {
	switch typ {
	case "aws_default_vpc":
		return "aws_vpc"
	case "aws_default_subnet":
		return "aws_subnet"
	case "aws_default_security_group":
		return "aws_security_group"
	}
	return typ
}

func (i instance) matches(s *inventory.Snapshot, typ string, bound bool) bool {
	a := i.Attributes
	if !validID(typ, a.ID) || (typ == "aws_iam_role") != (s.Region == "global") ||
		a.Account != "" && a.Account != s.Account || a.Owner != "" && a.Owner != s.Account || a.Region != "" && a.Region != s.Region {
		return false
	}
	if typ == "aws_db_instance" && a.ResourceID != "" && a.ResourceID != a.ID {
		return false
	}
	if a.ARN == "" {
		return bound
	}
	arn := strings.SplitN(a.ARN, ":", 6)
	if len(arn) != 6 || arn[0] != "arn" || arn[4] != s.Account {
		return false
	}
	partition := "aws"
	switch {
	case strings.HasPrefix(s.Region, "cn-"):
		partition = "aws-cn"
	case strings.HasPrefix(s.Region, "us-gov-"):
		partition = "aws-us-gov"
	}
	if s.Region == "global" {
		return (arn[1] == "aws" || arn[1] == "aws-cn" || arn[1] == "aws-us-gov") && arn[2] == "iam" && arn[3] == "" && strings.HasPrefix(arn[5], "role/") && strings.HasSuffix(arn[5], "/"+a.ID)
	}
	if arn[1] != partition || arn[3] != s.Region {
		return false
	}
	switch typ {
	case "aws_db_instance":
		return arn[2] == "rds" && a.Identifier != "" && arn[5] == "db:"+a.Identifier
	case "aws_rds_cluster":
		return arn[2] == "rds" && arn[5] == "cluster:"+a.ID
	default:
		return arn[2] == "ec2" && arn[5] == strings.ReplaceAll(strings.TrimPrefix(typ, "aws_"), "_", "-")+"/"+a.ID
	}
}

func (i instance) suffix() (string, error) {
	switch k := i.Index.(type) {
	case nil:
		return "", nil
	case int64:
		if k >= 0 {
			return "[" + strconv.FormatInt(k, 10) + "]", nil
		}
	case string:
		return "[" + strconv.Quote(k) + "]", nil
	}
	return "", errors.New("invalid state index")
}

func (c *comparison) addState(data []byte, n int, bound bool) error {
	var state rawState
	problems, err := strict.UnmarshalStrict(data, &state, strict.DisallowDuplicateFields)
	if err != nil || len(problems) > 0 || state.Version != 4 || state.Resources == nil {
		return errors.New("expected raw version 4 state with resources")
	}
	verified := false
	active := make(map[string]bool)
	for _, r := range state.Resources {
		if r.Mode == "data" {
			continue
		}
		if r.Mode != "managed" || r.Type == "" || r.Instances == nil {
			return errors.New("invalid managed state resource")
		}
		typ := canonical(r.Type)
		if ids[typ] == nil {
			c.report.Unsupported += len(r.Instances)
			continue
		}
		if (typ == "aws_iam_role") != (c.snapshot.Region == "global") {
			c.report.OutOfScope += len(r.Instances)
			continue
		}
		base := r.Type + "." + r.Name
		if r.Module != "" {
			base = r.Module + "." + base
		}
		for _, raw := range r.Instances {
			var i instance
			problems, err := strict.UnmarshalStrict(raw, &i, strict.DisallowDuplicateFields)
			if err != nil || len(problems) > 0 {
				return errors.New("invalid state instance")
			}
			// OpenTofu records provider for_each addresses per instance instead.
			if i.Provider == "" {
				i.Provider = r.Provider
			} else if r.Provider != "" && i.Provider != r.Provider {
				return errors.New("conflicting AWS provider sources")
			}
			if !provider.MatchString(i.Provider) {
				return errors.New("unverified AWS provider source")
			}
			if !i.matches(&c.snapshot, typ, bound) {
				return errors.New("missing or conflicting identity or scope; verify state and --bind")
			}
			verified = true
			suffix, err := i.suffix()
			if err != nil || !address.MatchString(base+suffix) || !address.MatchString(base) || strings.HasSuffix(base, "]") {
				return errors.New("unsupported state address")
			}
			owner := Owner{State: n, Address: base + suffix, Provider: i.Provider, Deposed: i.Deposed != "", Tainted: i.Status == "tainted"}
			if i.Status != "" && !owner.Tainted {
				return errors.New("unknown state instance status")
			}
			if !owner.Deposed {
				if active[owner.Address] {
					return errors.New("duplicate active state address")
				}
				active[owner.Address] = true
			}
			key := identity(typ, i.Attributes.ID)
			c.owners[key] = append(c.owners[key], owner)
			c.occupied[slot{n, base}]++
		}
	}
	if !verified && !bound {
		return fmt.Errorf("no verifiable scope; supply --bind for state %d", n)
	}
	return nil
}
