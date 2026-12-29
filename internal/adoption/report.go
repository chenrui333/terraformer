// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/sorting"
)

type Owner struct {
	State     int    `json:"state"`
	Workspace string `json:"workspace,omitempty"`
	Address   string `json:"address"`
	Provider  string `json:"provider"`
	Deposed   bool   `json:"deposed,omitempty"`
	Tainted   bool   `json:"tainted,omitempty"`
}

type Finding struct {
	Type        string  `json:"type"`
	Account     string  `json:"account"`
	Service     string  `json:"service"`
	Readiness   string  `json:"readiness"`
	Item        int     `json:"inventory_item,omitempty"`
	Coverage    string  `json:"coverage"`
	Ownership   string  `json:"ownership,omitempty"`
	Status      string  `json:"status"`
	Owners      []Owner `json:"owners,omitempty"`
	TargetState int     `json:"target_state,omitempty"`
	Block       string  `json:"block,omitempty"`
	Withheld    string  `json:"withheld,omitempty"`
	// Note qualifies a proposal that the reviewer has to complete.
	Note string `json:"note,omitempty"`
	// Unresolved marks a row that another state object of this type and scope
	// could mean, without enough evidence to join them. The status, owners and
	// ownership describe only what was proved.
	Unresolved bool `json:"-"`
	id         string
}

// Identity is the remote ID of an object that only state describes. Never
// print it: reports identify such objects by their owners' addresses.
func (f Finding) Identity() string { return f.id }

// Aggregate describes the instances of one state resource that a report only
// counts as unsupported or out of scope.
type Aggregate struct {
	Reason    string
	State     int
	Address   string
	Instances []string
}

type Report struct {
	// LineageIDs are local join keys only, never state addresses or labels.
	LineageIDs  []string    `json:"-"`
	Aggregates  []Aggregate `json:"-"`
	outside     map[scopedClaim][]outsideClaim
	unresolved  map[partial][]slot
	unobserved  []slot    // unmatched claims whose absence a scan cannot prove
	Version     int       `json:"version"`
	Region      string    `json:"region"`
	Summary     []Group   `json:"summary"`
	Findings    []Finding `json:"findings"`
	Unsupported int       `json:"unsupported_instances"`
	OutOfScope  int       `json:"out_of_scope_instances"`
}

type scopedClaim struct {
	scope
	key
}

// Variants list every inventory key that the claim can mean.
type outsideClaim struct {
	slot
	variants []string
	// byMatch means that the provider guessed the recorded ID, so a claim
	// that fits no observation could mean any object of the type.
	byMatch bool
}

// OutsideClaims resolves alias claims against a normalized collection from
// the scope that they name, without exposing state addresses. A claim that
// fits several observations owns none of them, but makes each ambiguous. So
// does a claim that could not be resolved, whoever else owns the observation.
func (r *Report) OutsideClaims(col *inventory.Collection) func(account, region, id string) (states []int, ambiguous bool) {
	if r == nil || len(r.outside)+len(r.unresolved) == 0 {
		return func(string, string, string) ([]int, bool) { return nil, false }
	}
	counts, mayClaim := registrations(col), r.mayClaim(col.Type)
	// As in unresolvedClaims, a permission type may be unknown.
	services := make(map[scopedClaim]bool)
	if col.Type == "aws_vpc_endpoint_service_allowed_principal" {
		for at, claims := range r.outside {
			if at.typ != col.Type {
				continue
			}
			for _, claim := range claims {
				if _, n := observedVariants(col, claim.variants); n == 0 {
					services[scopedClaim{at.scope, serviceOf(at.key)}] = true
				}
			}
		}
	}
	guessed := make(map[scope]bool)
	for at, claims := range r.outside {
		if at.typ == col.Type && slices.ContainsFunc(claims, func(c outsideClaim) bool { return c.byMatch }) {
			if _, n := observedVariants(col, []string{at.id}); n == 0 {
				guessed[at.scope] = true
			}
		}
	}
	return func(account, region, id string) (states []int, ambiguous bool) {
		s, k := scope{Account: account, Region: region}, identity(col.Type, id)
		ambiguous = mayClaim(s, k) || guessed[s] || services[scopedClaim{s, serviceOf(k)}]
		for _, claim := range r.outside[scopedClaim{s, k}] {
			if counts[k] > 1 {
				ambiguous = true
			} else if _, n := observedVariants(col, claim.variants); n > 1 {
				ambiguous = true
			} else {
				states = append(states, claim.state)
			}
		}
		if base, ok := unzoned(k); ok {
			for _, claim := range r.outside[scopedClaim{s, base}] {
				if counts[base] > 1 {
					ambiguous = true
				} else {
					states = append(states, claim.state)
				}
			}
			slices.Sort(states)
		}
		return states, ambiguous
	}
}

