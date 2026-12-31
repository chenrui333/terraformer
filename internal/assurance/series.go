// SPDX-License-Identifier: Apache-2.0

package assurance

import (
	"cmp"
	"fmt"
	"hash/maphash"
	"slices"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/migration"
	"github.com/chenrui333/terraformer/internal/sorting"
)

// What became of a finding by the last review of a series.
const (
	FindingNew       = "new"
	FindingRecurring = "recurring"
	FindingReturned  = "returned" // it was solved in between
	FindingSolved    = "solved"
	FindingAccepted  = "accepted" // an expected difference in the mapping covers it
	FindingGone      = "resource_gone"
	// It is not reported any more, but the evidence cannot show why.
	FindingUnverified = "unverified"
)

var findingStates = []string{FindingNew, FindingReturned, FindingRecurring, FindingUnverified, FindingSolved, FindingAccepted, FindingGone}

// Progress describes a series of reviews. Reviews are numbered from 1, oldest
// first, in the order that the operator gave.
type Progress struct {
	Reviews     []ReviewPoint   `json:"reviews"`
	States      []StateCount    `json:"states"`
	Disappeared []Disappearance `json:"disappeared_resources"`
	Findings    []Track         `json:"findings"`
}

// ReviewPoint is one review of a series.
type ReviewPoint struct {
	Review           int  `json:"review"`
	EvidenceComplete bool `json:"evidence_complete"`
	// Whether a difference from the review before can mean progress.
	Comparable bool `json:"comparable"`
	Findings   int  `json:"findings"`
	// Resources of earlier reviews that a later complete scan of their type does
	// not show, and those whose absence nothing proves.
	Gone   int   `json:"source_gone"`
	Unseen int   `json:"source_unseen"`
	Source Tally `json:"source"`
}

type StateCount struct {
	Side  string `json:"side"`
	State string `json:"state"`
	Count int    `json:"count"`
}

// Disappearance counts resources that the last review does not show.
type Disappearance struct {
	Side    string `json:"side"`
	Type    string `json:"type"`
	Service string `json:"service"`
	// Whether a complete and newer scan of the type shows that they are gone.
	Proven bool `json:"proven"`
	Count  int  `json:"count"`
	// Source resources that had a destination owner when they were last seen.
	Replaced int `json:"replaced,omitempty"`
}

// Track is one reason on one resource, or on a side as a whole, over time.
type Track struct {
	Side    string `json:"side"`
	Node    int    `json:"node,omitempty"` // of the last review
	Type    string `json:"type,omitempty"`
	Service string `json:"service,omitempty"`
	Reason  string `json:"reason"`
	State   string `json:"state"`
	First   int    `json:"first_review"`
	Last    int    `json:"last_review"` // the last one that reports it
	Since   int    `json:"since_review"`
	// The last review that proved an absence which is unverified now.
	Confirmed int `json:"last_confirmed_review,omitempty"`
	// The last review that reported it with other details, such as another field.
	Changed int `json:"details_changed_in_review,omitempty"`
	// The mapped source resource is gone, which explains the finding.
	SourceGone bool   `json:"source_gone,omitempty"`
	Key        string `json:"key,omitempty"` // only with identities
}

type trackKey struct {
	side int
	scope
}

type track struct {
	kind                     string // catalog type
	state                    string
	node, first, last, since int
	start                    int // of the present run of reviews that report it
	proven                   int // the last review that showed its absence, since it was reported
	changed                  int
	before, now              details
	fields                   []string // that drifted
	sourceGone               bool
	primary                  bool // its resource was under review
	vague                    bool // see migration.Former
}

// details tell two findings with the same reason on one resource apart.
type details struct {
	exact, claims uint64
	identified    bool // claims were recorded
}

type resource struct {
	kind  string
	last  int
	owned bool // a source resource had a destination owner
	gone  bool
	pair  string // source key of a mapped destination resource
}

// Series follows findings through successive reviews. It keeps one review at a
// time and a compact record of all earlier ones.
type Series struct {
	seed      maphash.Seed
	points    []ReviewPoint
	completed [][2]time.Time
	newest    [2]int // numbers of the last reviews with a date, or 0
	last      reviewed
	latest    comparison // of the last two reviews
	memory    migration.Memory
	tracks    map[trackKey]*track
	seen      [2]map[string]*resource
}

// reviewed is a review with everything that was derived from it.
type reviewed struct {
	migration.PrivateReview
	sequence migration.Sequence
	found    *[2]findings
}

