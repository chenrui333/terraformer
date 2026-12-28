// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/internal/comparison"
)

const (
	sourceScope      = "aws/111111111111/us-east-1/"
	destinationScope = "aws/222222222222/us-east-1/"
)

// sketch builds a review whose resource i depends on the numbers listed after
// it. A negative number is an inferred dependency.
func sketch(count int, edges ...[2]int) *Report {
	r := &Report{Version: 2, Observation: &Observation{Account: "111111111111", Region: "us-east-1"},
		Destination: &Report{Version: 1, Observation: &Observation{Account: "222222222222", Region: "us-east-1"}}}
	for i := range count {
		r.Nodes = append(r.Nodes, Node{Number: i + 1, Item: i + 1, Type: "aws_vpc", Key: fmt.Sprintf("%saws_vpc/s%d", sourceScope, i+1),
			Ownership: "account", Stage: 1, States: []int{1}, Reasons: []string{"managed"}})
	}
	for _, e := range edges {
		r.Edges = append(r.Edges, Edge{From: e[0], To: max(e[1], -e[1]), Inferred: e[1] < 0})
	}
	return r
}

// replace adds a destination counterpart for a source resource.
func (r *Report) replace(number int, states ...int) {
	d := r.Destination
	item := len(d.Nodes) + 1
	d.Nodes = append(d.Nodes, Node{Number: item, Item: item, Type: "aws_vpc", Key: fmt.Sprintf("%saws_vpc/d%d", destinationScope, item),
		Ownership: "account", Stage: 1, States: states, Reasons: []string{"managed"}})
	r.Matches = append(r.Matches, comparison.Match{Type: "aws_vpc", Left: number, Right: item})
}