// CanonicalID returns the part of an inventory ID that identifies the remote
// object across observations. Every ownership comparison must use it.
func CanonicalID(kind, id string) string { return identity(kind, id).id }

func (r Report) Human(w io.Writer) error {
	var out strings.Builder
	fmt.Fprintf(&out, "Review only. Unsupported instances: %d. Out of scope: %d.\n", r.Unsupported, r.OutOfScope)
	for _, g := range r.Summary {
		fmt.Fprintf(&out, "  %s/%s %s %s", g.Account, g.Region, g.Service, g.Type)
		if g.State != 0 {
			fmt.Fprintf(&out, " state=%d", g.State)
		}
		if g.Workspace != "" {
			fmt.Fprintf(&out, " workspace=%s", g.Workspace)
		}
		if g.Ownership != "" {
			fmt.Fprintf(&out, " ownership=%s", g.Ownership)
		}
		fmt.Fprintf(&out, " readiness=%s status=%s count=%d\n", g.Readiness, g.Status, g.Count)
	}
	for _, f := range r.Findings {
		fmt.Fprint(&out, f.Type)
		if f.Item != 0 {
			fmt.Fprintf(&out, " #%d", f.Item)
		}
		fmt.Fprintf(&out, " %s (account=%s, coverage=%s, readiness=%s", f.Status, f.Account, f.Coverage, f.Readiness)
		if f.Ownership != "" {
			fmt.Fprintf(&out, ", ownership=%s", f.Ownership)
		}
		fmt.Fprintln(&out, ")")
		for _, o := range f.Owners {
			fmt.Fprintf(&out, "  state %d: %s %s", o.State, o.Address, o.Provider)
			if o.Workspace != "" {
				fmt.Fprintf(&out, " workspace=%s", o.Workspace)
			}
			if o.Deposed {
				out.WriteString(" deposed")
			}
			if o.Tainted {
				out.WriteString(" tainted")
			}
			out.WriteByte('\n')
		}
		if f.Withheld != "" {
			fmt.Fprintf(&out, "  withheld: %s\n", f.Withheld)
		}
		if f.Note != "" {
			fmt.Fprintf(&out, "  %s: discovery did not rule out another manager; check for a CloudFormation stack or a controller, such as Crossplane, before using this block\n", f.Note)
		}
		if f.Block != "" {
			fmt.Fprintf(&out, "  review for state %d:\n%s\n", f.TargetState, f.Block)
		}
	}
	_, err := io.WriteString(w, out.String())
	return err
}

type key struct{ typ, id string }

func identity(typ, id string) key {
	switch typ {
	case "aws_iam_role", "aws_iam_user", "aws_iam_group":
		id = strings.ToLower(id)
	case "aws_iam_role_policy_attachment", "aws_iam_user_policy_attachment", "aws_iam_group_policy_attachment":
		name, policy, _ := strings.Cut(id, "/")
		id = strings.ToLower(name) + "/" + policy
	case "aws_iam_role_policy", "aws_iam_user_policy", "aws_iam_group_policy":
		// Role, user and group names ignore case. Inline policy names do not.
		role, policy, _ := strings.Cut(id, ":")
		id = strings.ToLower(role) + ":" + policy
	case "aws_autoscaling_policy":
		// Recreating a policy changes its generated ARN component. The
		// provider still finds the same policy by group and name.
		if prefix, rest, ok := strings.Cut(id, ":scalingPolicy:"); ok {
			_, rest, _ = strings.Cut(rest, ":")
			id = prefix + ":scalingPolicy::" + rest
		}
	case "aws_lb_target_group_attachment":
		// State keeps the configured spelling of an address. AWS returns its own.
		if group, rest, ok := strings.Cut(id, ","); ok {
			target, rest, more := strings.Cut(rest, ",")
			if id = group + "," + canonicalTarget(target); more {
				id += "," + rest
			}
		}
	}
	return key{typ, id}
}