// comparison is nil in its parts for the first review of a series.
type comparison struct {
	earlier    *migration.Report
	sequence   *migration.Sequence // of the earlier review
	progress   migration.Progress
	difference *difference
}

func NewSeries() *Series {
	return &Series{seed: maphash.MakeSeed(), tracks: map[trackKey]*track{}, seen: [2]map[string]*resource{{}, {}}}
}

// Check rejects a review that cannot follow the last one of the series.
func (s *Series) Check(r *migration.Report) error {
	n := len(s.points)
	if n == 0 {
		return nil
	}
	if !migration.SameScopes(&s.last.Report, r) {
		return fmt.Errorf("reviews %d and %d cover different accounts, regions or partitions and cannot be compared", n, n+1)
	}
	for i, side := range []*migration.Report{r, r.Destination} {
		if at, last := side.Observation.Completed, s.newest[i]; !at.IsZero() && last > 0 && at.Before(s.completed[last-1][i]) {
			return fmt.Errorf("review %d has an older scan than review %d; list the reviews from the oldest to the newest", n+1, last)
		}
	}
	return nil
}

// Add compares the next review with the last one, and follows its findings. The
// first two can have any order, because a pair alone reports that by itself. The
// supplied scopes may be left out for a review that was read from a file.
// Outdated means that one of its scans has the wrong age.
func (s *Series) Add(next migration.PrivateReview, supplied [2]map[string]bool, outdated bool) error {
	if len(s.points) > 1 {
		if err := s.Check(&next.Report); err != nil {
			return err
		}
	}
	now, err := derive(next)
	if err != nil {
		return err
	}
	return s.add(now, supplied, outdated)
}

func derive(review migration.PrivateReview) (reviewed, error) {
	sequence, err := review.Report.Sequence()
	if err != nil {
		return reviewed{}, err
	}
	found := collect(sides(&review.Report))
	return reviewed{review, sequence, &found}, nil
}

func (s *Series) add(now reviewed, supplied [2]map[string]bool, outdated bool) error {
	r := &now.Report
	var lost migration.Lost
	if len(s.points) > 0 {
		lost = s.memory.Next(&s.last.Report, r, supplied)
		now.sequence.Forget(&lost)
	}
	settled := r.Settled(lost, outdated)
	at := len(s.points) + 1
	point := ReviewPoint{Review: at, EvidenceComplete: r.ExitCode != 3 && !outdated && !lost.Incomplete(), Source: tally(r.Nodes, &now.sequence, lost.Owners[0])}
	s.latest = comparison{}
	if at > 1 {
		progress, err := s.last.Compare(now.PrivateReview, settled)
		if err != nil {
			return err
		}
		earlier, sequence := s.last.Report, s.last.sequence
		s.latest = comparison{&earlier, &sequence, progress, compareReviews(&earlier, r, s.last.found, now.found, &progress, settled, outdated)}
		point.Comparable = s.latest.difference.measurable
	}
	var completed [2]time.Time
	for i, side := range []*migration.Report{r, r.Destination} {
		if side.Observation != nil {
			completed[i] = side.Observation.Completed
		}
		if !completed[i].IsZero() {
			s.newest[i] = at
		}
	}
	s.completed = append(s.completed, completed)

	nodes := s.observe(r, &now.sequence, at)
	s.report(r, now.found, nodes, at)
	for _, t := range s.tracks {
		if t.last == at {
			point.Findings++
		}
	}
	for i := range s.seen {
		for key, seen := range s.seen[i] {
			if seen.last == at {
				continue
			}
			seen.gone = settled.Absent(i, key, seen.kind, s.newer(i, seen.last, at))
			if i == 0 && seen.gone {
				point.Gone++
			} else if i == 0 {
				point.Unseen++
			}
		}
	}
	// It came from a mapped pair that neither scan shows. Only the mapping, which
	// no review keeps, could say whether the pair was removed or solved.
	if t := s.tracks[trackKey{0, scope{"", "insufficient_discovery"}}]; t != nil && t.last == at {
		t.vague = slices.ContainsFunc(r.Changes, func(c migration.Change) bool { return c.Left == 0 && c.Right == 0 && c.Field == "presence" })
	}
	approved, counterparts := expected(r), r.Counterparts()
	for key, t := range s.tracks {
		if t.last != at {
			s.judge(key, t, settled, nodes[key.side], r, approved, at)
			continue
		}
		if seen := s.seen[1][key.key]; key.reason == "unexpected_destination" && seen != nil {
			source := s.seen[0][seen.pair]
			t.sourceGone = source != nil && source.gone && counterparts.Missing(seen.pair, &r.Destination.Nodes[nodes[1][key.key]])
		}
	}
	s.points = append(s.points, point)
	s.last = now
	return nil
}