func sequence(t *testing.T, r *Report) Sequence {
	t.Helper()
	s, err := r.Sequence()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func waves(s Sequence) []int32 {
	var list []int32
	for _, step := range s.Steps {
		list = append(list, step.Wave)
	}
	return list
}

func TestInferredDependencyNeverDecidesAnOrder(t *testing.T) {
	// 3 needs 2, and 2 may need 1. If so, both 2 and 3 are a wave too early.
	s := sequence(t, sketch(3, [2]int{2, -1}, [2]int{3, 2}))
	if got := waves(s); !slices.Equal(got, []int32{1, 1, 2}) {
		t.Fatalf("waves %v", got)
	}
	if s.Steps[1].Confirmed != 2 || s.Steps[2].Confirmed != 3 || s.Steps[0].Confirmed != 1 {
		t.Errorf("does not say what the guess would change: %+v", s.Steps)
	}
	if !slices.Equal(s.Inferences, []Inference{{2, 1, LaterWave}}) || s.Steps[1].Coordinate != InferredPrerequisite || s.Steps[0].Retirement&PossiblyNeeded == 0 {
		t.Errorf("%+v %+v", s.Inferences, s.Steps)
	}
	// The same pair was also observed directly, so nothing is left to confirm.
	s = sequence(t, sketch(3, [2]int{2, -1}, [2]int{2, 1}, [2]int{3, 2}))
	if got := waves(s); !slices.Equal(got, []int32{1, 2, 3}) || len(s.Inferences) != 0 || s.Steps[0].Retirement&PossiblyNeeded != 0 {
		t.Errorf("%v %+v", got, s)
	}
	// A guess that closes a loop would merge its ends.
	s = sequence(t, sketch(2, [2]int{1, 2}, [2]int{2, -1}))
	if !slices.Equal(s.Inferences, []Inference{{2, 1, JoinsTogether}}) || s.Steps[0].Together != 0 {
		t.Errorf("%+v", s)
	}
	// Neither one that points to an earlier wave nor one within a set changes
	// anything. They are only counted.
	for _, edges := range [][][2]int{{{2, 1}, {3, 2}, {3, -1}}, {{1, 2}, {2, 3}, {3, 1}, {1, -3}}} {
		if s = sequence(t, sketch(3, edges...)); len(s.Inferences) != 0 || s.Idle[Pair{"aws_vpc", "aws_vpc"}] != 1 {
			t.Errorf("%v: %+v %+v", edges, s.Inferences, s.Idle)
		}
	}
	// The consumer has already moved, but 1 waits for whatever it needs.
	r := sketch(3, [2]int{1, 2}, [2]int{2, -3})
	r.replace(2, 1)
	if s = sequence(t, r); !slices.Equal(s.Inferences, []Inference{{2, 3, LaterWave}}) || s.Steps[0].Confirmed != 2 {
		t.Errorf("%+v %+v", s.Inferences, s.Steps)
	}
	// The same holds between two resources that somebody else manages.
	r = sketch(4, [2]int{1, 2}, [2]int{2, -3}, [2]int{3, 4})
	r.Nodes[1].Ownership, r.Nodes[2].Ownership = "external", "external"
	if s = sequence(t, r); !slices.Equal(s.Inferences, []Inference{{2, 3, LaterWave}}) {
		t.Errorf("%+v", s.Inferences)
	}
	// Neither guess matters alone. Together they delay 1.
	r = sketch(3, [2]int{1, -2}, [2]int{2, -3})
	r.replace(2, 1)
	if s = sequence(t, r); !slices.Equal(s.Inferences, []Inference{{1, 2, LaterWave}, {2, 3, LaterWave}}) {
		t.Errorf("%+v", s.Inferences)
	}
}

// 1 and 2 are independent, but both need 3, which moves together with 4.
func TestConsumersOfASetNeedCoordination(t *testing.T) {
	s := sequence(t, sketch(4, [2]int{1, 3}, [2]int{2, 3}, [2]int{3, 4}, [2]int{4, 3}))
	if !s.Steps[2].Shared || s.Steps[2].Coordinate&MovesTogether == 0 {
		t.Fatalf("%+v", s.Steps)
	}
	for _, step := range s.Steps {
		if step.Inherited != NeedsContact {
			t.Errorf("%+v", step)
		}
	}
}

func TestSequenceSkipsWhatDoesNotMove(t *testing.T) {
	r := sketch(6, [2]int{2, 1}, [2]int{3, 2}, [2]int{4, 3}, [2]int{5, 4}, [2]int{6, 5})
	r.replace(1, 1)
	r.Decisions = []Decision{{Side: "source", Node: 2, Classification: "shared_network", Status: "active"},
		{Side: "source", Node: 3, Classification: "retained", Status: "expired"}, {Side: "source", Node: 4, Classification: "dual_running", Status: "active"}}
	r.Nodes[4].Ownership, r.Nodes[4].Reasons = "external", []string{"external"}
	s := sequence(t, r)
	var got []Status
	for _, step := range s.Steps {
		got = append(got, step.Status)
	}
	// An expired decision keeps nothing back, and dual running still moves.
	if !slices.Equal(got, []Status{DestinationOwned, Stays, Remaining, Remaining, External, Remaining}) {
		t.Fatalf("%v", got)
	}
	if got := waves(s); !slices.Equal(got, []int32{0, 0, 1, 2, 0, 3}) {
		t.Fatalf("waves %v", got)
	}
	// 6 reaches 4 only through a resource that somebody else moves.
	if s.Steps[5].After != 4 || s.Steps[3].After != 3 || s.Steps[2].After != 0 {
		t.Errorf("%+v", s.Steps)
	}
	if s.Steps[2].Coordinate != OutsidePrerequisite || s.Steps[3].Coordinate != RecordedDecision|OutsideConsumer || s.Steps[5].Coordinate != OutsidePrerequisite {
		t.Errorf("%+v", s.Steps)
	}
	if s.Steps[1].Retirement&RecordedDecision == 0 || s.Steps[3].Retirement&NeededOutside == 0 || s.Steps[4].Retirement != 0 {
		t.Errorf("%+v", s.Steps)
	}
	if len(s.Crossings) != 3 || s.Crossings[Crossing{Kind: CrossConsumer, From: "aws_vpc", To: "aws_vpc"}] != 1 || s.Crossings[Crossing{Kind: CrossStays, From: "aws_vpc", To: "aws_vpc"}] != 1 || s.Crossings[Crossing{Kind: CrossOutside, From: "aws_vpc", To: "aws_vpc"}] != 1 {
		t.Errorf("%+v", s.Crossings)
	}
}

func TestRetirementBlockers(t *testing.T) {
	check := func(name string, r *Report, want Codes) {
		t.Helper()
		if got := sequence(t, r).Steps[0].Retirement; got != want {
			t.Errorf("%s: %015b, want %015b", name, got, want)
		}
	}
	single := func(edit func(*Report)) *Report {
		r := sketch(1)
		r.replace(1, 1)
		if edit != nil {
			edit(r)
		}
		return r
	}
	check("replaced and owned", single(nil), 0)
	check("no pair", sketch(1), NoReplacement)
	check("replacement without an owner", single(func(r *Report) { r.Destination.Nodes[0].States = nil }), ReplacementNotOwned)
	check("replacement with two owners", single(func(r *Report) { r.Destination.Nodes[0].Reasons = []string{"duplicate_ownership"} }), ReplacementNotOwned|ReplacementFindings)
	check("drift", single(func(r *Report) { r.Nodes[0].Reasons = []string{"managed", "configuration_drift"} }), ReplacementFindings)
	check("active decision on the replacement", single(func(r *Report) { r.Destination.Nodes[0].Reasons = []string{"managed", "policy_active"} }), 0)
	check("unowned source", single(func(r *Report) { r.Nodes[0].States = nil }), UnclearOwner)
	claimed := single(func(r *Report) {
		r.Matches, r.Nodes[0].States, r.Nodes[0].OtherStates, r.Nodes[0].Reasons = nil, nil, []int{1}, []string{"other_side_owner"}
	})
	check("claimed across accounts", claimed, OwnedByDestination|UnclearOwner)
	if step := sequence(t, claimed).Steps[0]; step.Status != Remaining {
		t.Errorf("a claim from another account does not move anything: %+v", step)
	}
	claimed.Destination.Observation = claimed.Observation
	check("handed over within one account", claimed, OwnedByDestination)
	if step := sequence(t, claimed).Steps[0]; step.Status != DestinationOwned {
		t.Errorf("%+v", step)
	}
	claimed.Nodes[0].OtherStates = []int{1, 2}
	if step := sequence(t, claimed).Steps[0]; step.Status != Remaining || step.Wave != 1 || step.Coordinate&UnclearOwner == 0 || claimed.Nodes[0].Owner(false) != "several" {
		t.Errorf("two new owners look like one: %+v", step)
	}
	claimed.Nodes[0].OtherStates, claimed.Nodes[0].Reasons = []int{1}, []string{"other_side_owner", "state_not_supplied"}
	if step := sequence(t, claimed).Steps[0]; step.Status != Remaining || step.Coordinate&UnclearOwner == 0 {
		t.Errorf("without source state, the old owner may still be there: %+v", step)
	}
	// A destination that could not be read may already hold the replacement.
	unread := sketch(1)
	unread.Nodes[0].Reasons = []string{"insufficient_discovery", "managed"}
	check("unread destination", unread, ReplacementUnseen)
	if step := sequence(t, unread).Steps[0]; step.Coordinate != ReplacementUnseen {
		t.Errorf("%+v", step)
	}
	check("destination consumer", single(func(r *Report) {
		d := r.Destination
		d.Nodes = append(d.Nodes, Node{Number: 2, Key: sourceScope + "aws_vpc/s1", Stage: 0, Reasons: []string{"context_only", "missing_dependency"}})
		d.Edges = []Edge{{From: 1, To: 2}}
	}), NeededByDestination)
	check("inferred destination consumer", single(func(r *Report) {
		d := r.Destination
		d.Nodes = append(d.Nodes, Node{Number: 2, Key: sourceScope + "aws_vpc/s1", Stage: 0})
		d.Edges = []Edge{{From: 1, To: 2, Inferred: true}}
	}), PossiblyNeeded)
	check("context consumer", single(func(r *Report) {
		r.Nodes = append(r.Nodes, Node{Number: 2, Key: sourceScope + "aws_lambda_function/x", Stage: 1})
		r.Edges = []Edge{{From: 2, To: 1}}
	}), NeededOutside)
	zone := func(inferred bool) *Report {
		return single(func(r *Report) {
			d := r.Destination
			d.Nodes = append(d.Nodes, Node{Number: 2, Item: 0, Key: "aws/222222222222/global/aws_route53_zone/z", Stage: 2, Ownership: "account"},
				Node{Number: 3, Key: sourceScope + "aws_vpc/s1", Stage: 1, Ownership: "account"})
			d.Edges = []Edge{{From: 2, To: 3, Inferred: inferred, CrossAccount: true}}
		})
	}
	check("consumer in the destination context", zone(false), NeededOutside)
	check("inferred consumer in the destination context", zone(true), PossiblyNeeded)
	crossing := Crossing{Destination: true, Kind: CrossConsumer, CrossAccount: true, From: "aws_route53_zone", To: "aws_vpc"}
	if s := sequence(t, zone(false)); len(s.Crossings) != 1 || s.Crossings[crossing] != 1 {
		t.Errorf("%+v", s.Crossings)
	}
	// The source context can show the same consumer. It still counts once.
	twice := zone(false)
	twice.Nodes = append(twice.Nodes, Node{Number: 2, Key: "aws/222222222222/global/aws_route53_zone/z", Stage: 2, Ownership: "account"})
	twice.Edges = []Edge{{From: 2, To: 1, CrossAccount: true}}
	check("consumer in both contexts", twice, NeededOutside)
	crossing.Destination = false
	if s := sequence(t, twice); len(s.Crossings) != 1 || s.Crossings[crossing] != 1 {
		t.Errorf("%+v", s.Crossings)
	}
	// So does a destination resource that the source observes as foreign.
	seen := single(func(r *Report) {
		d := r.Destination
		r.Nodes = append(r.Nodes, Node{Number: 2, Item: 2, Type: "aws_vpc", Key: d.Nodes[0].Key, Ownership: "external", Stage: 1})
		d.Nodes = append(d.Nodes, Node{Number: 2, Key: sourceScope + "aws_vpc/s1"})
		r.Edges, d.Edges = []Edge{{From: 2, To: 1}}, []Edge{{From: 1, To: 2}}
	})
	if s := sequence(t, seen); len(s.Crossings) != 1 || s.Crossings[Crossing{Destination: true, Kind: CrossOtherSide, CrossAccount: true, From: "aws_vpc", To: "aws_vpc"}] != 1 {
		t.Errorf("%+v", s.Crossings)
	}
	// Links may spell one identifier in several ways.
	spelled := sketch(1)
	spelled.replace(1, 1)
	role := "aws/111111111111/global/aws_iam_role/"
	spelled.Nodes[0].Type, spelled.Nodes[0].Key = "aws_iam_role", role+"App"
	spelled.Matches[0].Type, spelled.Destination.Nodes[0].Type = "aws_iam_role", "aws_iam_role"
	spelled.Destination.Nodes = append(spelled.Destination.Nodes, Node{Number: 2, Key: role + "App"}, Node{Number: 3, Key: role + "app"})
	spelled.Destination.Edges = []Edge{{From: 1, To: 2}}
	check("one of two spellings", spelled, NeededByDestination)
	// A replaced consumer still breaks if what it needs goes first.
	r := sketch(2, [2]int{2, 1})
	r.replace(1, 1)
	r.replace(2, 1)
	check("replaced consumer", r, NeededBySource)
	if step := sequence(t, r).Steps[1]; step.Retirement != 0 {
		t.Errorf("nothing needs the consumer: %+v", step)
	}
}

func TestDamagedContextNode(t *testing.T) {
	r := sketch(1)
	r.Destination.Nodes = []Node{{Number: 1, Key: "x", Type: "aws_dynamodb_global_table"}}
	r.Nodes = append(r.Nodes, Node{Number: 2, Key: "x", Type: "aws_dynamodb_global_table"})
	sequence(t, r) // must not panic
}

// Within one account both scans show the old resources. Only a consumer that
// the source scan does not show belongs to the destination.
func TestSequenceWithinOneAccount(t *testing.T) {
	r := sketch(2, [2]int{2, 1})
	d := r.Destination
	d.Observation = r.Observation
	d.Nodes = slices.Clone(r.Nodes)
	d.Nodes = append(d.Nodes, Node{Number: 3, Item: 3, Type: "aws_vpc", Key: sourceScope + "aws_vpc/s3", Ownership: "account", Stage: 1, States: []int{1}, Reasons: []string{"managed"}})
	d.Edges = []Edge{{From: 2, To: 1}}
	if s := sequence(t, r); s.Steps[0].Retirement&NeededByDestination != 0 || len(s.Crossings) != 0 {
		t.Errorf("an old consumer counts as a new one: %+v", s)
	}
	d.Edges = append(d.Edges, Edge{From: 3, To: 1})
	s := sequence(t, r)
	if s.Steps[0].Retirement&NeededByDestination == 0 || s.Steps[1].Retirement&NeededByDestination != 0 {
		t.Errorf("%+v", s.Steps)
	}
	if want := (Crossing{Destination: true, Kind: CrossOtherSide, From: "aws_vpc", To: "aws_vpc"}); len(s.Crossings) != 1 || s.Crossings[want] != 1 {
		t.Errorf("%+v", s.Crossings)
	}
}

// Compare random graphs with definitions that ignore cost.
func TestSequenceMatchesItsDefinition(t *testing.T) {
	random := rand.New(rand.NewPCG(7, 22)) //nolint:gosec // Reproducible input.
	for round := range 400 {
		n := 2 + random.IntN(9)
		var edges [][2]int
		for range random.IntN(2 * n) {
			to := 1 + random.IntN(n)
			if random.IntN(4) == 0 {
				to = -to
			}
			edges = append(edges, [2]int{1 + random.IntN(n), to})
		}
		r := sketch(n, edges...)
		for i := range n {
			switch random.IntN(5) {
			case 0:
				r.replace(i+1, 1)
			case 1:
				r.Nodes[i].Item, r.Nodes[i].Type = 0, ""
			}
		}
		s := sequence(t, r)
		verified, all := reach(r, false), reach(r, true)
		// Without the listed guesses, the others change nothing.
		rest := *r
		rest.Edges = slices.DeleteFunc(slices.Clone(r.Edges), func(e Edge) bool {
			return e.Inferred && slices.ContainsFunc(s.Inferences, func(i Inference) bool { return int(i.From) == e.From && int(i.To) == e.To })
		})
		idle := sequence(t, &rest)
		for i, step := range idle.Steps {
			if step.Confirmed != step.Wave || step.Wave != s.Steps[i].Wave {
				t.Fatalf("round %d: an unlisted guess moves node %d: %+v %+v", round, i+1, r.Edges, s.Inferences)
			}
		}
		held := make([]bool, n)
		for v := range n {
			step := s.Steps[v]
			if want := wave(s, verified, v); int(step.Wave) != want || int(step.Confirmed) != wave(s, all, v) {
				t.Fatalf("round %d: node %d: wave %d or %d, want %d or %d: %+v", round, v+1, step.Wave, step.Confirmed, want, wave(s, all, v), r.Edges)
			}
			if step.After != 0 && (s.Steps[step.After-1].Wave != step.Wave-1 || !verified[v][step.After-1]) || step.Wave > 1 && step.After == 0 {
				t.Fatalf("round %d: node %d waits for %d: %+v", round, v+1, step.After, s.Steps)
			}
			held[v] = step.Status != Outside && step.Retirement&^NeededBySource != 0
			var tops []int
			for u := range n {
				top := !slices.ContainsFunc(seq(n), func(w int) bool { return verified[w][u] && !verified[u][w] })
				if top && (u == v || verified[u][v]) && !slices.ContainsFunc(tops, func(w int) bool { return verified[u][w] }) {
					tops = append(tops, u)
				}
			}
			if step.Status != Outside && step.Shared != (len(tops) > 1) {
				t.Fatalf("round %d: node %d shared %v, consumers %v: %+v", round, v+1, step.Shared, tops, r.Edges)
			}
			for w := range n {
				if a, b := step.Group, s.Steps[w].Group; a != 0 && b != 0 && a != b && verified[v][w] {
					t.Fatalf("round %d: group %d needs group %d", round, a, b)
				}
				if together := v != w && verified[v][w] && verified[w][v]; together && (step.Together == 0 || step.Together != s.Steps[w].Together) {
					t.Fatalf("round %d: nodes %d and %d belong together: %+v", round, v+1, w+1, s.Steps)
				}
			}
		}
		for _, e := range r.Edges {
			if a, b := e.From-1, e.To-1; a != b && s.Steps[b].Status != Outside {
				held[b] = true
			}
		}
		for v := range n {
			if got := s.Steps[v].Retirement != 0; got != held[v] {
				t.Fatalf("round %d: node %d held back %v, want %v: %+v", round, v+1, got, held[v], r.Edges)
			}
		}
	}
}

// A resource is free only if it is replaced, owned and decided, and nothing
// that any inventory of either side shows still needs it.
func TestFreeResourcesHaveNoConsumer(t *testing.T) {
	random := rand.New(rand.NewPCG(9, 22)) //nolint:gosec // Reproducible input.
	free, freed := 0, map[Codes]int{}
	for round := range 3000 {
		n := 1 + random.IntN(4)
		r := sketch(n)
		d := r.Destination
		if random.IntN(3) == 0 {
			d.Observation = r.Observation // a move within one account
		}
		for i := range n {
			if random.IntN(5) > 0 {
				r.replace(i+1, 1)
			}
		}
		// Every side can show any resource: its own, the other's or a third one.
		keys := []string{"aws/333333333333/us-east-1/aws_vpc/a", "aws/222222222222/global/aws_route53_zone/b"}
		for i := range r.Nodes {
			keys = append(keys, r.Nodes[i].Key)
		}
		for i := range d.Nodes {
			keys = append(keys, d.Nodes[i].Key)
		}
		for _, side := range []*Report{r, d} {
			for _, key := range keys {
				if random.IntN(2) == 0 && !slices.ContainsFunc(side.Nodes, func(n Node) bool { return n.Key == key }) {
					n := Node{Number: len(side.Nodes) + 1, Key: key, Ownership: "account", Stage: random.IntN(2)}
					if random.IntN(4) == 0 {
						n.Item, n.Type, n.Ownership = 100+n.Number, typeOf(&n), "external"
					}
					side.Nodes = append(side.Nodes, n)
				}
			}
			for range random.IntN(4) {
				side.Edges = append(side.Edges, Edge{From: 1 + random.IntN(max(1, len(side.Nodes))), To: 1 + random.IntN(max(1, len(side.Nodes))), Inferred: random.IntN(3) == 0})
			}
			if len(side.Nodes) == 0 {
				side.Edges = nil
			}
		}
		s := sequence(t, r)
		for i := range n {
			key, known, guessed := r.Nodes[i].Key, false, false
			for _, side := range []*Report{r, d} {
				for _, e := range side.Edges {
					if from, to := side.Nodes[e.From-1].Key, side.Nodes[e.To-1].Key; to == key && from != key {
						known, guessed = known || !e.Inferred, guessed || e.Inferred
					}
				}
			}
			replaced := slices.ContainsFunc(r.Matches, func(m comparison.Match) bool { return m.Left == i+1 })
			got := s.Steps[i].Retirement
			if (got == 0) != (replaced && !known && !guessed) {
				t.Fatalf("round %d: node %d: reasons %016b, replaced %v, needed %v, maybe %v\nsource %+v %+v\ndestination %+v %+v", round, i+1, got, replaced, known, guessed, r.Nodes, r.Edges, d.Nodes, d.Edges)
			}
			if certain := got&(NeededBySource|NeededByDestination|NeededOutside) != 0; certain != known || got&PossiblyNeeded != 0 && !guessed {
				t.Fatalf("round %d: node %d: reasons %016b, needed %v, maybe %v", round, i+1, got, known, guessed)
			}
			if got == 0 {
				free++
			}
			freed[got]++
		}
	}
	if free == 0 || len(freed) < 10 {
		t.Errorf("the graphs cover too little: %v", freed)
	}
}

func seq(n int) []int {
	list := make([]int, n)
	for i := range list {
		list[i] = i
	}
	return list
}

func reach(r *Report, inferred bool) [][]bool {
	n := len(r.Nodes)
	m := make([][]bool, n)
	for i := range m {
		m[i] = make([]bool, n)
	}
	for _, e := range r.Edges {
		if e.From != e.To && (inferred || !e.Inferred) {
			m[e.From-1][e.To-1] = true
		}
	}
	for k := range n {
		for i := range n {
			for j := range n {
				m[i][j] = m[i][j] || m[i][k] && m[k][j]
			}
		}
	}
	return m
}

// wave is one more than the latest wave of anything a resource needs that does
// not need it in turn.
func wave(s Sequence, needs [][]bool, v int) int {
	if s.Steps[v].Status != Remaining {
		return 0
	}
	last := 0
	for u := range needs {
		if needs[v][u] && !needs[u][v] {
			last = max(last, wave(s, needs, u))
		}
	}
	return last + 1
}

// A backup that a decision keeps still needs its key. Asking to retire the
// backup first, or to replace it, would contradict the decision.
func TestDecisionKeepsWhatItNeeds(t *testing.T) {
	// 4 needs 3, which needs 2, which needs 1. 5 needs 1 too.
	r := sketch(5, [2]int{4, 3}, [2]int{3, 2}, [2]int{2, 1}, [2]int{5, 1})
	r.Decisions = []Decision{{Side: "source", Node: 3, Classification: "retained", Status: "active"}}
	s := sequence(t, r)
	for i, want := range []Codes{NoReplacement | NeededByKept | NeededBySource, NoReplacement | NeededByKept, RecordedDecision | NeededBySource, NoReplacement, NoReplacement} {
		if got := s.Steps[i].Retirement; got != want {
			t.Errorf("%d: %018b, want %018b", i+1, got, want)
		}
	}
	// It is moved by now, but the decision still covers the old one.
	r.replace(3, 1)
	if s = sequence(t, r); s.Steps[1].Retirement&NeededByKept == 0 || s.Steps[2].Status != DestinationOwned {
		t.Errorf("%+v", s.Steps)
	}
	for name, d := range map[string]Decision{
		"expired":      {Side: "source", Node: 3, Classification: "retained", Status: "expired"},
		"dual running": {Side: "source", Node: 3, Classification: "dual_running", Status: "active"},
	} {
		r.Decisions = []Decision{d}
		if s = sequence(t, r); s.Steps[0].Retirement&NeededByKept != 0 || s.Steps[1].Retirement&NeededBySource == 0 {
			t.Errorf("%s: %+v", name, s.Steps)
		}
	}
}
