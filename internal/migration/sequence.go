// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"slices"
	"strings"
)

// Status says what a source resource still needs.
type Status uint8

const (
	Outside          Status = iota // only in a context inventory, or not observed
	Remaining                      // no destination owner yet
	DestinationOwned               // its replacement has one, or it has one within the same account
	Stays                          // an active decision keeps it in the source
	External                       // another party or a controller manages it
)

// outside reports whether a resource is not the source's own to move or retire.
func (s Status) outside() bool { return s == Outside || s == External }

// Codes is a set of the reasons below.
type Codes uint32

// Reasons to coordinate a resource by hand.
const (
	MovesTogether Codes = 1 << iota
	InferredPrerequisite
	UnresolvedPrerequisite
	OutsidePrerequisite
	OutsideConsumer
	UnclearOwner
	RecordedDecision
	ReplacementUnseen
)

// Reasons that hold back the retirement of a source resource. The last three
// reasons above apply to both.
const (
	NoReplacement Codes = 1 << (iota + 8)
	ReplacementNotOwned
	ReplacementFindings
	OwnedByDestination
	NeededBySource
	NeededByDestination
	NeededOutside
	PossiblyNeeded
	NeededByKept
)

// Step describes one source node. Node numbers are those of the review.
type Step struct {
	Status Status
	Shared bool // more than one group needs it
	Kept   bool // an active decision keeps it, or something that needs it
	// Wave is zero unless the resource remains. Confirmed is the wave if every
	// inferred dependency were real.
	Wave, Confirmed int32
	// After is the resource of the wave before that this one waits for,
	// directly or through others.
	After       int32
	Group       int32 // zero if shared or outside
	Together    int32 // set of resources that need each other
	Counterpart int32
	// Destination owners of this very resource, not of a replacement.
	NewOwners int32
	// What concerns the resource itself or anything that it needs.
	Inherited  Concern
	Coordinate Codes
	Retirement Codes
}

// Concern is a set of obstacles to the review of a move. That a resource has not
// moved yet is none.
type Concern uint8

const (
	NeedsContact Concern = 1 << iota // manual coordination
	OpenFindings
	Unverified
)

// Effect says what an inferred dependency would change if it were real.
type Effect string

const (
	LaterWave     Effect = "later_wave"
	JoinsTogether Effect = "moves_together"
)

// MaxInferences bounds a report to roughly 1 MB of inferred dependencies.
const MaxInferences = 10_000

type Inference struct {
	From, To int32
	Effect   Effect
}

// Pair names the types at both ends of a dependency.
type Pair struct{ From, To string }

// Crossing counts dependencies on something that does not move with the
// resource that needs it.
type Crossing struct {
	Destination  bool // the consumer is a destination resource
	Kind         string
	CrossAccount bool
	From, To     string // resource types; To may be any text from a link
	Inferred     bool
}

const (
	CrossOtherSide  = "other_side"
	CrossStays      = "stays"
	CrossUnresolved = "unresolved"
	CrossOutside    = "outside"
	// The consumer, not the prerequisite, is outside the review.
	CrossConsumer = "outside_consumer"
)

// Sequence is a candidate order for reviewing what still has to move. Only
// verified dependencies decide it. It never states that a change is harmless.
type Sequence struct {
	Steps      []Step // by position in the source nodes
	Waves      int
	Groups     int
	Inferences []Inference  // those that would change something
	Omitted    int          // more of them than MaxInferences
	Idle       map[Pair]int // all others
	Links      []int32      // by group, inferred dependencies that lead into or out of it
	Crossings  map[Crossing]int
}

// digraph lists the prerequisites of each node in one contiguous range.
type digraph struct{ start, to []int32 }

func (g digraph) at(v int32) []int32 { return g.to[g.start[v]:g.start[v+1]] }

func (g digraph) has(from, to int32) bool {
	_, ok := slices.BinarySearch(g.at(from), to)
	return ok
}