type slot struct {
	state   int
	address string
}

// An unkeyed move may affect an entire module or resource. Reserve
// configuration addresses, not just the concrete instances observed.
func resourceSlot(state int, base string) slot {
	if strings.Contains(base, "[") {
		base = anyKey.ReplaceAllString(base, "")
	}
	return slot{state, base}
}

type comparison struct {
	workspaces     []workspace
	snapshot       inventory.Snapshot
	report         Report
	owners         map[key][]Owner
	unmatchedState map[string]bool
	occupied       map[slot]int
	targets        map[key]slot
	lineages       map[string]bool
	iamPartition   string
	coverage       map[string]string
	aggregates     bool
	listed         map[key]bool      // variants that a complete scan always observes
	guessed        map[key]bool      // owned through an ID that the provider guessed
	controlled     map[string][]slot // names of objects that Cloud Control types own
}

func numbered(raw string, count int) (int, string, error) {
	prefix, value, ok := strings.Cut(raw, ":")
	n, err := strconv.Atoi(prefix)
	if !ok || err != nil || n < 1 || n > count {
		return 0, "", errors.New("expected one-based state number followed by colon")
	}
	return n, value, nil
}

// Compare reads files individually so large raw state blobs need not coexist.
func Compare(path string, states, bindings, targets []string, mapping string) (Report, error) {
	file, err := os.Open(path)
	if err != nil {
		return Report{}, errors.New("cannot read --inventory")
	}
	snapshot, err := inventory.Read(file)
	closeErr := file.Close()
	if err != nil {
		return Report{}, err
	}
	if closeErr != nil {
		return Report{}, errors.New("cannot read --inventory")
	}
	return CompareSnapshot(snapshot, states, bindings, targets, mapping)
}

// CompareSnapshot compares an already validated, normalized snapshot without
// reopening its source or mutating the caller's collections.
func CompareSnapshot(snapshot inventory.Snapshot, states, bindings, targets []string, mapping string) (Report, error) {
	var inputs StateInputs
	return inputs.Compare(snapshot, states, bindings, targets, mapping)
}

// StateInputs guards independent reviews against reuse of the same file or
// state lineage. Use a fresh zero value for each migration assessment.
type StateInputs struct {
	// Aggregates requests Report.Aggregates, which contain state addresses.
	Aggregates bool

	files    []os.FileInfo
	lineages map[string]bool
}

// Compare scopes owners and bindings to this side only.
func (inputs *StateInputs) Compare(snapshot inventory.Snapshot, states, bindings, targets []string, mapping string) (Report, error) {
	if inputs.lineages == nil {
		inputs.lineages = make(map[string]bool)
	}
	if snapshot.Provider != "aws" {
		return Report{}, errors.New("invalid or unsupported AWS inventory")
	}
	c := comparison{
		snapshot:       snapshot,
		coverage:       make(map[string]string, len(snapshot.Collections)),
		workspaces:     make([]workspace, len(states)),
		owners:         make(map[key][]Owner),
		unmatchedState: make(map[string]bool),
		occupied:       make(map[slot]int),
		targets:        make(map[key]slot),
		lineages:       inputs.lineages,
		aggregates:     inputs.Aggregates,
		report:         Report{Version: 1, Findings: []Finding{}},
	}
	s := &c.snapshot
	if s.Version == inventory.Version2 {
		c.iamPartition = s.Provenance.Partition
	}
	for _, col := range s.Collections {
		c.coverage[col.Type] = col.Status
	}
	if len(states) == 0 {
		return Report{}, errors.New("at least one --state is required")
	}
	if mapping != "" {
		if len(bindings) > 0 {
			return Report{}, invalidMapping("use --mapping or --bind, not both")
		}
		if err := readMapping(mapping, c.workspaces, s); err != nil {
			return Report{}, err
		}
	}
	for _, b := range bindings {
		n, scope, err := numbered(b, len(states))
		if err != nil || c.workspaces[n-1].bound || scope != "aws:"+s.Account+":"+s.Region {
			return Report{}, ambiguousOwnership("expected unique --bind NUMBER:aws:ACCOUNT:REGION matching inventory")
		}
		c.workspaces[n-1].bound = true
	}
	for i, path := range states {
		if err := c.readState(path, i+1, inputs); err != nil {
			return Report{}, fmt.Errorf("state %d: %w", i+1, err)
		}
	}
	for _, raw := range targets {
		n, spec, err := numbered(raw, len(states))
		addr, id, ok := strings.Cut(spec, "=")
		parts := address.FindStringSubmatch(addr)
		if err != nil || !ok || parts == nil || !validID(parts[2], id) {
			return Report{}, errors.New("expected --target NUMBER:ADDRESS=INVENTORY_ID")
		}
		k := identity(parts[2], id)
		base := resourceSlot(n, parts[1])
		if c.targets[k].state != 0 || c.occupied[base] != 0 {
			return Report{}, ambiguousOwnership("duplicate identity or occupied target resource")
		}
		c.targets[k] = slot{n, addr}
		c.occupied[base]++
	}
	if err := c.reconcile(); err != nil {
		return Report{}, err
	}
	c.report.summarize(snapshotScope(s))
	return c.report, nil
}

