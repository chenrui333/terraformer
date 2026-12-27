// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"cmp"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/sorting"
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
type Codes uint16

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
)

// Step describes one source node. Node numbers are those of the review.
type Step struct {
	Status Status
	Shared bool // more than one group needs it
	// Wave is zero unless the resource remains. Confirmed is the wave if every
	// inferred dependency were real.
	Wave, Confirmed int32
	// After is the resource of the wave before that this one waits for,
	// directly or through others.
	After       int32
	Group       int32 // zero if shared or outside
	Together    int32 // set of resources that need each other
	Counterpart int32
	Coordinate  Codes
	Retirement  Codes
}

// Effect says what an inferred dependency would change if it were real.
type Effect string

const (
	NoEffect      Effect = "no_change"
	LaterWave     Effect = "later_wave"
	JoinsTogether Effect = "moves_together"
)

type Inference struct {
	From, To int32
	Effect   Effect
}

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
	Inferences []Inference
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
			if ok && found {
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
func (n *Node) owned() bool {
	return len(n.States) > 0 && !slices.ContainsFunc(n.Reasons, func(reason string) bool {
		return reason == "duplicate_ownership" || reason == "cross_state_conflict" || reason == "external"
	})
}

func (n *Node) any(reasons ...string) bool {
	return slices.ContainsFunc(n.Reasons, func(reason string) bool { return slices.Contains(reasons, reason) })
}

func accountOf(n *Node) string {
	_, rest, _ := strings.Cut(n.Key, "/")
	account, _, _ := strings.Cut(rest, "/")
	return account
}

func typeOf(n *Node) string {
	if n.Type == "" {
		if parts := strings.Split(n.Key, "/"); len(parts) == 5 {
			return parts[3]
		}
	}
	return n.Type
}

func sameScope(a, b *Report) bool {
	x, y := a.Observation, b.Observation
	return x == nil || y == nil || x.Account == y.Account && x.Region == y.Region
}

// sameObjects finds nodes of a that stand for a chosen resource of b.
func sameObjects(a, b *Report, choose func(*Node) bool) map[int32]int32 {
	overlap := sameScope(a, b)
	index := make(map[string]int32)
	scopes := make(map[string]bool)
	for i := range a.Nodes {
		n := &a.Nodes[i]
		if (overlap || !n.home()) && n.Key != "" {
			key := physicalKey(n.Key, typeOf(n))
			index[key] = int32(i)
			scopes[key[:strings.LastIndexByte(key, '/')+1]] = true
		}
	}
	same := make(map[int32]int32)
	for i := range b.Nodes {
		n := &b.Nodes[i]
		// Skip the conversion for scopes and types that a never mentions.
		if n.Key == "" || !choose(n) || typeOf(n) != "aws_dynamodb_global_table" && !scopes[n.Key[:strings.LastIndexByte(n.Key, '/')+1]] {
			continue
		}
		if at, ok := index[physicalKey(n.Key, typeOf(n))]; ok {
			same[at] = int32(i)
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
	s := Sequence{Steps: make([]Step, len(r.Nodes)), Crossings: map[Crossing]int{}}
	verified := link(len(r.Nodes), r.Edges, at, func(e Edge) bool { return !e.Inferred })
	inferred := link(len(r.Nodes), r.Edges, at, func(e Edge) bool { return e.Inferred })
	s.classify(r, at)
	s.cross(r, verified, inferred, opposite)
	c := verified.group()
	moves := func(v int32) bool { return s.Steps[v].Status == Remaining }
	depth, after := verified.layers(c, moves)
	s.order(r, c, depth, after)
	s.group(verified, c)
	s.retire(verified, c)
	if len(inferred.to) == 0 {
		return s, nil
	}
	all := link(len(r.Nodes), r.Edges, at, func(Edge) bool { return true })
	joined := all.group()
	later, _ := all.layers(joined, moves)
	for i := range s.Steps {
		step := &s.Steps[i]
		if step.Wave != 0 {
			step.Confirmed = later[joined.of[i]]
		}
		from := int32(i)
		for _, to := range inferred.at(from) {
			if verified.has(from, to) || step.Status.outside() && s.Steps[to].Status.outside() {
				continue
			}
			effect := NoEffect
			switch {
			case joined.of[from] == joined.of[to] && c.of[from] != c.of[to]:
				effect = JoinsTogether
			case step.Wave != 0 && depth[c.of[to]] >= step.Wave:
				effect = LaterWave
			}
			s.Inferences = append(s.Inferences, Inference{int32(r.Nodes[from].Number), int32(r.Nodes[to].Number), effect}) //nolint:gosec // as above
		}
	}
	return s, nil
}

// classify records everything that a resource shows without its neighbors.
func (s *Sequence) classify(r *Report, at func(int) (int32, bool)) {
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
		// Within one account, a new owner is all that a move needs. Elsewhere the
		// resource itself still has to be replaced, whoever claims it.
		handed := within && len(n.OtherStates) > 0 && len(n.States) == 0 && !n.any("unsupported")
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
		if len(n.OtherStates) > 0 {
			step.Retirement |= OwnedByDestination
		}
		switch {
		case handed:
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
func (s *Sequence) cross(r *Report, verified, inferred digraph, opposite func(int) (int32, bool)) {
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
		if !r.Nodes[at].home() {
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
	ahead := sameObjects(r, r.Destination, (*Node).home)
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

// retire passes blockers from consumers to what they need.
func (s *Sequence) retire(g digraph, c components) {
	for i := c.count() - 1; i >= 0; i-- {
		members := c.at(i)
		if !slices.ContainsFunc(members, func(v int32) bool { return s.Steps[v].Retirement != 0 }) {
			continue
		}
		for _, v := range members {
			if s.Steps[v].Status.outside() {
				continue
			}
			if len(members) > 1 {
				s.Steps[v].Retirement |= NeededBySource
			}
			for _, w := range g.at(v) {
				if !s.Steps[w].Status.outside() {
					s.Steps[w].Retirement |= NeededBySource
				}
			}
		}
	}
}

// Owner names the side whose state owns a resource.
func (n *Node) Owner(destination bool) string {
	own, opposite := "source", "destination"
	if destination {
		own, opposite = opposite, own
	}
	switch {
	case n.any("cross_state_conflict") || len(n.States) > 0 && len(n.OtherStates) > 0:
		return "both"
	case n.any("duplicate_ownership"):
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

// Transfer is a resource whose owner changed between two reviews.
type Transfer struct {
	Destination   bool
	Node          *Node // in the current review
	Before, After string
}

// Transfers finds the owners before and after each reported ownership change.
func (p Progress) Transfers(before, after *Report) []Transfer {
	type target struct {
		destination bool
		key         string
	}
	owners := make(map[target]string)
	for _, e := range p.Events {
		if e.Kind == "ownership_changed" && e.Key != "" {
			owners[target{e.Side == "destination", e.Key}] = ""
		}
	}
	if len(owners) == 0 {
		return nil
	}
	each := func(r *Report, visit func(target, *Node)) {
		for i, side := range []*Report{r, r.Destination} {
			for j := range side.Nodes {
				n := &side.Nodes[j]
				at := target{i == 1, n.Key}
				if _, ok := owners[at]; ok && n.Item != 0 {
					visit(at, n)
				}
			}
		}
	}
	each(before, func(at target, n *Node) { owners[at] = n.Owner(at.destination) })
	var list []Transfer
	each(after, func(at target, n *Node) {
		list = append(list, Transfer{at.destination, n, owners[at], n.Owner(at.destination)})
	})
	sorting.Func(list, func(a, b Transfer) int {
		if a.Destination != b.Destination {
			if b.Destination {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Node.Number, b.Node.Number)
	})
	return list
}