// link keeps each distinct pair once and leaves out self-references.
func link(nodes int, edges []Edge, at func(int) (int32, bool), keep func(Edge) bool) digraph {
	g := digraph{start: make([]int32, nodes+1)}
	each := func(visit func(from, to int32)) {
		for _, e := range edges {
			if e.From == e.To || !keep(e) {
				continue
			}
			from, ok := at(e.From)
			to, found := at(e.To)
			if ok && found && from != to {
				visit(from, to)
			}
		}
	}
	each(func(from, _ int32) { g.start[from+1]++ })
	for v := range nodes {
		g.start[v+1] += g.start[v]
	}
	g.to = make([]int32, g.start[nodes])
	next := slices.Clone(g.start[:nodes])
	each(func(from, to int32) {
		g.to[next[from]] = to
		next[from]++
	})
	end := int32(0)
	for v := range nodes {
		row := g.to[g.start[v]:next[v]]
		slices.Sort(row)
		g.start[v] = end
		end += int32(copy(g.to[end:], slices.Compact(row))) //nolint:gosec // bounded by the edges
	}
	g.start[nodes] = end
	g.to = g.to[:end]
	return g
}

// components groups nodes that need each other. Members are listed component
// by component, prerequisites first.
type components struct {
	of      []int32 // by node
	members []int32
	start   []int32 // by component
}

func (c components) count() int { return len(c.start) - 1 }

func (c components) at(i int) []int32 { return c.members[c.start[i]:c.start[i+1]] }

// group is an iterative version of Tarjan's algorithm.
func (g digraph) group() components {
	n := len(g.start) - 1
	c := components{of: make([]int32, n), members: make([]int32, 0, n), start: []int32{0}}
	index, low := make([]int32, n), make([]int32, n)
	type frame struct{ node, next int32 }
	var calls []frame
	var open []int32
	visited := int32(0)
	visit := func(v int32) {
		visited++
		index[v], low[v] = visited, visited
		open = append(open, v)
		calls = append(calls, frame{v, g.start[v]})
	}
	for root := range int32(n) { //nolint:gosec // The size limit of a review bounds its nodes.
		if index[root] != 0 {
			continue
		}
		visit(root)
		for len(calls) > 0 {
			top := &calls[len(calls)-1]
			v := top.node
			if top.next < g.start[v+1] {
				w := g.to[top.next]
				top.next++
				if index[w] == 0 {
					visit(w)
				} else if low[w] > 0 { // still open
					low[v] = min(low[v], index[w])
				}
				continue
			}
			calls = calls[:len(calls)-1]
			if len(calls) > 0 {
				parent := calls[len(calls)-1].node
				low[parent] = min(low[parent], low[v])
			}
			if low[v] != index[v] {
				continue
			}
			first := len(open) - 1
			for open[first] != v {
				first--
			}
			number := int32(c.count()) //nolint:gosec // at most one for each node
			for _, w := range open[first:] {
				c.of[w], low[w] = number, 0
			}
			c.members = append(c.members, open[first:]...)
			slices.Sort(c.members[c.start[number]:])
			open = open[:first]
			c.start = append(c.start, int32(len(c.members))) //nolint:gosec // at most one for each node
		}
	}
	return c
}

// layers returns the depth of each component, counting only those that have a
// resource left to move, and the resource that a component waits for or -1.
func (g digraph) layers(c components, moves func(int32) bool) (depth, after []int32) {
	depth, after = make([]int32, c.count()), make([]int32, c.count())
	carrier := make([]int32, c.count())
	for i := range c.count() {
		best, via, own := int32(0), int32(-1), int32(-1)
		for _, v := range c.at(i) {
			if own < 0 && moves(v) {
				own = v
			}
			for _, w := range g.at(v) {
				at := c.of[w]
				if int(at) != i && (depth[at] > best || depth[at] == best && best > 0 && carrier[at] < via) {
					best, via = depth[at], carrier[at]
				}
			}
		}
		depth[i], carrier[i], after[i] = best, via, via
		if own >= 0 {
			depth[i], carrier[i] = best+1, own
		}
	}
	return depth, after
}

// home reports whether a side itself holds a resource under review.
func (n *Node) home() bool { return n.Item != 0 && n.Ownership != "external" }

// owned reports whether exactly one state of its own side claims a resource.
//
//go:noinline
func (n *Node) owned() bool {
	return len(n.States) > 0 && !slices.ContainsFunc(n.Reasons, func(reason string) bool {
		return reason == "duplicate_ownership" || reason == "cross_state_conflict" || reason == "external"
	})
}