// Compare the opened files, not their supplied paths: hard links and symlinks
// must not turn one lineage-less state into multiple independent workspaces.
func (c *comparison) readState(path string, n int, inputs *StateInputs) error {
	file, err := os.Open(path)
	if err != nil {
		return errors.New("cannot read state")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("expected a local state file")
	}
	for _, other := range inputs.files {
		if os.SameFile(info, other) {
			return ambiguousOwnership("repeated state file; supply each state once")
		}
	}
	inputs.files = append(inputs.files, info)
	data, err := io.ReadAll(file)
	if err != nil {
		return errors.New("cannot read state")
	}
	return c.addState(data, n)
}

func (c *comparison) reconcile() error {
	unmatchedInventory := map[string]bool{}
	rows := 0
	for _, col := range c.snapshot.Collections {
		rows += len(col.Resources) + 1
	}
	seen := make(map[key]bool, rows)
	// Leave room for objects that only state describes. They are usually few.
	c.report.Findings = slices.Grow(c.report.Findings, rows+rows/8)
	for _, col := range c.snapshot.Collections {
		spec, _ := inventory.Lookup(col.Type) // Normalize verified the type and scope.
		if spec.StateID == nil {
			c.report.Unsupported += len(col.Resources)
			c.report.Findings = append(c.report.Findings, Finding{Type: col.Type, Coverage: col.Status, Status: "unsupported"})
			continue
		}
		if col.Status != inventory.Complete {
			c.report.Findings = append(c.report.Findings, Finding{Type: col.Type, Coverage: col.Status, Status: col.Status})
		}
		counts := registrations(&col)
		c.controlClaims(&col)
		unresolved := c.unresolvedClaims(&col, counts)
		for i, r := range col.Resources {
			k := identity(col.Type, r.ID)
			// ListPolicies includes AWS-managed policies. Their ARN owner is
			// the literal "aws", never the numeric account doing the scan.
			if col.Type == "aws_iam_policy" && strings.Contains(r.ID, ":iam::aws:policy/") {
				if r.OwnerAccount != "" || r.Ownership != "external" {
					return ambiguousOwnership("conflicting AWS-managed policy ownership")
				}
				r.OwnerAccount = "aws"
			}
			s := snapshotScope(&c.snapshot)
			// Subscription ARN scope is the listed topic, not its subscriber.
			if r.OwnerAccount != "" && col.Type != "aws_sns_topic_subscription" {
				s.Account = r.OwnerAccount
			}
			switch col.Type {
			case "aws_iam_role_policy_attachment", "aws_iam_user_policy_attachment", "aws_iam_group_policy_attachment":
				_, policy, _ := strings.Cut(r.ID, "/")
				if strings.HasPrefix(policy, "arn:") && !s.acceptPolicy(policy, &c.iamPartition) {
					return ambiguousOwnership("conflicting attachment policy scope")
				}
			}
			if !s.acceptID(r.ID, &c.iamPartition) || seen[k] {
				return ambiguousOwnership("invalid or ambiguous inventory identity")
			}
			seen[k] = true
			r = proveOwner(col.Type, r, &c.snapshot)
			f := Finding{Type: col.Type, Item: i + 1, Coverage: col.Status, Ownership: ownership(col.Type, r), Account: r.OwnerAccount}
			if r.OwnerAccount == "" && slices.Contains(r.Evidence, "foreign-account") {
				return ambiguousOwnership("foreign-account evidence requires an explicit owner account; rescan with this version")
			}
			if !validID(col.Type, r.ID) {
				if originalType(col.Type) {
					return ambiguousOwnership("invalid or ambiguous inventory identity")
				}
				// A legacy ID may be a different spelling of an observed
				// state object. Do not infer absence from a failed join.
				c.report.Unsupported++
				unmatchedInventory[col.Type] = true
				f.Status = "unsupported"
			} else {
				if r.OwnerAccount == "" {
					f.Owners = c.claim(k, counts)
				}
				f.classify()
				f.Unresolved = r.OwnerAccount == "" && unresolved(k)
				if f.Status == "unmanaged" && f.Unresolved {
					f.Status = "unsupported"
				}
			}
			if t, ok := c.targets[k]; ok {
				w := &c.workspaces[t.state-1]
				if canImport, _ := ProposalEligibility(col.Type); canImport && !originalType(col.Type) && !w.bound && w.providers == nil {
					return ambiguousOwnership("catalog target requires --bind or --mapping")
				}
				if c.unmatchedState[col.Type] {
					f.TargetState = t.state
					f.Withheld = "ambiguous_state_ownership"
				} else {
					f.suggest(t, r, &c.snapshot, c.occupied, w.mixed)
				}
				delete(c.targets, k)
			}
			c.report.Findings = append(c.report.Findings, f)
		}
	}
	if len(c.targets) > 0 {
		return errors.New("target does not identify an inventory object")
	}
	// State-only identities stay private. Addresses are enough to investigate.
	remaining := make([]Finding, 0, len(c.owners))
	for k, owners := range c.owners {
		f := Finding{Type: k.typ, id: k.id, Owners: owners, Coverage: c.coverage[k.typ]}
		if f.Coverage == "" {
			f.Coverage = "unsupported"
		}
		f.classify()
		if f.Status == "absent" {
			switch {
			case positiveMatchOnly(k.typ) && !c.listed[k] || c.guessed[k]:
				c.report.Unsupported += len(owners)
				f.Status = "unsupported"
			case unmatchedInventory[k.typ]:
				f.Status = "unsupported"
			}
		}
		if f.Status == "unsupported" && c.coverage[k.typ] != "" {
			for _, o := range owners {
				c.report.unobserved = append(c.report.unobserved, resourceSlot(o.State, o.Address))
			}
		}
		remaining = append(remaining, f)
	}
	sorting.Func(remaining, func(a, b Finding) int {
		x, y := a.Owners[0], b.Owners[0]
		return cmp.Or(cmp.Compare(x.State, y.State), cmp.Compare(x.Address, y.Address), cmp.Compare(a.Status, b.Status), cmp.Compare(a.Type, b.Type))
	})
	c.report.Findings = append(c.report.Findings, remaining...)
	return nil
}

