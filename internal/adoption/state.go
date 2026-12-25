// SPDX-License-Identifier: Apache-2.0

// Package adoption reconciles local state identities with read-only inventory.
package adoption

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	strict "sigs.k8s.io/json"
)

type unsupportedState string

func (e unsupportedState) Error() string   { return string(e) }
func (unsupportedState) UnsupportedState() {}

type ambiguousOwnership string

func (e ambiguousOwnership) Error() string     { return string(e) }
func (ambiguousOwnership) AmbiguousOwnership() {}

// Skip opaque fields without copying their contents into the projection.
type ignored struct{}

func (*ignored) UnmarshalJSON([]byte) error { return nil }

// Deliberately project only identity and scope. Never include decoder errors,
// paths, attributes, opaque provider data or deposed keys in diagnostics.
type rawState struct {
	Version          int     `json:"version"`
	TerraformVersion string  `json:"terraform_version"`
	Serial           uint64  `json:"serial"`
	Lineage          string  `json:"lineage"`
	Outputs          ignored `json:"outputs"`
	CheckResults     ignored `json:"check_results"`
	Resources        []struct {
		Module    string            `json:"module"`
		Mode      string            `json:"mode"`
		Each      string            `json:"each"`
		Type      string            `json:"type"`
		Name      string            `json:"name"`
		Provider  string            `json:"provider"`
		Instances []json.RawMessage `json:"instances"`
	} `json:"resources"`
}

type instance struct {
	Provider string `json:"provider"`
	Index    any    `json:"index_key"`
	Deposed  string `json:"deposed"`
	Status   string `json:"status"`
	Identity struct {
		Account    string `json:"account_id"`
		Region     string `json:"region"`
		ID         string `json:"id"`
		Name       string `json:"name"`
		Cluster    string `json:"cluster_identifier"`
		Identifier string `json:"identifier"`
	} `json:"identity"`
	Attributes struct {
		ID            string `json:"id"`
		ARN           string `json:"arn"`
		Region        string `json:"region"`
		Owner         string `json:"owner_id"`
		Account       string `json:"account_id"`
		Identifier    string `json:"identifier"`
		ResourceID    string `json:"resource_id"`
		DBIResourceID string `json:"dbi_resource_id"`
		Name          string `json:"name"`
		Cluster       string `json:"cluster_identifier"`
	} `json:"attributes"`
}

const (
	label = `[a-zA-Z_][a-zA-Z_0-9-]*`
	// Count keys must fit both Terraform's integer and state JSON number.
	keyPattern = `\[(?:0|[1-9][0-9]{0,14}|"[a-zA-Z0-9_./:@+ -]*")\]`
	index      = `(?:` + keyPattern + `)?`
	modules    = `(?:module\.` + label + index + `\.)*`
)