//go:noinline
func (n *Node) any(reasons ...string) bool {
	return slices.ContainsFunc(n.Reasons, func(reason string) bool { return slices.Contains(reasons, reason) })
}

func accountOf(n *Node) string {
	_, rest, _ := strings.Cut(n.Key, "/")
	account, _, _ := strings.Cut(rest, "/")
	return account
}

// typeOf reads the type of a context node from its key, whatever a file says.
func typeOf(n *Node) string {
	if n.Item == 0 {
		if parts := strings.Split(n.Key, "/"); len(parts) == 5 {
			return parts[3]
		}
		return ""
	}
	return n.Type
}

func sameScope(a, b *Report) bool {
	x, y := a.Observation, b.Observation
	return x == nil || y == nil || x.Account == y.Account && x.Region == y.Region
}

// sameObjects finds nodes of a that stand for a chosen resource of b. Several
// of them can, because links may spell one identifier in different ways.
func sameObjects(a, b *Report, choose func(*Node) bool) map[int32]int32 {
	overlap := sameScope(a, b)
	return match(a, b, func(n *Node) bool { return overlap || !n.home() }, choose)
}

// spellings finds unresolved nodes that name an observed one of the same side.
func (r *Report) spellings(at func(int) (int32, bool)) func(int) (int32, bool) {
	observed := match(r, r, func(n *Node) bool { return n.Item == 0 && n.Stage == 0 }, func(n *Node) bool { return n.Item != 0 || n.Stage > 0 })
	if len(observed) == 0 {
		return at
	}
	return func(number int) (int32, bool) {
		i, ok := at(number)
		if node, found := observed[i]; ok && found {
			return node, true
		}
		return i, ok
	}
}

func match(a, b *Report, from, choose func(*Node) bool) map[int32]int32 {
	keys := make(map[int32]string)
	scopes := make(map[string]bool)
	scope := func(key string) string { return key[:strings.LastIndexByte(key, '/')+1] }
	for i := range a.Nodes {
		if n := &a.Nodes[i]; n.Key != "" && from(n) {
			key := physicalKey(n.Key, typeOf(n))
			keys[int32(i)] = key
			scopes[scope(key)] = true
		}
	}
	index := make(map[string]int32)
	for i := range b.Nodes {
		n := &b.Nodes[i]
		// Skip the conversion for scopes and types that a never mentions.
		if choose(n) && (scopes[scope(n.Key)] || typeOf(n) == "aws_dynamodb_global_table") {
			index[physicalKey(n.Key, typeOf(n))] = int32(i)
		}
	}
	same := make(map[int32]int32)
	for i, key := range keys {
		if at, ok := index[key]; ok {
			same[i] = at
		}
	}
	return same
}

// Sequence needs a bilateral review with identities.
func (r *Report) Sequence() (Sequence, error) {
	at, err := numbers(r.Nodes)
	if err != nil {
		return Sequence{}, err
	}
	opposite, err := numbers(r.Destination.Nodes)
	if err != nil {
		return Sequence{}, err
	}
	// From here on, a dependency leads to the observed resource that it names.
	at, opposite = r.spellings(at), r.Destination.spellings(opposite)
	s := Sequence{Steps: make([]Step, len(r.Nodes)), Crossings: map[Crossing]int{}}
	verified := link(len(r.Nodes), r.Edges, at, func(e Edge) bool { return !e.Inferred })
	inferred := link(len(r.Nodes), r.Edges, at, func(e Edge) bool { return e.Inferred })
	ahead := sameObjects(r, r.Destination, (*Node).home)
	s.classify(r, at, ahead)
	s.keep(verified)
	s.cross(r, verified, inferred, ahead, opposite)
	c := verified.group()
	moves := func(v int32) bool { return s.Steps[v].Status == Remaining }
	depth, after := verified.layers(c, moves)
	s.order(r, c, depth, after)
	s.inherit(r, verified, c)
	s.group(verified, c)
	s.guess(r, at, verified, inferred, c, depth)
	return s, nil
}