// Metadata can veto adoption, but never establish ownership or a destination.
func ownership(typ string, r inventory.Resource) string {
	if r.Ownership != "account" {
		return r.Ownership
	}
	for _, code := range r.Evidence {
		if code != "caller-account" && code != inventory.TagsInspected && code != inventory.StacksInspected {
			return "unknown"
		}
	}
	// Early snapshots of the original types have no evidence at all.
	if len(r.Evidence) != 0 && !callerProven(r) {
		return "unknown"
	}
	for _, link := range r.Links {
		if link.Relation == "managed-by" {
			return "external"
		}
	}
	switch typ {
	case "aws_iam_role":
		path := r.Config["path"]
		// CloudFormation creates the last one for service-managed stack sets.
		if strings.HasPrefix(path, "/aws-service-role/") || strings.HasPrefix(path, "/aws-reserved/") || strings.HasPrefix(r.ID, "AWSServiceRoleFor") || strings.HasPrefix(r.ID, "AWSReservedSSO_") || strings.HasPrefix(r.ID, "stacksets-exec-") {
			return "external"
		}
	case "aws_kms_alias":
		if strings.HasPrefix(r.ID, "alias/aws/") {
			return "external"
		}
		if !callerProven(r) || len(r.ID) > 256 || conflicts(r.Name, r.ID) || !validID("aws_kms_key", r.Config["target_key_id"]) {
			return "unknown"
		}
	case "aws_eks_pod_identity_association":
		cluster, _, _ := strings.Cut(r.ID, ",")
		if !callerProven(r) || r.Config["cluster_name"] != cluster {
			return "unknown"
		}
		for _, link := range r.Links {
			if link.Type == "aws_eks_addon" {
				return "external"
			}
			if link.Relation == "cluster" && (link.Type != "aws_eks_cluster" || link.ID != cluster) {
				return "unknown"
			}
		}
	case "aws_vpc_endpoint_service_allowed_principal", "aws_lb_target_group_attachment":
		// The parent service can grant the same principal inline. ECS, Auto
		// Scaling and controllers can register the same target.
		return "unknown"
	case "aws_security_group":
		// The Kubernetes cloud provider and EMR create and edit the others,
		// without a tag that tells them from a group of the user.
		if r.Name == "default" || strings.HasPrefix(r.Name, "k8s-elb-") || strings.HasPrefix(r.Name, "ElasticMapReduce-") {
			return "external"
		}
	case "aws_db_instance", "aws_rds_cluster":
		engine := strings.ToLower(r.Config["engine"])
		if typ == "aws_db_instance" && (len(r.Dependencies) > 0 || strings.HasPrefix(engine, "aurora")) || strings.HasPrefix(engine, "docdb") || strings.HasPrefix(engine, "neptune") {
			return "external"
		}
	}
	return "account"
}