// Latest is what changed between the last two reviews, with identities.
func (s *Series) Latest() migration.Progress { return s.latest.progress }

func (s *Series) newer(side, before, now int) bool {
	old := s.completed[before-1][side]
	return !old.IsZero() && s.completed[now-1][side].After(old)
}

// observe records every resource under review and indexes all nodes by key.
func (s *Series) observe(r *migration.Report, sequence *migration.Sequence, at int) [2]map[string]int {
	var nodes [2]map[string]int
	for i, side := range []*migration.Report{r, r.Destination} {
		nodes[i] = make(map[string]int, len(side.Nodes))
		for j := range side.Nodes {
			n := &side.Nodes[j]
			nodes[i][n.Key] = j
			if n.Item == 0 {
				continue
			}
			seen := s.seen[i][n.Key]
			if seen == nil {
				seen = &resource{kind: n.Type}
				s.seen[i][n.Key] = seen
			}
			seen.last, seen.gone = at, false
			if i == 0 {
				seen.owned = sequence.Steps[j].Status == migration.DestinationOwned
			}
		}
	}
	if len(r.Matches) > 0 {
		left, right := byItem(r), byItem(r.Destination)
		for _, m := range r.Matches {
			if x, y := left[position{m.Type, m.Left}], right[position{m.Type, m.Right}]; x != nil && y != nil {
				s.seen[1][y.Key].pair = x.Key
			}
		}
	}
	return nodes
}

// report updates the findings that the review has.
func (s *Series) report(r *migration.Report, found *[2]findings, nodes [2]map[string]int, at int) {
	for i, side := range []*migration.Report{r, r.Destination} {
		f := &found[i]
		for _, x := range f.exact {
			t := s.touch(i, x.scope, at)
			if t == nil {
				continue
			}
			// A sum does not depend on the order.
			t.now.exact += s.hash(x.detail)
			if x.reason == "configuration_drift" && x.detail != "" {
				field, _, _ := strings.Cut(x.detail, "\x00")
				t.fields = append(t.fields, field)
			}
		}
		for x, detail := range f.claims {
			if t := s.touch(i, x.scope, at); t != nil {
				t.now.claims += s.hash(x.detail + detail)
			}
		}
		for x := range f.vague {
			s.touch(i, x, at)
		}
		for key, t := range s.tracks {
			if key.side != i || t.last != at {
				continue
			}
			t.now.identified = f.claims != nil
			if t.state == FindingRecurring && t.start < at &&
				(t.now.exact != t.before.exact || t.now.identified && t.before.identified && t.now.claims != t.before.claims) {
				t.changed = at
			}
			t.before, t.now, t.node = t.now, details{}, 0
			t.primary, t.vague = false, false
			if j, ok := nodes[i][key.key]; ok && key.key != "" {
				n := &side.Nodes[j]
				t.node = n.Number
				t.kind, _ = describe(n)
				t.primary = n.Item != 0
			}
		}
	}
}

// touch notes that a review reports a finding. It returns nil for one that a
// person already decided, and for text that this program never wrote.
func (s *Series) touch(side int, where scope, at int) *track {
	key := trackKey{side, where}
	t := s.tracks[key]
	if t != nil && t.last == at {
		return t
	}
	switch {
	case t == nil:
		if !migration.KnownReason(where.reason) || !blocks(where.reason) {
			return nil
		}
		t = &track{first: at, start: at, state: FindingNew}
		if at == 1 {
			t.state = FindingRecurring
		}
		s.tracks[key] = t
	case t.last < at-1 && t.proven != 0:
		t.state, t.start = FindingReturned, at
	default: // reported all the time, or nothing showed that it was solved
		t.state = FindingRecurring
	}
	t.last, t.since, t.proven, t.fields = at, t.start, 0, nil
	return t
}

func (s *Series) hash(text string) uint64 { return maphash.String(s.seed, text) }