// guess finds out what the inferred dependencies would change.
func (s *Sequence) guess(r *Report, at func(int) (int32, bool), verified, inferred digraph, c components, depth []int32) {
	s.Idle, s.Links = make(map[Pair]int), make([]int32, s.Groups)
	if len(inferred.to) == 0 {
		return
	}
	moves := func(v int32) bool { return s.Steps[v].Status == Remaining }
	all := link(len(r.Nodes), r.Edges, at, func(Edge) bool { return true })
	joined := all.group()
	later, _ := all.layers(joined, moves)
	own := func(c components) []int32 {
		adds := make([]int32, c.count())
		for v := range s.Steps {
			if s.Steps[v].Status == Remaining {
				adds[c.of[v]] = 1
			}
		}
		return adds
	}
	before, after := own(c), own(joined)
	// Components that something left to move belongs to or waits for.
	matters := make([]bool, joined.count())
	for i := joined.count() - 1; i >= 0; i-- {
		members := joined.at(i)
		matters[i] = matters[i] || after[i] != 0
		for _, v := range members {
			for _, w := range all.at(v) {
				matters[joined.of[w]] = matters[joined.of[w]] || matters[i]
			}
		}
	}
	for i := range s.Steps {
		from, step := int32(i), &s.Steps[i]
		at, whole := c.of[from], joined.of[from]
		if step.Wave != 0 {
			step.Confirmed = later[whole]
		}
		guesses := inferred.at(from)
		if len(guesses) == 0 {
			continue
		}
		for _, to := range guesses {
			if verified.has(from, to) {
				continue
			}
			target := &s.Steps[to]
			if step.Group != target.Group {
				for _, group := range []int32{step.Group, target.Group} {
					if group != 0 {
						s.Links[group-1]++
					}
				}
			}
			var effect Effect
			switch outside := step.Status.outside() && target.Status.outside(); {
			case at == c.of[to]:
			case whole == joined.of[to]:
				if matters[whole] || !outside {
					effect = JoinsTogether
				}
			case !matters[whole]:
			// It delays the consumer by itself, or as the last link of several.
			case depth[c.of[to]]+before[at] > depth[at], later[whole] > depth[at] && later[joined.of[to]]+after[whole] == later[whole]:
				effect = LaterWave
			}
			if effect == "" {
				s.Idle[Pair{typeOf(&r.Nodes[from]), typeOf(&r.Nodes[to])}]++
				continue
			}
			if len(s.Inferences) == MaxInferences {
				s.Omitted++
				continue
			}
			s.Inferences = append(s.Inferences, Inference{int32(r.Nodes[from].Number), int32(r.Nodes[to].Number), effect}) //nolint:gosec // The size limit of a review bounds its nodes.
		}
	}
}

// keep extends each decision to whatever the kept resource needs.
func (s *Sequence) keep(verified digraph) {
	var open []int32
	for i := range s.Steps {
		if s.Steps[i].Kept {
			open = append(open, int32(i))
		}
	}
	for len(open) > 0 {
		v := open[len(open)-1]
		open = open[:len(open)-1]
		for _, w := range verified.at(v) {
			step := &s.Steps[w]
			if !step.Status.outside() {
				step.Retirement |= NeededByKept
			}
			if !step.Kept {
				step.Kept = true
				open = append(open, w)
			}
		}
	}
}