func (f *Finding) classify() {
	active := 0
	for _, o := range f.Owners {
		if !o.Deposed {
			active++
		}
	}
	switch {
	case active > 1:
		f.Status = "duplicate_owners"
	case active == 0 && len(f.Owners) > 0:
		f.Status = "deposed"
	case f.Item == 0 && f.Coverage == inventory.Complete:
		f.Status = "absent"
	case f.Coverage != inventory.Complete:
		f.Status = f.Coverage
	case active == 1:
		f.Status = "managed"
	case f.Ownership == "external":
		f.Status = "controller_or_external"
	case f.Ownership == "unknown":
		f.Status = "unknown_ownership"
	default:
		f.Status = "unmanaged"
	}
}

// Some list responses never include tags, and only a scan with
// --inspect-managers reads the CloudFormation stacks.
const managerUnverified = "manager_unverified"

func (f *Finding) suggest(t slot, r inventory.Resource, s *inventory.Snapshot, occupied map[slot]int, mixed bool) {
	f.TargetState = t.state
	defer func() {
		// A move keeps the owner, so a manager without a sign matters only for imports.
		if f.Block != "" && (!managersInspected(r) || f.Status == "unmanaged" && untaggedType(f.Type)) {
			f.Note = managerUnverified
		}
	}()
	canImport, canMove := ProposalEligibility(f.Type)
	switch {
	case f.Account != "":
		f.Withheld = "foreign_owner"
	case mixed:
		f.Withheld = "ambiguous_destination_scope"
	case !canMove && !canImport || !reviewable(f.Type, r):
		f.Withheld = "state_matching_only"
	case f.Ownership != "account" || f.Coverage != inventory.Complete || !verifiedTarget(f.Type, r, s):
		f.Withheld = "unverified_ownership_or_coverage"
	case f.Unresolved:
		// Another state object can mean this one, even beside a proved owner.
		f.Withheld = "ambiguous_state_ownership"
	case f.Status == "unmanaged":
		// DbiResourceId is a state key, not proof of the current DB identifier.
		if !canImport {
			f.Withheld = "unproven_import_id"
			return
		}
		warning := ""
		if untaggedType(f.Type) {
			warning = "  # manager_unverified: Crossplane or eksctl can manage this object without a tag.\n"
		}
		f.Block = fmt.Sprintf("import {\n%s  to = %s\n  id = %q\n}", warning, t.address, importID(f.Type, r.ID))
	case canMove && f.Status == "managed" && len(f.Owners) == 1:
		o := f.Owners[0]
		source := address.FindStringSubmatch(o.Address)
		switch {
		case o.State != t.state:
			f.Withheld = "cross_state_move"
		case o.Tainted:
			f.Withheld = "tainted_source"
		case source[2] != f.Type:
			f.Withheld = "different_resource_type"
		case occupied[resourceSlot(o.State, source[1])] != 1:
			f.Withheld = "source_has_siblings"
		default:
			f.Block = fmt.Sprintf("moved {\n  from = %s\n  to   = %s\n}", o.Address, t.address)
		}
	default:
		f.Withheld = "ambiguous_state_ownership"
	}
}