var (
	provider       = regexp.MustCompile(`^((?:module\.` + label + `\.)*provider\["registry\.(?:terraform\.io|opentofu\.org)/hashicorp/aws"\](\.` + label + `)?)` + index + `$`)
	instanceKey    = regexp.MustCompile(keyPattern)
	deposedKey     = regexp.MustCompile(`^[0-9a-f]{8}$`)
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

// Several state types own the same remote objects, but are not
// interchangeable Terraform types for purposes of a move.
func canonical(typ string) string {
	switch typ {
	case "aws_default_vpc":
		return "aws_vpc"
	case "aws_default_subnet":
		return "aws_subnet"
	case "aws_default_security_group":
		return "aws_security_group"
	case "aws_rds_cluster_instance":
		return "aws_db_instance"
	}
	return typ
}

func conflicts(evidence, expected string) bool {
	return evidence != "" && evidence != expected
}

func (i *instance) matches(s *inventory.Snapshot, typ string, bound bool, partition *string) bool {
	a, id := &i.Attributes, &i.Identity
	if !validID(typ, a.ID) || (typ == "aws_iam_role") != (s.Region == "global") ||
		conflicts(a.Account, s.Account) || conflicts(a.Owner, s.Account) || conflicts(a.Region, s.Region) ||
		conflicts(id.Account, s.Account) || conflicts(id.Region, s.Region) || conflicts(id.ID, a.ID) {
		return false
	}
	switch typ {
	case "aws_db_instance":
		if conflicts(a.ResourceID, a.ID) || conflicts(id.Identifier, a.Identifier) {
			return false
		}
	case "aws_rds_cluster":
		if conflicts(a.Cluster, a.ID) || conflicts(id.Cluster, a.ID) {
			return false
		}
	case "aws_iam_role":
		if conflicts(a.Name, a.ID) || conflicts(id.Name, a.ID) {
			return false
		}
	}
	if a.ARN == "" {
		return bound
	}
	arn := strings.SplitN(a.ARN, ":", 6)
	if len(arn) != 6 || arn[0] != "arn" || arn[4] != s.Account {
		return false
	}
	if s.Region == "global" {
		if conflicts(*partition, arn[1]) {
			return false
		}
		*partition = arn[1]
		return (arn[1] == "aws" || arn[1] == "aws-cn" || arn[1] == "aws-us-gov") && arn[2] == "iam" && arn[3] == "" && strings.HasPrefix(arn[5], "role/") && strings.HasSuffix(arn[5], "/"+a.ID)
	}
	expected := "aws"
	switch {
	case strings.HasPrefix(s.Region, "cn-"):
		expected = "aws-cn"
	case strings.HasPrefix(s.Region, "us-gov-"):
		expected = "aws-us-gov"
	}
	if arn[1] != expected || arn[3] != s.Region {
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

func (i *instance) suffix() (string, error) {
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
	return "", unsupportedState("invalid state index")
}

// OpenTofu stores keyed providers on instances. Only the key can vary
// within a resource; a resource-level provider cannot also be present.
func (i *instance) resolveProvider(resource string, config *string) error {
	if resource != "" {
		if i.Provider != "" {
			return ambiguousOwnership("conflicting AWS provider sources")
		}
		i.Provider = resource
		return nil
	}
	parts := provider.FindStringSubmatch(i.Provider)
	if parts == nil || (parts[2] == "" && parts[1] != i.Provider) || conflicts(*config, parts[1]) {
		return ambiguousOwnership("unverified or conflicting AWS provider source")
	}
	*config = parts[1]
	return nil
}

func (c *comparison) addState(data []byte, n int, bound bool) error {
	var state rawState
	problems, err := strict.UnmarshalStrict(data, &state)
	if err != nil || len(problems) > 0 || state.Version != 4 || state.Resources == nil {
		return unsupportedState("expected raw version 4 state with resources")
	}
	if state.Lineage != "" {
		if c.lineages[state.Lineage] {
			return ambiguousOwnership("repeated state lineage; supply each state once")
		}
		c.lineages[state.Lineage] = true
	}
	verified := false
	type object struct{ address, deposed string }
	seen := make(map[object]bool)
	for _, r := range state.Resources {
		if (r.Mode != "managed" && r.Mode != "data") || !hclsyntax.ValidIdentifier(r.Type) || !hclsyntax.ValidIdentifier(r.Name) || r.Instances == nil {
			return unsupportedState("invalid state resource")
		}
		if r.Mode == "data" {
			continue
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
		if !address.MatchString(base) || strings.HasSuffix(base, "]") {
			return unsupportedState("unsupported state address")
		}
		// Even a zero-count resource reserves the destination.
		c.occupied[resourceSlot(n, base)] += max(1, len(r.Instances))
		var config string
		if r.Provider != "" {
			if parts := provider.FindStringSubmatch(r.Provider); parts == nil || parts[1] != r.Provider {
				return ambiguousOwnership("unverified AWS provider source")
			}
		}
		for _, raw := range r.Instances {
			var i instance
			problems, err := strict.UnmarshalStrict(raw, &i, strict.DisallowDuplicateFields)
			if err != nil || len(problems) > 0 {
				return unsupportedState("invalid state instance")
			}
			if err := i.resolveProvider(r.Provider, &config); err != nil {
				return err
			}
			// Cluster members store the user-facing identifier as id, unlike
			// aws_db_instance. Match only by the immutable DBI resource ID.
			if r.Type == "aws_rds_cluster_instance" {
				a := &i.Attributes
				if a.ID == "" || conflicts(a.Identifier, a.ID) {
					return ambiguousOwnership("conflicting DB instance identifier")
				}
				a.Identifier, a.ID = a.ID, a.DBIResourceID
			}
			if !i.matches(&c.snapshot, typ, bound, &c.iamPartition) {
				return ambiguousOwnership("missing or conflicting identity or scope; verify state and --bind")
			}
			verified = true
			suffix, err := i.suffix()
			addr := base + suffix
			if err != nil || !address.MatchString(addr) {
				return unsupportedState("unsupported state address")
			}
			owner := Owner{State: n, Address: addr, Provider: i.Provider, Deposed: i.Deposed != "", Tainted: i.Status == "tainted"}
			if i.Status != "" && !owner.Tainted {
				return unsupportedState("unknown state instance status")
			}
			obj := object{owner.Address, i.Deposed}
			if owner.Deposed && !deposedKey.MatchString(i.Deposed) || seen[obj] {
				return unsupportedState("invalid or duplicate state object")
			}
			seen[obj] = true
			key := identity(typ, i.Attributes.ID)
			c.owners[key] = append(c.owners[key], owner)
		}
	}
	if !verified && !bound {
		return ambiguousOwnership(fmt.Sprintf("no verifiable scope; supply --bind for state %d", n))
	}
	return nil
}