// classify records everything that a resource shows without its neighbors.
func (s *Sequence) classify(r *Report, at func(int) (int32, bool), ahead map[int32]int32) {
	paired := make(map[position]int, len(r.Matches))
	for _, m := range r.Matches {
		paired[position{m.Type, m.Left}] = m.Right
	}
	replacements := make(map[position]*Node, len(r.Matches))
	if len(paired) > 0 {
		for i := range r.Destination.Nodes {
			if n := &r.Destination.Nodes[i]; n.Item != 0 {
				replacements[position{n.Type, n.Item}] = n
			}
		}
	}
	within := sameScope(r, r.Destination)
	decided := make(map[int32]Status)
	for _, d := range r.Decisions {
		if i, ok := at(d.Node); ok && d.Side == "source" && d.Status == "active" {
			decided[i] = Remaining
			if d.Classification != "dual_running" && d.Classification != "manual" {
				decided[i] = Stays
			}
		}
	}
	for i := range r.Nodes {
		n, step := &r.Nodes[i], &s.Steps[i]
		if n.Item == 0 {
			continue
		}
		decision := decided[int32(i)]
		var replacement *Node
		if right := paired[position{n.Type, n.Item}]; right != 0 {
			replacement = replacements[position{n.Type, right}]
		}
		// The other states claim it by account and region. If both sides scan the
		// same ones, their own row for the resource has the claims instead.
		step.NewOwners = int32(len(n.OtherStates)) //nolint:gosec // The size limit of a review bounds its states.
		unsupported := n.any("unsupported")
		if there, ok := ahead[int32(i)]; ok && within {
			m := &r.Destination.Nodes[there]
			step.NewOwners += int32(len(m.States)) //nolint:gosec // as above
			if m.any("duplicate_ownership") {
				step.NewOwners = max(step.NewOwners, 2)
			}
			unsupported = unsupported || m.any("unsupported")
		}
		// Within one account, a single new owner is all that a move needs. Elsewhere
		// the resource itself still has to be replaced, whoever claims it.
		handed := within && step.NewOwners == 1 && len(n.States) == 0 && !unsupported && !n.any("state_not_supplied")
		if !n.home() {
			step.Status = External
			if replacement != nil {
				step.Counterpart = int32(replacement.Number) //nolint:gosec // The size limit of a review bounds its nodes.
			}
			continue
		}
		switch {
		case handed || replacement != nil && replacement.owned():
			step.Status = DestinationOwned
		case decision == Stays:
			step.Status = Stays
		default:
			step.Status = Remaining
		}
		step.Kept = decision == Stays
		switch {
		case step.NewOwners > 0:
			// Whatever else is open, nobody should create it a second time.
			step.Retirement |= OwnedByDestination
			if replacement != nil && !replacement.owned() {
				step.Retirement |= ReplacementNotOwned
			}
		case step.Status == Stays && replacement == nil: // it needs none
		case replacement == nil && n.any("insufficient_discovery"):
			step.Retirement |= ReplacementUnseen
		case replacement == nil:
			step.Retirement |= NoReplacement
		case !replacement.owned():
			step.Retirement |= ReplacementNotOwned
		}
		if replacement != nil {
			step.Counterpart = int32(replacement.Number) //nolint:gosec // The size limit of a review bounds its nodes.
			if n.any("configuration_drift", "insufficient_discovery", "configuration_not_observed") ||
				slices.ContainsFunc(replacement.Reasons, func(reason string) bool { return reason != "policy_active" && Blocks(reason) }) {
				step.Retirement |= ReplacementFindings
			}
		}
		if !n.owned() && !handed || n.any("unknown_ownership", "unsupported", "unverified_partition") {
			step.Retirement |= UnclearOwner
		}
		if decision != Outside {
			step.Retirement |= RecordedDecision
		}
		if step.Status == Remaining {
			step.Coordinate = step.Retirement & (UnclearOwner | RecordedDecision | ReplacementUnseen)
		}
	}
}

