// SPDX-License-Identifier: Apache-2.0

package assurance

import (
	"cmp"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"iter"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/migration"
	"github.com/chenrui333/terraformer/internal/sorting"
)

// Plan orders the review of what still has to move, and lists what holds back
// the retirement of the source. It proposes; it never permits anything.
type Plan struct {
	Before *Tally `json:"before"` // nil unless a previous review was compared
	Now    Tally  `json:"now"`
	// False if missing, old or contradictory evidence can hide dependencies.
	EvidenceComplete bool `json:"evidence_complete"`
	// Whether a difference between the two tallies can mean progress.
	Comparable bool `json:"comparable"`

	// Only verified dependencies decide waves, groups and sets.
	Waves    []Wave     `json:"waves"`
	Groups   []Group    `json:"groups"`          // without finished ones, unless resources are listed
	Finished int        `json:"finished_groups"` // groups with nothing left to move
	Together []Together `json:"move_together"`
	// Inferred dependencies that would change the order, and a count of others.
	Inferred []Guess     `json:"inferred_dependencies"`
	Omitted  int         `json:"omitted_inferred_dependencies"` // too many to list
	Idle     []TypePairs `json:"other_inferred_dependencies"`

	VerifiedBoundary []Boundary `json:"verified_boundary_dependencies"`
	InferredBoundary []Boundary `json:"inferred_boundary_dependencies"`

	Coordination []Reason    `json:"manual_coordination"`
	Retirement   []Reason    `json:"retirement_blockers"`
	Conditions   []Condition `json:"retirement_conditions"`
	NotVisible   []Blind     `json:"not_visible"`
	Ownership    *[]Transfer `json:"ownership_changes"` // nil unless compared

	Explanations []Explanation `json:"explanations"`
	Resources    Resources     `json:"resources,omitzero"` // only on request
}

// Tally counts source resources.
type Tally struct {
	Resources         int `json:"resources"`
	SourceManaged     int `json:"source_managed"`
	DestinationOwned  int `json:"destination_owned"`
	Remaining         int `json:"remaining"`
	Stays             int `json:"stays"`
	External          int `json:"external"`
	Shared            int `json:"shared"`
	Unowned           int `json:"unowned"`
	OwnerUnknown      int `json:"owner_unknown"`
	NeedsCoordination int `json:"needs_coordination"`
	RetirementBlocked int `json:"retirement_blocked"`
}

type Wave struct {
	Wave              int `json:"wave"`
	Resources         int `json:"resources"`
	NeedsCoordination int `json:"needs_coordination"`
	// Resources whose wave would differ if every inferred dependency were real.
	Unconfirmed int         `json:"unconfirmed"`
	Types       []TypeCount `json:"types"`
}

type TypeCount struct {
	Type  string `json:"type"`
	Count int    `json:"count"`
}

// Group needs no other group. Shared prerequisites belong to none.
type Group struct {
	Group             int `json:"group"`
	Resources         int `json:"resources"`
	Remaining         int `json:"remaining"`
	NeedsCoordination int `json:"needs_coordination"`
	LastWave          int `json:"last_wave"`
	// Inferred dependencies that would connect it to another group.
	InferredLinks int `json:"inferred_links"`
	// What a review of the move would find first.
	Review string `json:"review"`
}

// A group is as far along as its worst resource left to move, including what
// that one needs from outside the group.
const (
	GroupFinished     = "nothing_left"
	GroupUnverified   = "evidence_missing"
	GroupFindings     = "open_findings"
	GroupCoordination = "needs_coordination"
	GroupReviewable   = "reviewable"
)

// Condition is something that must hold before the source can be retired.
type Condition struct {
	Code   string `json:"code"`
	Result string `json:"result"` // met, not_met or unknown
	Count  int    `json:"count"`  // source resources that stand against it
}

// Blind names something that no inventory or state shows about the source
// resources of some services.
type Blind struct {
	Code  string `json:"code"`
	Count int    `json:"count"`
}

type Together struct {
	Set   int   `json:"set"`
	Wave  int   `json:"wave,omitempty"`
	Nodes []int `json:"nodes"`
}

// Guess is an inferred dependency between two source nodes.
type Guess struct {
	From     int    `json:"from"`
	FromType string `json:"from_type,omitempty"`
	To       int    `json:"to"`
	ToType   string `json:"to_type,omitempty"`
	Effect   string `json:"if_confirmed"`
}

