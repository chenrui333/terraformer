// SPDX-License-Identifier: Apache-2.0

// Package adoption reconciles local state identities with read-only inventory.
package adoption

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/hcltoken"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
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
	// A bound subscriber can own a subscription outside its topic inventory.
	foreignTopic bool
	// Inventory keys that this instance can have. State alone cannot choose.
	variants []string

	Provider string `json:"provider"`
	Index    any    `json:"index_key"`
	Deposed  string `json:"deposed"`
	Status   string `json:"status"`
	Identity struct {
		Account    string `json:"account_id"`
		Region     string `json:"region"`
		ID         string `json:"id"`
		ARN        string `json:"arn"`
		VPC        string `json:"vpc_id"`
		Subnet     string `json:"subnet_id"`
		Group      string `json:"group_id"`
		Name       string `json:"name"`
		Cluster    string `json:"cluster_identifier"`
		Identifier string `json:"identifier"`
	} `json:"identity"`
	Attributes struct {
		ID            string `json:"id"`
		ARN           string `json:"arn"`
		Region        string `json:"region"`
		Owner         string `json:"owner_id"`
		Topic         string `json:"topic_arn"`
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
	provider       = lazyregexp.New(`^((?:module\.` + label + `\.)*provider\["registry\.(?:terraform\.io|opentofu\.org)/hashicorp/aws"\](\.` + label + `)?)` + index + `$`)
	anyKey         = lazyregexp.New(`\[(?:[0-9]+|"(?:[^"\\]|\\.)*")\]`)
	deposedKey     = lazyregexp.New(`^[0-9a-f]{8}$`)
	address        = lazyregexp.New(`^(` + modules + `(aws_[a-z0-9_]+)\.` + label + `)(` + index + `)$`)
	accountPattern = lazyregexp.New(`^[0-9]{12}$`)
)

func validID(typ, id string) bool {
	spec, ok := inventory.Lookup(typ)
	if !ok || spec.StateID == nil || !spec.StateID.MatchString(id) {
		return false
	}
	switch typ {
	case "aws_rds_cluster":
		return !strings.HasSuffix(id, "-") && !strings.Contains(id, "--")
	case "aws_ec2_transit_gateway_route":
		return canonicalDestination(id)
	case "aws_route53_record":
		return recordKey.MatchString(id)
	case "aws_cloudwatch_event_rule":
		return !strings.HasPrefix(id, "default/")
	}
	return true
}

// Only these types can establish state scope without an explicit binding.
func originalType(typ string) bool {
	switch typ {
	case "aws_vpc", "aws_subnet", "aws_security_group", "aws_iam_role", "aws_db_instance", "aws_rds_cluster":
		return true
	}
	return false
}

// Canonical returns the type that stands for all types of one remote object.
func Canonical(typ string) string { return canonical(typ) }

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
	case "aws_default_vpc_dhcp_options":
		return "aws_vpc_dhcp_options"
	// The VPC can have replaced its first route table as the main one.
	case "aws_default_route_table":
		return "aws_route_table"
	case "aws_default_network_acl":
		return "aws_network_acl"
	// The AWS provider registers the same ELBv2 resource factories for
	// both names. Keep the original type in the reported owner address.
	case "aws_alb", "aws_alb_target_group", "aws_alb_listener", "aws_alb_listener_rule", "aws_alb_listener_certificate", "aws_alb_target_group_attachment":
		return "aws_lb" + strings.TrimPrefix(typ, "aws_alb")
	// These services share the RDS subnet group API, names and ARNs.
	case "aws_docdb_subnet_group", "aws_neptune_subnet_group":
		return "aws_db_subnet_group"
	// So do parameter groups. The provider reads each by its name alone.
	case "aws_docdb_cluster_parameter_group", "aws_neptune_cluster_parameter_group":
		return "aws_rds_cluster_parameter_group"
	case "aws_neptune_parameter_group":
		return "aws_db_parameter_group"
	// A promoted replica or a key with imported material is still one key.
	case "aws_kms_external_key", "aws_kms_replica_key", "aws_kms_replica_external_key":
		return "aws_kms_key"
	}
	return typ
}

//go:noinline
func conflicts(evidence, expected string) bool {
	return evidence != "" && evidence != expected
}

// These AWS resources have a regionless ARN even though provider v6
// records the regional endpoint used to manage them.
func globalStorageARNParts(typ string) (service, prefix string) {
	switch typ {
	case "aws_rds_global_cluster":
		return "rds", "global-cluster:"
	case "aws_elasticache_global_replication_group":
		return "elasticache", "globalreplicationgroup:"
	}
	return "", ""
}