// cross records dependencies on anything that does not move along.
func (s *Sequence) cross(r *Report, verified, inferred digraph, ahead map[int32]int32, opposite func(int) (int32, bool)) {
	count := func(destination, guess bool, kind string, from, to *Node) {
		s.Crossings[Crossing{Destination: destination, Kind: kind, CrossAccount: accountOf(from) != accountOf(to),
			From: typeOf(from), To: typeOf(to), Inferred: guess}]++
	}
	// Pairs of source nodes whose dependency the destination already counted.
	counted := make(map[[2]int32]bool)
	back := sameObjects(r.Destination, r, (*Node).home)
	// Consumers that the source review shows without holding them.
	elsewhere := make(map[int32]int32)
	for at, there := range sameObjects(r, r.Destination, func(*Node) bool { return true }) {
		if old, ok := elsewhere[there]; !r.Nodes[at].home() && (!ok || at < old) {
			elsewhere[there] = at
		}
	}
	seen := make(map[[2]int32]bool)
	// A verified reference is stronger than an inferred one for the same pair.
	for _, guess := range []bool{false, true} {
		for _, e := range r.Destination.Edges {
			from, ok := opposite(e.From)
			to, found := opposite(e.To)
			source, needed := back[to]
			if e.Inferred != guess || !ok || !found || !needed || seen[[2]int32{from, to}] {
				continue
			}
			seen[[2]int32{from, to}] = true
			consumer, target := &r.Destination.Nodes[from], &s.Steps[source]
			at, held := back[from]
			own := held
			if !held {
				at, held = elsewhere[from]
			}
			if held && (at == source || guess && verified.has(at, source)) {
				continue
			}
			kind, reason := CrossOtherSide, NeededByDestination
			switch {
			case own && s.Steps[at].Kept:
				reason = NeededByKept
			case own:
				reason = NeededBySource
			case !consumer.home():
				kind, reason = CrossConsumer, NeededOutside
			}
			if guess {
				reason = PossiblyNeeded
			} else if !own {
				target.wait(OutsideConsumer)
			}
			target.Retirement |= reason
			if own || held && kind == CrossConsumer && (verified.has(at, source) || inferred.has(at, source)) {
				continue // the source side lists it
			}
			if held {
				counted[[2]int32{at, source}] = true
			}
			count(true, guess, kind, consumer, &r.Nodes[source])
		}
	}
	for i := range r.Nodes {
		from := int32(i)
		_, both := ahead[from]
		visit := func(to int32, guess bool) {
			step, target, n := &s.Steps[from], &s.Steps[to], &r.Nodes[to]
			if !target.Status.outside() {
				switch {
				case guess:
					target.Retirement |= PossiblyNeeded
				case step.Status.outside():
					target.Retirement |= NeededOutside
					target.wait(OutsideConsumer)
				case !step.Kept:
					// Even a replaced consumer breaks if this one goes first.
					target.Retirement |= NeededBySource
				}
			}
			if step.Status.outside() {
				if !target.Status.outside() && !counted[[2]int32{from, to}] {
					count(false, guess, CrossConsumer, &r.Nodes[from], n)
				}
				return
			}
			if guess {
				step.wait(InferredPrerequisite)
			}
			_, there := ahead[to]
			kind := ""
			switch {
			case there && !n.home() && !both:
				kind = CrossOtherSide
			case n.Stage == 0: // not observed anywhere
				kind = CrossUnresolved
				step.wait(UnresolvedPrerequisite)
			case target.Status.outside():
				kind = CrossOutside
			case target.Status == Stays && step.Status != Stays:
				kind = CrossStays
			default:
				return
			}
			if kind != CrossUnresolved && !guess {
				step.wait(OutsidePrerequisite)
			}
			count(false, guess, kind, &r.Nodes[from], n)
		}
		for _, to := range verified.at(from) {
			visit(to, false)
		}
		for _, to := range inferred.at(from) {
			if !verified.has(from, to) {
				visit(to, true)
			}
		}
	}
}

// inherit tells every resource about the findings of its prerequisites, which
// come first in the components.
func (s *Sequence) inherit(r *Report, g digraph, c components) {
	for i := range c.count() {
		var all Concern
		for _, v := range c.at(i) {
			step := &s.Steps[v]
			for _, w := range g.at(v) {
				all |= s.Steps[w].Inherited
			}
			if step.Status.outside() {
				continue
			}
			if step.Coordinate != 0 {
				all |= NeedsContact
			}
			if step.Retirement&(ReplacementNotOwned|ReplacementFindings) != 0 {
				all |= OpenFindings
			}
			for _, reason := range r.Nodes[v].Reasons {
				switch {
				case MissingEvidence(reason):
					all |= Unverified
				case reason == "unresolved_identity" && step.Status == Stays: // it needs no pair
				case reason != "missing_destination" && reason != "blocked_dependency" && reason != "cycle" && reason != "policy_active" && Blocks(reason):
					all |= OpenFindings
				}
			}
		}
		for _, v := range c.at(i) {
			s.Steps[v].Inherited = all
		}
	}
}

// wait adds a reason to coordinate a resource that still has to move.
func (step *Step) wait(reason Codes) {
	if step.Status == Remaining {
		step.Coordinate |= reason
	}
}