// TypePairs counts dependencies between two resource types.
type TypePairs struct {
	From  string `json:"from_type,omitempty"`
	To    string `json:"to_type,omitempty"`
	Count int    `json:"count"`
}

// Boundary counts dependencies on something that does not move along.
type Boundary struct {
	Side         string `json:"side"` // of the resource that needs the other
	Kind         string `json:"kind"`
	From         string `json:"from_type,omitempty"`
	To           string `json:"to_type,omitempty"`
	CrossAccount bool   `json:"cross_account"`
	Count        int    `json:"count"`
}

type Reason struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

type Transfer struct {
	Side   string `json:"side"`
	Node   int    `json:"node"`
	Type   string `json:"type,omitempty"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// Resource is one source resource of the plan.
type Resource struct {
	Node    int    `json:"node"`
	Type    string `json:"type,omitempty"`
	Service string `json:"service,omitempty"`
	Owner   string `json:"owner"`
	Status  string `json:"status"`
	Shared  bool   `json:"shared,omitempty"`
	Group   int    `json:"group,omitempty"`
	Wave    int    `json:"wave,omitempty"`
	// Present if inferred dependencies would change the wave.
	WaveIfConfirmed int `json:"wave_if_confirmed,omitempty"`
	// The node of the wave before that this one waits for.
	WaitsFor     int      `json:"waits_for,omitempty"`
	Set          int      `json:"set,omitempty"`
	NeededBy     int      `json:"needed_by,omitempty"`
	Counterpart  int      `json:"destination_node,omitempty"`
	Coordination []string `json:"manual_coordination,omitempty"`
	Retirement   []string `json:"retirement_blockers,omitempty"`
}

// Resources reads the review instead of copying it: a large one would
// otherwise need several times the memory of its sequence.
type Resources struct {
	nodes []migration.Node
	steps []migration.Step
	lost  map[int]bool // resources whose owner went missing
}

func (r Resources) IsZero() bool { return r.steps == nil }

func (r Resources) All() iter.Seq[Resource] {
	return func(yield func(Resource) bool) {
		names := make(map[migration.Codes][]string)
		reasons := func(codes migration.Codes) []string {
			list, ok := names[codes]
			if !ok {
				list = codeNames(codes)
				names[codes] = list
			}
			return list
		}
		for i := range r.steps {
			n, step := &r.nodes[i], &r.steps[i]
			if step.Status == migration.Outside {
				continue
			}
			kind, service := describe(n)
			row := Resource{Node: n.Number, Type: kind, Service: service, Owner: ownerOf(n, step, r.lost), Status: statusNames[step.Status],
				Shared: step.Shared, Group: int(step.Group), Wave: int(step.Wave), WaitsFor: int(step.After), Set: int(step.Together),
				NeededBy: n.Dependents, Counterpart: int(step.Counterpart),
				Coordination: reasons(step.Coordinate), Retirement: reasons(step.Retirement)}
			if step.Confirmed != step.Wave {
				row.WaveIfConfirmed = int(step.Confirmed)
			}
			if !yield(row) {
				return
			}
		}
	}
}

// MarshalJSONTo writes an ordinary array of Resource objects.
func (r Resources) MarshalJSONTo(enc *jsontext.Encoder) error {
	if err := enc.WriteToken(jsontext.BeginArray); err != nil {
		return err
	}
	for row := range r.All() {
		if err := jsonv2.MarshalEncode(enc, &row); err != nil {
			return err
		}
	}
	return enc.WriteToken(jsontext.EndArray)
}

var statusNames = [...]string{
	migration.Outside: "outside", migration.Remaining: "remaining", migration.DestinationOwned: "destination_owned",
	migration.Stays: "stays", migration.External: "external",
}

// planCodes explains the reasons of a plan, in the order of their bits.
var planCodes = [...]Explanation{
	{Code: "moves_together",
		Meaning: "It needs a resource that also needs it. No order separates them.",
		Action:  "Plan the whole set as one step."},
	{Code: "inferred_prerequisite",
		Meaning: "It may need another resource. That was guessed from a reference and did not decide its wave.",
		Action:  "Confirm or rule out the dependency. If it would change the order, the list of inferred dependencies says how."},
	{Code: "unresolved_prerequisite",
		Meaning: "It needs something that no supplied inventory contains.",
		Action:  "Add an inventory that covers it under context, or find out by hand who provides it in the destination."},
	{Code: "outside_prerequisite",
		Meaning: "It needs something that does not move with it.",
		Action:  "Agree with the owner of that resource how the moved one reaches it."},
	{Code: "outside_consumer",
		Meaning: "Something that does not move with it needs it.",
		Action:  "Tell the owner of that consumer before anything changes."},
	{Code: "unclear_owner",
		Meaning: "The evidence does not show exactly one source owner.",
		Action:  "Find the state, controller or team that manages it, and remove wrong claims."},
	{Code: "recorded_decision",
		Meaning: "An active decision covers it.",
		Action:  "Ask the owner of the decision. End the decision first if it no longer applies."},
	{Code: "replacement_not_observed",
		Meaning: "The scans do not show whether the destination already has a replacement.",
		Action:  "Scan its type again on both sides. Do not create it a second time."},
	{Code: "no_replacement",
		Meaning: "No mapped destination resource replaces it.",
		Action:  "Create the replacement and add the pair to mapping, or have its owner confirm that none is needed."},
	{Code: "replacement_not_owned",
		Meaning: "A replacement exists, but the evidence does not show that one destination state owns it.",
		Action:  "Supply the destination states, or bring the replacement under one of them."},
	{Code: "replacement_has_findings",
		Meaning: "The replacement, or its comparison with this resource, has open findings.",
		Action:  "Resolve the blockers of both nodes."},
	{Code: "owned_by_destination",
		Meaning: "A destination state claims this very resource. Deleting it would delete what that state manages.",
		Action:  "Do not delete it, and do not create it again. If a source state claims it too, find out which claim is right and remove the other one."},
	{Code: "needed_by_source",
		Meaning: "A source resource needs it.",
		Action:  "Retire that consumer first."},
	{Code: "needed_by_destination",
		Meaning: "A destination resource still needs it.",
		Action:  "Point that resource to the replacement first."},
	{Code: "needed_outside",
		Meaning: "A resource of another owner or from a context inventory needs it.",
		Action:  "Ask the owner of that consumer."},
	{Code: "possibly_needed",
		Meaning: "Something may need it. That was only guessed from a reference.",
		Action:  "Confirm or rule out the dependency."},
	{Code: "needed_by_kept",
		Meaning: "A resource that a decision keeps needs it, directly or through others.",
		Action:  "Keep it for as long as that decision applies. Without its key, for example, a kept backup cannot be read."},
}

// conditions turn the reasons above into what a person has to check off.
var conditions = []struct {
	code  string
	codes migration.Codes
	text  string
}{
	{"replaced_and_owned", migration.NoReplacement | migration.ReplacementUnseen | migration.ReplacementNotOwned | migration.ReplacementFindings,
		"Every resource that does not stay has a replacement with one owner and no open findings"},
	{"one_source_owner", migration.UnclearOwner, "Every resource has exactly one clear owner"},
	{"not_claimed_by_destination", migration.OwnedByDestination, "No destination state claims a resource of the source"},
	{"not_needed_elsewhere", migration.NeededByDestination | migration.NeededOutside | migration.PossiblyNeeded, "Nothing outside the source needs it"},
	{"no_decision", migration.RecordedDecision | migration.NeededByKept, "No recorded decision keeps a resource, or something that it needs"},
}

const (
	Met    = "met"
	NotMet = "not_met" // or Unknown, if missing evidence can hide something
)

// blindSpots lists what no scan or state shows, by the services it matters for.
var blindSpots = []struct{ code, services, text string }{
	{"clients", " alb dynamodb ecs efs eks elasticache lambda msk opensearch rds secretsmanager sns sqs ssm ",
		"which applications still connect or call"},
	{"permissions", " backup ecr iam kms lambda s3 secretsmanager sns sqs ",
		"what policies, trust conditions and grants allow, and which other accounts rely on that"},
	{"data", " backup dynamodb efs elasticache logs msk opensearch rds s3 ",
		"whether both sides hold the same data, objects and recovery points"},
	{"encrypted_data", " kms ", "what else the keys encrypt, such as backups and objects"},
	{"name_resolution", " route53 route53_resolver ", "where the registrar and the parent zone point, and which old answers are still cached"},
	{"traffic", " eip igw nat networkfirewall route_table sg subnet transit_gateway vpc vpc_endpoint vpc_endpoint_service vpc_peering vpn_gateway ",
		"whether traffic still flows, and what is connected outside AWS"},
}

func codeNames(codes migration.Codes) []string {
	var list []string
	for i := range planCodes {
		if codes&(1<<i) != 0 {
			list = append(list, planCodes[i].Code)
		}
	}
	return list
}

// explainPlan never advises to create what missing evidence may still show, or
// what already exists because both sides are the same account and region.
func explainPlan(current *migration.Report, lost migration.Lost) [len(planCodes)]Explanation {
	codes := planCodes
	action := ""
	if x, y := current.Observation, current.Destination.Observation; x != nil && y != nil && x.Account == y.Account && x.Region == y.Region {
		action = "If only its workspace changes, bring it under the new one and do not create it again. Otherwise create the replacement and add the pair to mapping."
	}
	if lost.Any() || lost.Unlisted {
		action = "List the missing inventories and states of the previous review first. One of them may already have the replacement."
	}
	for i := range codes {
		if action != "" && codes[i].Code == "no_replacement" {
			codes[i].Action = action
		}
	}
	return codes
}

// ownerOf takes the step of a source node, and none for the destination.
func ownerOf(n *migration.Node, step *migration.Step, lost map[int]bool) string {
	switch {
	case lost[n.Number]:
		return "unknown"
	case step == nil:
		return n.Owner(true)
	}
	return step.Owner(n)
}

func tally(nodes []migration.Node, s *migration.Sequence, lost map[int]bool) Tally {
	var t Tally
	for i := range s.Steps {
		step := &s.Steps[i]
		if step.Status == migration.Outside {
			continue
		}
		t.Resources++
		switch step.Status {
		case migration.Remaining:
			t.Remaining++
		case migration.DestinationOwned:
			t.DestinationOwned++
		case migration.Stays:
			t.Stays++
		case migration.External:
			t.External++
		}
		if len(nodes[i].States) > 0 {
			t.SourceManaged++
		}
		switch ownerOf(&nodes[i], step, lost) {
		case "none":
			t.Unowned++
		case "unknown":
			t.OwnerUnknown++
		}
		if step.Shared {
			t.Shared++
		}
		if step.Coordinate != 0 {
			t.NeedsCoordination++
		}
		if step.Retirement != 0 {
			t.RetirementBlocked++
		}
	}
	return t
}

// sequence copies the candidate order without its identities.
func (r *Report) sequence(in *Input) {
	p := &r.Plan
	nodes, s := in.Current.Nodes, &in.Sequence
	p.EvidenceComplete = in.Current.ExitCode != 3 && r.outdated == 0 && !in.Progress.Lost.Any()
	p.Waves, p.Groups = make([]Wave, s.Waves), make([]Group, s.Groups)
	p.Together, p.Inferred = []Together{}, make([]Guess, 0, len(s.Inferences))
	p.VerifiedBoundary, p.InferredBoundary = []Boundary{}, []Boundary{}
	p.Coordination, p.Retirement, p.Explanations = []Reason{}, []Reason{}, []Explanation{}
	p.Conditions, p.NotVisible = []Condition{}, []Blind{}
	if in.Resources {
		p.Resources = Resources{nodes, s.Steps, in.Progress.Lost.Owners[0]}
	}
	p.Omitted = s.Omitted
	p.Now = tally(nodes, s, in.Progress.Lost.Owners[0])
	for i := range p.Waves {
		p.Waves[i].Wave = i + 1
	}
	for i := range p.Groups {
		p.Groups[i].Group = i + 1
		if i < len(s.Links) {
			p.Groups[i].InferredLinks = int(s.Links[i])
		}
	}
	types := make([]map[string]int, s.Waves)
	against := make([]int, len(conditions))
	unseen := make([]int, len(blindSpots))
	concerns := make([]migration.Concern, s.Groups)
	// Another type can hold a dependency that a gap in its scan hides.
	gaps := r.outdated > 0 || in.Progress.Lost.Any() || slices.ContainsFunc(r.Evidence.Coverage, func(c Coverage) bool { return c.Side == "source" })
	var coordination, retirement [len(planCodes)]int
	for i := range s.Steps {
		step := &s.Steps[i]
		kind, service := describe(&nodes[i])
		for j := range conditions {
			if step.Retirement&conditions[j].codes != 0 {
				against[j]++
			}
		}
		// Roles of a regional review come from a context, which is never compared.
		if step.Status != migration.Outside && step.Status != migration.External || service == "iam" && nodes[i].Stage > 0 {
			for j := range blindSpots {
				if strings.Contains(blindSpots[j].services, " "+service+" ") {
					unseen[j]++
				}
			}
		}
		coordinated := 0
		if step.Coordinate != 0 {
			coordinated = 1
		}
		if step.Wave != 0 {
			w := &p.Waves[step.Wave-1]
			w.Resources++
			w.NeedsCoordination += coordinated
			if step.Confirmed != step.Wave {
				w.Unconfirmed++
			}
			if types[step.Wave-1] == nil {
				types[step.Wave-1] = make(map[string]int)
			}
			types[step.Wave-1][kind]++
		}
		if step.Group != 0 {
			g := &p.Groups[step.Group-1]
			g.Resources++
			g.NeedsCoordination += coordinated
			if step.Wave != 0 {
				g.Remaining++
				g.LastWave = max(g.LastWave, int(step.Wave))
				concerns[step.Group-1] |= step.Inherited
			}
		}
		if set := int(step.Together); set != 0 {
			if set > len(p.Together) {
				p.Together = append(p.Together, Together{Set: set})
			}
			t := &p.Together[set-1]
			t.Nodes = append(t.Nodes, nodes[i].Number)
			t.Wave = max(t.Wave, int(step.Wave))
		}
		for bit := range planCodes {
			coordination[bit] += int(step.Coordinate >> bit & 1)
			retirement[bit] += int(step.Retirement >> bit & 1)
		}
	}
	for i, counts := range types {
		p.Waves[i].Types = make([]TypeCount, 0, len(counts))
		for kind, n := range counts {
			p.Waves[i].Types = append(p.Waves[i].Types, TypeCount{kind, n})
		}
		sorting.Func(p.Waves[i].Types, func(a, b TypeCount) int {
			return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Type, b.Type))
		})
	}
	for bit, e := range explainPlan(&in.Current, in.Progress.Lost) {
		if coordination[bit]+retirement[bit] == 0 {
			continue
		}
		if coordination[bit] > 0 {
			p.Coordination = append(p.Coordination, Reason{e.Code, coordination[bit]})
		}
		if retirement[bit] > 0 {
			p.Retirement = append(p.Retirement, Reason{e.Code, retirement[bit]})
		}
		e.Sides = []string{"source"}
		p.Explanations = append(p.Explanations, e)
	}
	// A large source has many groups of one resource that has already moved.
	open := []Group{}
	for i := range p.Groups {
		g := &p.Groups[i]
		switch {
		case g.Remaining == 0:
			g.Review = GroupFinished
			continue
		case gaps || concerns[i]&migration.Unverified != 0:
			g.Review = GroupUnverified
		case concerns[i]&migration.OpenFindings != 0:
			g.Review = GroupFindings
		case g.NeedsCoordination > 0 || g.InferredLinks > 0 || concerns[i] != 0:
			g.Review = GroupCoordination
		default:
			g.Review = GroupReviewable
		}
		open = append(open, *g)
	}
	condition := func(code string, count int, holds bool) {
		c := Condition{code, Met, count}
		switch {
		case !holds:
			c.Result = NotMet
		case !p.EvidenceComplete:
			c.Result = Unknown
		}
		p.Conditions = append(p.Conditions, c)
	}
	condition("evidence_complete", 0, p.EvidenceComplete)
	condition("nothing_left_to_move", p.Now.Remaining, p.Now.Remaining == 0)
	for j, c := range conditions {
		condition(c.code, against[j], against[j] == 0)
	}
	for j, b := range blindSpots {
		if unseen[j] > 0 {
			p.NotVisible = append(p.NotVisible, Blind{b.code, unseen[j]})
		}
	}
	p.Finished = len(p.Groups) - len(open)
	if !in.Resources {
		p.Groups = open
	}
	// Numbers of a review that this command built are positions.
	for _, g := range s.Inferences {
		from, to := g.From-1, g.To-1
		row := Guess{From: int(g.From), To: int(g.To), Effect: string(g.Effect)}
		row.FromType, _ = describe(&nodes[from])
		row.ToType, _ = describe(&nodes[to])
		p.Inferred = append(p.Inferred, row)
	}
	// A link may name any type at all.
	pairs := make(map[migration.Pair]int)
	for pair, n := range s.Idle {
		pairs[migration.Pair{From: known(pair.From), To: known(pair.To)}] += n
	}
	p.Idle = make([]TypePairs, 0, len(pairs))
	for pair, n := range pairs {
		p.Idle = append(p.Idle, TypePairs{pair.From, pair.To, n})
	}
	sorting.Func(p.Idle, func(a, b TypePairs) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To))
	})
	merged := make(map[migration.Crossing]int, len(s.Crossings))
	for c, n := range s.Crossings {
		c.From, c.To = known(c.From), known(c.To)
		merged[c] += n
	}
	for c, n := range merged {
		row := Boundary{Side: "source", Kind: c.Kind, From: c.From, To: c.To, CrossAccount: c.CrossAccount, Count: n}
		if c.Destination {
			row.Side = "destination"
		}
		if c.Inferred {
			p.InferredBoundary = append(p.InferredBoundary, row)
		} else {
			p.VerifiedBoundary = append(p.VerifiedBoundary, row)
		}
	}
	for _, list := range [][]Boundary{p.VerifiedBoundary, p.InferredBoundary} {
		sorting.Func(list, func(a, b Boundary) int {
			across := 0
			if a.CrossAccount != b.CrossAccount {
				across = 1
				if a.CrossAccount {
					across = -1
				}
			}
			return cmp.Or(-cmp.Compare(a.Side, b.Side), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To), across)
		})
	}
	if in.Previous == nil {
		return
	}
	before := tally(in.Previous.Nodes, &in.Before, nil)
	p.Comparable = r.comparable && !in.Progress.Lost.Added && !incomparable(in.Previous) && !incomparable(&in.Current)
	if r.Progress != nil {
		reviews := r.Progress.Reviews
		reviews[len(reviews)-1].Comparable = p.Comparable
		before = reviews[len(reviews)-2].Source // knows what an older review had
	}
	p.Before = &before
	changes := []Transfer{}
	for _, t := range in.Progress.Transfers(in.Previous, &in.Current) {
		side, lost := "source", in.Progress.Lost.Owners[0]
		before, after := in.Previous.Nodes, nodes
		var old, now *migration.Step
		if t.Destination {
			side, lost = "destination", in.Progress.Lost.Owners[1]
			before, after = in.Previous.Destination.Nodes, in.Current.Destination.Nodes
		} else {
			old, now = &in.Before.Steps[t.Before], &s.Steps[t.After]
		}
		n := &after[t.After]
		kind, _ := describe(n)
		changes = append(changes, Transfer{side, n.Number, kind, ownerOf(&before[t.Before], old, nil), ownerOf(n, now, lost)})
	}
	p.Ownership = &changes
}

// incomparable reports whether a review lacks scans or states. Even the same
// gap in both reviews can hide more one time than the other.
func incomparable(r *migration.Report) bool {
	for _, side := range []*migration.Report{r, r.Destination} {
		for _, reason := range side.Reasons {
			switch reason {
			case "insufficient_discovery", "state_not_supplied", "no_observations":
				return true
			}
		}
	}
	return false
}

func known(kind string) string {
	kind, _ = describe(&migration.Node{Type: kind})
	return kind
}

// expiring counts decisions that lapse soon, and those that already have.
func (r *Report) expiring() (soon, expired int) {
	for _, d := range r.Decisions {
		if d.ExpiresSoon {
			soon++
		}
		if d.Status == "expired" {
			expired++
		}
	}
	return soon, expired
}

func crossings(list []Boundary) int {
	total := 0
	for _, b := range list {
		total += b.Count
	}
	return total
}

// evidenceProblems lists what the explanations say about missing or old evidence.
func (r *Report) evidenceProblems() []string {
	var list []string
	for _, e := range r.Explanations {
		if e.Code != "age_not_checked" && !slices.Contains([]string{"policy_expired", "policy_expires_soon", "policy_ambiguous"}, e.Code) {
			list = append(list, e.Code)
		}
	}
	return list
}