func (i *instance) normalizeStorageScope(s *scope, typ string, partition *string) bool {
	service, prefix := globalStorageARNParts(typ)
	if service == "" {
		return true
	}
	management := cmp.Or(i.Attributes.Region, i.Identity.Region, s.Region)
	if conflicts(i.Identity.Region, management) || s.Region != "global" && management != s.Region {
		return false
	}
	s.Region = "global"
	if management != "global" && !s.acceptPartition(inventory.AWSPartition(management), partition) {
		return false
	}
	if value := cmp.Or(i.Attributes.ARN, i.Identity.ARN); value != "" {
		parts := strings.SplitN(value, ":", 6)
		if len(parts) != 6 || parts[0] != "arn" || parts[2] != service || parts[3] != "" ||
			parts[4] != s.Account || parts[5] != prefix+i.Attributes.ID || !s.acceptPartition(parts[1], partition) {
			return false
		}
	}
	// Only the management region is consumed here. matches still checks
	// the account, identity ID and agreement between both ARN projections.
	i.Attributes.Region, i.Identity.Region = "", ""
	return true
}

func (i *instance) matches(s scope, typ string, bound bool, partition *string) bool {
	a, id := &i.Attributes, &i.Identity
	if a.ID == "" || originalType(typ) && !validID(typ, a.ID) ||
		conflicts(a.Account, s.Account) || conflicts(a.Owner, s.Account) || conflicts(a.Region, s.Region) ||
		conflicts(id.Account, s.Account) || conflicts(id.Region, s.Region) || conflicts(id.ID, a.ID) ||
		conflicts(id.ARN, a.ARN) && a.ARN != "" {
		return false
	}
	if a.ARN == "" {
		a.ARN = id.ARN
	}
	if typ == "aws_sns_topic_subscription" && validID(typ, a.ID) {
		// Subscription ARNs use the topic account and region. The provider
		// uses the subscriber account, even for a cross-account SQS queue.
		arn := strings.SplitN(a.ID, ":", 6)
		topic := a.ID[:strings.LastIndexByte(a.ID, ':')]
		if conflicts(a.ARN, a.ID) || conflicts(a.Topic, topic) || arn[3] != s.Region || !s.acceptPartition(arn[1], partition) {
			return false
		}
		i.foreignTopic = arn[4] != s.Account
		return !i.foreignTopic || bound && a.Owner == s.Account
	}
	if !originalType(typ) {
		// Check scope even for catalog instances that addState will
		// count as unsupported. An ARN cannot establish a binding.
		if !s.acceptID(a.ID, partition) {
			return false
		}
		if a.ARN == "" {
			return true
		}
		if typ == "aws_rds_cluster_instance" {
			return a.ARN == "arn:"+inventory.AWSPartition(s.Region)+":rds:"+s.Region+":"+s.Account+":db:"+a.ID
		}
		if strings.HasPrefix(a.ID, "arn:") && typ != "aws_lb_listener_certificate" && typ != "aws_cloudwatch_event_rule" && typ != "aws_appautoscaling_target" {
			return a.ARN == a.ID
		}
		return s.acceptARN(a.ARN, partition)
	}
	switch typ {
	case "aws_vpc":
		if conflicts(id.VPC, a.ID) {
			return false
		}
	case "aws_subnet":
		if conflicts(id.Subnet, a.ID) {
			return false
		}
	case "aws_security_group":
		if conflicts(id.Group, a.ID) {
			return false
		}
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
	if len(arn) != 6 || arn[0] != "arn" || arn[4] != s.Account || !s.acceptPartition(arn[1], partition) {
		return false
	}
	if s.Region == "global" {
		return arn[2] == "iam" && arn[3] == "" && strings.HasPrefix(arn[5], "role/") && strings.HasSuffix(arn[5], "/"+a.ID)
	}
	if arn[3] != s.Region {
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

// Some catalog state IDs carry their own scope, even with no arn attribute.
func (s scope) acceptID(id string, global *string) bool {
	return !strings.HasPrefix(id, "arn:") || s.acceptARN(id, global)
}

func (s scope) acceptARN(value string, global *string) bool {
	arn := strings.SplitN(value, ":", 6)
	return len(arn) == 6 && arn[0] == "arn" && arn[2] != "" && arn[5] != "" &&
		!conflicts(arn[4], s.Account) && !conflicts(arn[3], s.Region) && s.acceptPartition(arn[1], global)
}

func (s scope) acceptPartition(value string, global *string) bool {
	if s.Region != "global" {
		return value == inventory.AWSPartition(s.Region)
	}
	if conflicts(*global, value) {
		return false
	}
	switch value {
	case "aws", "aws-cn", "aws-us-gov", "aws-iso", "aws-iso-b", "aws-iso-e", "aws-iso-f", "aws-eusc":
		*global = value
		return true
	}
	return false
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
func (i *instance) resolveProvider(resource string, config *string, keys providerKeys) error {
	if resource != "" {
		if i.Provider != "" {
			return ambiguousOwnership("conflicting AWS provider sources")
		}
		i.Provider = resource
		return nil
	}
	base := keys.record(i.Provider)
	if base == "" || conflicts(*config, base) {
		return ambiguousOwnership("unverified or conflicting AWS provider source")
	}
	*config = base
	return nil
}

func (c *comparison) recordOwner(s scope, k key, owner Owner, variants ...string) {
	if s == snapshotScope(&c.snapshot) {
		c.owners[k] = append(c.owners[k], owner)
		return
	}
	if c.report.outside == nil {
		c.report.outside = make(map[scopedClaim][]outsideClaim)
	}
	claim := scopedClaim{s, k}
	c.report.outside[claim] = append(c.report.outside[claim], outsideClaim{slot: resourceSlot(owner.State, owner.Address), variants: variants})
}

// databases lists the types that can stand for one database. DocumentDB and
// Neptune use the RDS API and share its names and ARNs.
var databases = [][]string{
	{"aws_rds_cluster", "aws_docdb_cluster", "aws_neptune_cluster"},
	{"aws_db_instance", "aws_rds_cluster_instance", "aws_docdb_cluster_instance", "aws_neptune_cluster_instance"},
}

// DatabaseClass returns one name for all types that can stand for the same
// database, and nothing for other types.
func DatabaseClass(typ string) string {
	for _, kinds := range databases {
		if slices.Contains(kinds, typ) {
			return kinds[0]
		}
	}
	return ""
}

// claimDatabase records the owner for the same database below the other types,
// so that no move ignores it. An unproven owner, whose address or scope the
// report cannot use, only makes the row uncertain. claimMember follows
// standalone instances, whose name in state can be old.
func (c *comparison) claimDatabase(typ, name string, i *instance, owner Owner, proven bool) {
	class := DatabaseClass(typ)
	if class == "" || typ == "aws_db_instance" {
		return
	}
	current, at := snapshotScope(&c.snapshot), resourceSlot(owner.State, owner.Address)
	resourceID, prefix := i.Attributes.DBIResourceID, current.arn("rds")+"cluster:"
	if class == "aws_db_instance" {
		prefix = current.arn("rds") + "db:"
	}
	// The provider also accepts the ARN as the ID, and keeps it.
	if id, ok := strings.CutPrefix(name, prefix); ok && !conflicts(i.Attributes.ARN, name) {
		name = id
	}
	for n := range c.snapshot.Collections {
		col := &c.snapshot.Collections[n]
		if col.Type == typ || DatabaseClass(col.Type) != class || typ == "aws_rds_cluster_instance" && col.Type == "aws_db_instance" {
			continue
		}
		if !validID(typ, name) {
			c.unresolve(at, partial{current, col.Type, ""})
			continue
		}
		for _, r := range col.Resources {
			if r.ID == name && col.Type != "aws_db_instance" || col.Type == "aws_db_instance" && (r.ID == resourceID || resourceID == "" && r.Name == name) {
				if k := identity(col.Type, r.ID); proven {
					c.recordOwner(current, k, owner)
				} else {
					c.unresolve(at, partial{current, col.Type, hint("id", k.id)})
				}
				break
			}
		}
	}
}

// memberEngines names the engines of each type of cluster member.
var memberEngines = map[string]string{"aws_rds_cluster_instance": "aurora", "aws_docdb_cluster_instance": "docdb", "aws_neptune_cluster_instance": "neptune"}

// claimMember finds the cluster member that a standalone instance can be. A
// member scan has only names, and the name in state is wrong after a rename. A
// scan of aws_db_instance shows the current name for the resource ID.
func (c *comparison) claimMember(raw []byte, kind string, s scope, resourceID string, owner Owner) {
	var state struct {
		Attributes struct {
			Engine     string `json:"engine"`
			Identifier string `json:"identifier"`
		} `json:"attributes"`
	}
	if decodeStrict(raw, &state) != nil {
		state.Attributes.Engine = "" // Any instance.
	}
	name, engine := state.Attributes.Identifier, state.Attributes.Engine
	current, verified := s == snapshotScope(&c.snapshot), false
	for n := range c.snapshot.Collections {
		col := &c.snapshot.Collections[n]
		if !current || col.Type != "aws_db_instance" {
			continue
		}
		j := slices.IndexFunc(col.Resources, func(r inventory.Resource) bool { return r.ID == resourceID })
		if j < 0 && col.Status == inventory.Complete {
			return // The instance no longer exists.
		}
		if j >= 0 && col.Resources[j].Name != "" {
			name, engine, verified = col.Resources[j].Name, col.Resources[j].Config["engine"], true
		}
	}
	if engine != "" && !strings.HasPrefix(strings.ToLower(engine), memberEngines[kind]) {
		return
	}
	member := identity(kind, name)
	claimed := name != "" && (!current || c.observes(member))
	if claimed {
		c.recordOwner(s, member, owner)
	}
	if !claimed || !verified {
		c.unresolve(resourceSlot(owner.State, owner.Address), partial{s, kind, ""})
	}
}

// aggregate records which instances raised a count since the last call. The
// key and ID suffice: other attributes change without affecting the count.
func (c *comparison) aggregate(counted *Report, state int, module, typ, name string, instances []json.RawMessage) {
	unsupported, outside := c.report.Unsupported-counted.Unsupported, c.report.OutOfScope-counted.OutOfScope
	counted.Unsupported, counted.OutOfScope = c.report.Unsupported, c.report.OutOfScope
	if unsupported == 0 && outside == 0 {
		return
	}
	keys := make([]string, len(instances))
	for i, raw := range instances {
		var instance struct {
			Index      json.RawMessage `json:"index_key"`
			Deposed    json.RawMessage `json:"deposed"`
			Attributes struct {
				ID json.RawMessage `json:"id"`
			} `json:"attributes"`
		}
		if json.Unmarshal(raw, &instance) == nil {
			keys[i] = fmt.Sprintf("%q", []json.RawMessage{instance.Index, instance.Deposed, instance.Attributes.ID})
		} else {
			keys[i] = string(raw)
		}
	}
	slices.Sort(keys)
	address := fmt.Sprintf("%q", []string{module, typ, name})
	if unsupported > 0 {
		c.report.Aggregates = append(c.report.Aggregates, Aggregate{"unsupported", state, address, append(keys[:len(keys):len(keys)], strconv.Itoa(unsupported))})
	}
	if outside > 0 {
		c.report.Aggregates = append(c.report.Aggregates, Aggregate{"state_out_of_scope", state, address, append(keys[:len(keys):len(keys)], strconv.Itoa(outside))})
	}
}

func (c *comparison) addState(data []byte, n int) error {
	w := &c.workspaces[n-1]
	current := snapshotScope(&c.snapshot)
	bound := w.bound || w.providers != nil
	_, scanDB := c.coverage["aws_db_instance"]
	_, scanMembers := c.coverage["aws_rds_cluster_instance"]
	var state rawState
	if decodeStrict(data, &state, jsonv2.RejectUnknownMembers(true)) != nil || state.Version != 4 || state.Resources == nil {
		return unsupportedState("expected raw version 4 state with resources")
	}
	if conflicts(w.lineage, state.Lineage) {
		return ambiguousOwnership("state lineage does not match reviewed workspace")
	}
	if state.Lineage != "" {
		if c.lineages[state.Lineage] {
			return ambiguousOwnership("repeated state lineage; supply each state once")
		}
		c.lineages[state.Lineage] = true
	}
	if c.report.LineageIDs == nil {
		c.report.LineageIDs = make([]string, len(c.workspaces))
	}
	if state.Lineage != "" {
		c.report.LineageIDs[n-1] = fmt.Sprintf("%x", sha256.Sum256([]byte(state.Lineage)))
	}
	verified := false
	type object struct{ address, deposed string }
	seen := make(map[object]bool)
	resources := make(map[string]bool)
	keys := make(providerKeys)
	counted := c.report
	for i, r := range state.Resources {
		if c.aggregates && i > 0 {
			prior := &state.Resources[i-1]
			c.aggregate(&counted, n, prior.Module, prior.Type, prior.Name, prior.Instances)
		}
		if (r.Mode != "managed" && r.Mode != "data") || !hcltoken.ValidIdentifier(r.Type) || !hcltoken.ValidIdentifier(r.Name) || r.Instances == nil {
			return unsupportedState("invalid state resource")
		}
		if r.Mode == "data" {
			continue
		}
		typ := canonical(r.Type)
		// A DB-instance-only scan predates direct cluster member support.
		// Do not invent an additional missing collection in that review.
		if r.Type == "aws_rds_cluster_instance" && scanDB && !scanMembers {
			typ = "aws_db_instance"
		}
		legacyRule := bound && r.Type == "aws_security_group_rule" && c.scansGroupRules()
		if legacyRule {
			typ = groupRuleTypes["ingress"] // Each instance names its direction.
		}
		if strings.HasPrefix(r.Type, "awscc_") || r.Type == "aws_cloudcontrolapi_resource" {
			for _, raw := range r.Instances {
				c.recordControl(slot{n, strings.TrimPrefix(r.Module+"."+r.Type+"."+r.Name, ".")}, raw)
			}
		}
		spec, ok := inventory.Lookup(typ)
		if !ok || spec.StateID == nil {
			c.report.Unsupported += len(r.Instances)
			continue
		}
		if spec.Global != (c.snapshot.Region == "global") {
			c.report.OutOfScope += len(r.Instances)
			continue
		}
		base := r.Type + "." + r.Name
		if r.Module != "" {
			base = r.Module + "." + base
		}
		// The report cannot print every key. Count such an object of a later
		// type instead of refusing states that were accepted before.
		mustPrint := originalType(typ) || r.Type == "aws_rds_cluster_instance"
		if mustPrint && !address.MatchString(base) {
			return unsupportedState("unsupported state address")
		}
		if resources[base] {
			return ambiguousOwnership("repeated state resource address")
		}
		resources[base] = true
		unboundCatalog := !bound && !originalType(typ)
		// Even a zero-count resource reserves the destination.
		c.occupied[resourceSlot(n, base)] += max(1, len(r.Instances))
		var config string
		if r.Provider != "" {
			if keys.record(r.Provider) != r.Provider {
				return ambiguousOwnership("unverified AWS provider source")
			}
			if len(r.Instances) == 0 {
				if _, err := w.scopeFor(r.Provider, current); err != nil {
					return err
				}
			}
		}
		for _, raw := range r.Instances {
			var i instance
			if decodeStrict(raw, &i) != nil {
				return unsupportedState("invalid state instance")
			}
			if err := i.resolveProvider(r.Provider, &config, keys); err != nil {
				return err
			}
			s, err := w.scopeFor(i.Provider, current)
			if err != nil {
				return err
			}
			// A cluster member has a direct state ID and can also own the
			// immutable DBI resource observed by an aws_db_instance scan.
			if r.Type == "aws_rds_cluster_instance" {
				a := &i.Attributes
				if a.ID == "" || conflicts(a.Identifier, a.ID) || conflicts(i.Identity.Identifier, a.ID) {
					return ambiguousOwnership("conflicting DB instance identifier")
				}
				a.Identifier = a.ID
				if scanDB {
					a.ID = a.DBIResourceID
					if scanMembers {
						if !i.matches(s, "aws_db_instance", bound, &c.iamPartition) {
							return ambiguousOwnership("missing or conflicting DB instance identity")
						}
						a.ID = a.Identifier
					}
				}
			}
			// A regional provider mapping covers global storage only. Other
			// global types on the same provider require a separate global review.
			if w.storageOnly && s.Region != "global" {
				if service, _ := globalStorageARNParts(typ); service == "" {
					c.report.OutOfScope++
					continue
				}
			}
			if spec.Global && !i.normalizeStorageScope(&s, typ, &c.iamPartition) {
				return ambiguousOwnership("conflicting global storage identity or management region")
			}
			if spec.Global != (s.Region == "global") || !i.matches(s, typ, bound, &c.iamPartition) {
				return ambiguousOwnership("missing or conflicting identity or scope; verify state and --bind")
			}
			typ, types := typ, []string{typ}
			var stateID string
			if legacyRule {
				types, stateID = i.groupRule(raw)
				typ = types[0]
			} else if stateID, err = i.stateKey(raw, typ, s, &c.iamPartition); err != nil {
				return err
			}
			suffix, err := i.suffix()
			addr := base + suffix
			printable := address.MatchString(addr)
			if err != nil || mustPrint && !printable {
				return unsupportedState("unsupported state address")
			}
			owner := Owner{State: n, Workspace: w.label, Address: addr, Provider: i.Provider, Deposed: i.Deposed != "", Tainted: i.Status == "tainted"}
			if i.Status != "" && !owner.Tainted {
				return unsupportedState("unknown state instance status")
			}
			obj := object{owner.Address, i.Deposed}
			if owner.Deposed && !deposedKey.MatchString(i.Deposed) || seen[obj] {
				return unsupportedState("invalid or duplicate state object")
			}
			seen[obj] = true
			if unboundCatalog {
				if _, selected := c.coverage[typ]; selected {
					return ambiguousOwnership("selected catalog type requires --bind or --mapping")
				}
				// Adding a catalog type must not break existing ARN-only
				// reviews or let an unverified instance establish scope.
				c.claimDatabase(r.Type, stateID, &i, owner, false)
				c.report.Unsupported++
				continue
			}
			verified = true
			if i.foreignTopic {
				// ListSubscriptionsByTopic only covers local topics. Neither
				// account has an in-scope claim for this state projection.
				c.report.OutOfScope++
				continue
			}
			if s != current {
				c.report.OutOfScope++
				// A partition has one bucket of a name, so this state is wrong
				// about its scope or owns the observed bucket.
				if typ == "aws_s3_bucket" && inventory.AWSPartition(s.Region) == inventory.AWSPartition(current.Region) && c.observes(identity(typ, stateID)) {
					c.unresolve(resourceSlot(owner.State, owner.Address), partial{current, typ, hint("id", stateID)})
				}
			}
			// Both verified identities belong to the same provider scope.
			// Count the instance once, even when it claims two observations.
			if typ == "aws_rds_cluster_instance" && scanDB {
				c.recordOwner(s, identity("aws_db_instance", i.Attributes.DBIResourceID), owner)
			}
			if typ == "aws_db_instance" && r.Type == typ {
				for _, kind := range databases[1][1:] {
					if _, scanned := c.coverage[kind]; scanned {
						c.claimMember(raw, kind, s, stateID, owner)
					}
				}
			} else if s == current {
				name := stateID
				if r.Type == "aws_rds_cluster_instance" {
					name = i.Attributes.Identifier
				}
				c.claimDatabase(r.Type, name, &i, owner, printable)
			}
			if i.variants != nil {
				if s == current {
					stateID = c.observedVariant(typ, i.Attributes.ID, i.variants)
				} else if validID(typ, stateID) {
					// The other side can look up any of these observations.
					for _, id := range i.variants[1:] {
						c.recordOwner(s, identity(typ, id), owner, i.variants...)
					}
				}
			}
			// Verify provider, scope, address and lifecycle before counting
			// extended state IDs that cannot be joined to the catalog.
			at := resourceSlot(owner.State, owner.Address)
			if !originalType(typ) && (!printable || !validID(typ, stateID)) {
				switch {
				case legacyRule && (s != current || !validID(typ, stateID) || !c.observes(identity(typ, stateID))):
					for _, typ := range types {
						c.unresolve(at, partial{s, typ, ""})
					}
				case validID(typ, stateID) && typ != "aws_lb_target_group_attachment":
					c.unresolve(at, partial{s, typ, hint("id", identity(typ, stateID).id)})
				default:
					c.unresolve(at, i.mayMean(raw, typ, s)...)
				}
				if s == current {
					c.report.Unsupported++
					c.unmatchedState[typ] = true
				}
				continue
			}
			if typ == "aws_ec2_fleet" && listedFleet(raw) {
				if c.listed == nil {
					c.listed = make(map[key]bool)
				}
				c.listed[identity(typ, stateID)] = true
			}
			k := identity(typ, stateID)
			c.recordOwner(s, k, owner, i.variants...)
			if !legacyRule {
				continue
			}
			// The provider finds this ID by comparing rules, and can return
			// an ingress rule for an egress resource.
			if s != current {
				claims := c.report.outside[scopedClaim{s, k}]
				claims[len(claims)-1].byMatch = true
				continue
			}
			if c.guessed == nil {
				c.guessed = make(map[key]bool)
			}
			c.guessed[k] = true
			if !c.observes(k) {
				c.unresolve(at, partial{s, typ, ""})
			}
		}
	}
	if last := len(state.Resources) - 1; c.aggregates && last >= 0 {
		r := &state.Resources[last]
		c.aggregate(&counted, n, r.Module, r.Type, r.Name, r.Instances)
	}
	if !verified && !bound {
		return ambiguousOwnership(fmt.Sprintf("no verifiable scope; supply --bind for state %d", n))
	}
	return nil
}