func (s *Sequence) order(r *Report, c components, depth, after []int32) {
	together := int32(0)
	// Number sets by their first member, like every other list.
	for i := range s.Steps {
		at := c.of[i]
		if members := c.at(int(at)); len(members) > 1 && s.Steps[i].Together == 0 {
			together++
			for _, v := range members {
				s.Steps[v].Together = together
				s.Steps[v].wait(MovesTogether)
			}
		}
		step := &s.Steps[i]
		if step.Status != Remaining {
			continue
		}
		step.Wave, step.Confirmed = depth[at], depth[at]
		s.Waves = max(s.Waves, int(step.Wave))
		if after[at] >= 0 {
			step.After = int32(r.Nodes[after[at]].Number) //nolint:gosec // The size limit of a review bounds its nodes.
		}
	}
}

// group gives each resource the one top-level consumer that needs it, directly
// or through others. Several of them share it, so that groups never depend on
// each other. Consumers come after their prerequisites in the components.
func (s *Sequence) group(g digraph, c components) {
	const shared = -1
	label := make([]int32, c.count())
	next := int32(0)
	for i := c.count() - 1; i >= 0; i-- {
		if label[i] == 0 {
			next++
			label[i] = next
		}
		for _, v := range c.at(i) {
			for _, w := range g.at(v) {
				switch at := &label[c.of[w]]; {
				case int(c.of[w]) == i:
				case *at == 0:
					*at = label[i]
				case *at != label[i]:
					*at = shared
				}
			}
		}
	}
	numbers := make([]int32, next+1)
	for i := range s.Steps {
		step := &s.Steps[i]
		if step.Status.outside() {
			continue
		}
		at := label[c.of[i]]
		if at == shared {
			step.Shared = true
			continue
		}
		if numbers[at] == 0 {
			s.Groups++
			numbers[at] = int32(s.Groups) //nolint:gosec // at most one for each node
		}
		step.Group = numbers[at]
	}
}

// Forget treats an owner that went missing with its state as unknown.
func (s *Sequence) Forget(l *Lost) {
	for i := range s.Steps {
		step := &s.Steps[i]
		if step.Status.outside() {
			continue
		}
		if l.Owners[0][i+1] {
			step.Retirement |= UnclearOwner
			step.wait(UnclearOwner)
		}
		if l.Owners[1][int(step.Counterpart)] {
			step.Retirement |= ReplacementNotOwned
		}
	}
}

// Owner names the side whose state owns a resource, if there is exactly one.
func (n *Node) Owner(destination bool) string {
	own, opposite := "source", "destination"
	if destination {
		own, opposite = opposite, own
	}
	switch {
	case n.any("cross_state_conflict") || len(n.States) > 0 && len(n.OtherStates) > 0:
		return "both"
	case n.any("duplicate_ownership") || len(n.OtherStates) > 1:
		return "several"
	case len(n.States) > 0:
		return own
	case n.any("unsupported", "state_not_supplied") || len(n.OtherStates) == 0 && n.any("unverified_partition"):
		return "unknown"
	case len(n.OtherStates) > 0:
		return opposite
	}
	return "none"
}

// Owner adds what the destination scan of the same account shows.
func (step *Step) Owner(n *Node) string {
	owner := n.Owner(false)
	switch {
	case owner != "none":
	case step.NewOwners == 1:
		return "destination"
	case step.NewOwners > 1:
		return "several"
	}
	return owner
}

// Transfer is a resource whose owner changed between two reviews, by its
// positions in the nodes of its side.
type Transfer struct {
	Destination   bool
	Before, After int
}

// Transfers finds the resources of each reported ownership change.
func (p Progress) Transfers(before, after *Report) []Transfer {
	type target struct {
		destination bool
		key         string
	}
	changed := make(map[target]int)
	for _, e := range p.Events {
		if e.Kind == "ownership_changed" && e.Key != "" {
			changed[target{e.Side == "destination", e.Key}] = -1
		}
	}
	if len(changed) == 0 {
		return nil
	}
	each := func(r *Report, visit func(target, int)) {
		for i, side := range []*Report{r, r.Destination} {
			for j := range side.Nodes {
				at := target{i == 1, side.Nodes[j].Key}
				if _, ok := changed[at]; ok && side.Nodes[j].Item != 0 {
					visit(at, j)
				}
			}
		}
	}
	each(before, func(at target, i int) { changed[at] = i })
	var list []Transfer
	each(after, func(at target, i int) {
		if changed[at] >= 0 {
			list = append(list, Transfer{at.destination, changed[at], i})
		}
	})
	return list
}