// expected lists the fields whose difference the mapping approves.
func expected(r *migration.Report) map[string]bool {
	approved := make(map[string]bool)
	if !slices.ContainsFunc(r.Changes, func(c migration.Change) bool { return c.Kind == "expected" }) {
		return approved
	}
	left, right := byItem(r), byItem(r.Destination)
	for _, c := range r.Changes {
		if c.Kind != "expected" {
			continue
		}
		// Only a pair can have one, and the two keys are never the same.
		for _, n := range []*migration.Node{left[position{c.Type, c.Left}], right[position{c.Type, c.Right}]} {
			if n != nil {
				approved[n.Key+"\x00"+c.Field] = true
			}
		}
	}
	return approved
}

// judge decides why a review does not have a finding any more.
func (s *Series) judge(key trackKey, t *track, settled *migration.Settled, nodes map[string]int, r *migration.Report, approved map[string]bool, at int) {
	var now *migration.Node
	t.node = 0
	if j, shown := nodes[key.key]; shown && key.key != "" {
		now = &[2]*migration.Report{r, r.Destination}[key.side].Nodes[j]
		t.node = now.Number
	}
	last := t.last
	if seen := s.seen[key.side][key.key]; seen != nil && seen.last != at {
		last = max(last, seen.last) // a resource that is gone was seen since
	}
	state := FindingUnverified
	switch settled.Judge(migration.Former{Side: key.side, Key: key.key, Type: t.kind, Primary: t.primary, Reason: key.reason, Vague: t.vague,
		Newer: [2]bool{s.newer(0, last, at), s.newer(1, last, at)}}, now) {
	case migration.Gone:
		state = FindingGone
	case migration.Solved:
		state = FindingSolved
		if slices.ContainsFunc(t.fields, func(field string) bool { return approved[key.key+"\x00"+field] }) {
			state = FindingAccepted
		}
	}
	if state != t.state {
		t.state, t.since = state, at
	}
	if state != FindingUnverified {
		t.proven = at
	}
}

// Progress sums up the series. Identities stay out unless they are asked for.
func (s *Series) Progress(show bool) *Progress {
	names := [2]string{"source", "destination"}
	p := &Progress{Reviews: slices.Clone(s.points), States: []StateCount{}, Disappeared: []Disappearance{}, Findings: make([]Track, 0, len(s.tracks))}
	keys := make([]trackKey, 0, len(s.tracks))
	for key := range s.tracks {
		keys = append(keys, key)
	}
	sorting.Func(keys, func(a, b trackKey) int {
		return cmp.Or(cmp.Compare(a.side, b.side), strings.Compare(a.key, b.key), strings.Compare(a.reason, b.reason))
	})
	var counts [2][]int
	counts[0], counts[1] = make([]int, len(findingStates)), make([]int, len(findingStates))
	for _, key := range keys {
		t := s.tracks[key]
		row := Track{Side: names[key.side], Node: t.node, Type: t.kind, Reason: key.reason, State: t.state, First: t.first, Last: t.last, Since: t.since,
			Changed: t.changed, SourceGone: t.sourceGone && t.last == len(s.points)}
		if spec, ok := inventory.Lookup(t.kind); ok {
			row.Service = spec.Service
		}
		if t.state == FindingUnverified {
			row.Confirmed = t.proven
		}
		if show {
			row.Key = key.key
		}
		p.Findings = append(p.Findings, row)
		counts[key.side][slices.Index(findingStates, t.state)]++
	}
	for i, side := range names {
		for j, state := range findingStates {
			if n := counts[i][j]; n > 0 {
				p.States = append(p.States, StateCount{side, state, n})
			}
		}
		start := len(p.Disappeared)
		for _, seen := range s.seen[i] {
			if seen.last == len(s.points) {
				continue
			}
			at := start
			for at < len(p.Disappeared) && (p.Disappeared[at].Type != seen.kind || p.Disappeared[at].Proven != seen.gone) {
				at++ // few types at most
			}
			if at == len(p.Disappeared) {
				spec, _ := inventory.Lookup(seen.kind)
				p.Disappeared = append(p.Disappeared, Disappearance{Side: side, Type: seen.kind, Service: spec.Service, Proven: seen.gone})
			}
			line := &p.Disappeared[at]
			line.Count++
			if seen.owned {
				line.Replaced++
			}
		}
		sorting.Func(p.Disappeared[start:], func(a, b Disappearance) int {
			if a.Proven != b.Proven {
				if b.Proven {
					return -1
				}
				return 1
			}
			return strings.Compare(a.Type, b.Type)
		})
	}
	return p
}

// count sums the findings of both sides in one state.
func (p *Progress) count(state string) int {
	total := 0
	for _, s := range p.States {
		if s.State == state {
			total += s.Count
		}
	}
	return total
}
