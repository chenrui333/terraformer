// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/sorting"
)

// Observation is emitted only with explicit identity disclosure. Lineage
// fingerprints correlate workspaces independently of flag order.
type Observation struct {
	Account   string    `json:"account"`
	Region    string    `json:"region"`
	Partition string    `json:"partition"`
	Completed time.Time `json:"completed_at"`
	Lineages  []string  `json:"lineages"`
	// Nil in reviews from versions that did not record claims, or if there
	// were too many. Then ClaimsOmitted counts them.
	Claims        []Claim `json:"claims,omitzero"`
	ClaimsOmitted int     `json:"claims_omitted,omitzero"`
	// Unresolved counts state resources that could own an object of a scanned
	// type but cannot be matched to one. It never depends on the claims kept.
	Unresolved int `json:"unresolved_claims,omitzero"`
}

func observation(s inventory.Snapshot, a *adoption.Report) *Observation {
	o := &Observation{Account: s.Account, Region: s.Region, Partition: inventory.AWSPartition(s.Region)}
	if s.Provenance != nil {
		o.Partition = s.Provenance.Partition
		o.Completed = s.Provenance.CompletedAt
	}
	if a != nil {
		o.Lineages = a.LineageIDs
	}
	return o
}

type Event struct {
	Side    string `json:"side"`
	Kind    string `json:"kind"`
	Type    string `json:"type,omitempty"`
	Service string `json:"service,omitempty"`
	Stage   int    `json:"stage,omitempty"`
	Key     string `json:"key,omitempty"`
	code    int
}

// Insufficient reports evidence that cannot establish whether anything changed.
func (e Event) Insufficient() bool { return e.code == 3 }

// Changed reports a definite difference between the two reviews.
func (e Event) Changed() bool { return e.code == 2 }

type Progress struct {
	Version  int     `json:"version"`
	ExitCode int     `json:"exit_code"`
	Events   []Event `json:"events"`
	// Evidence that only earlier reviews had.
	Lost Lost `json:"-"`
}

type position struct {
	kind string
	item int
}
type fieldFinding struct {
	kind, source, destination, field, outcome string
}

// assessment indexes one side by position in its nodes. A large review has far
// more nodes and edges than anything else, so neither gets a copy of its keys.
type assessment struct {
	scope        *Observation
	opposite     *Observation
	coverage     map[string]string
	nodes        []Node
	objects      map[string]int
	paired       map[int]string
	decisions    []string
	fields       map[fieldFinding]int
	dependencies []dependency
	reasons      []string
	outcome      int
}

type dependency struct {
	from, to int32 // positions in nodes
	inferred int32 // 1 if the reference was not observed directly
}

// owners lists the lineages that claim a node, sorted. A lineage is empty if
// its state had none.
func (a *assessment) owners(n *Node) []string {
	if len(n.States)+len(n.OtherStates) == 0 {
		return nil
	}
	list := make([]string, 0, len(n.States)+len(n.OtherStates))
	for _, state := range n.States {
		list = append(list, a.scope.Lineages[state-1])
	}
	for _, state := range n.OtherStates {
		lineage := a.opposite.Lineages[state-1]
		if lineage != "" {
			lineage = "other:" + lineage
		}
		list = append(list, lineage)
	}
	slices.Sort(list)
	return list
}

func (a *assessment) object(key string) *Node {
	if i, ok := a.objects[key]; ok {
		return &a.nodes[i]
	}
	return nil
}

// sameDependencies compares by key, because positions belong to one review.
func (a *assessment) sameDependencies(b *assessment) bool {
	return slices.EqualFunc(a.dependencies, b.dependencies, func(x, y dependency) bool {
		return x.inferred == y.inferred && a.nodes[x.from].Key == b.nodes[y.from].Key && a.nodes[x.to].Key == b.nodes[y.to].Key
	})
}

const privateReviewLimit = 512 << 20

var (
	errTooLarge          = errors.New("private review exceeds the 512 MiB limit; reduce the review scope")
	errInvalidAssessment = errors.New("expected a complete two-sided version 2 review with --show-identities and scoped observations")
	errInconsistent      = errors.New("inconsistent private review: findings do not agree with the reported outcomes")
)

// Decode both report levels in one pass. A missing exit code is not success;
// impact may be explicitly null, but omission must not look like that null.
var reviewDecoder = json.UnmarshalFromFunc(func(d *jsontext.Decoder, r *Report) error {
	if d.StackDepth() > 1 {
		return errInvalidAssessment
	}
	type fields Report
	wire := struct {
		*fields
		ExitCode *int `json:"exit_code"`
	}{fields: (*fields)(r)}
	r.Impact = []int{-1} // impossible node number, replaced by null or an array
	if err := json.UnmarshalDecode(d, &wire); err != nil {
		return err
	}
	if wire.ExitCode == nil || r.Edges == nil || r.Changes == nil || len(r.Impact) > 0 && r.Impact[0] < 1 {
		return errInvalidAssessment
	}
	switch *wire.ExitCode {
	case 0, 2, 3, 5, 6:
		r.ExitCode = *wire.ExitCode
	default:
		return errInvalidAssessment
	}
	return nil
})

func indexReview(r *Report, destination bool, opposite *Observation) (assessment, map[position]int, error) {
	items := 0
	for i := range r.Nodes {
		if r.Nodes[i].Item != 0 {
			items++
		}
	}
	a := assessment{scope: r.Observation, opposite: opposite, coverage: map[string]string{}, nodes: r.Nodes, objects: make(map[string]int, items), reasons: r.Reasons, outcome: r.ExitCode}
	positions := make(map[position]int, items)
	slices.Sort(a.reasons)
	if a.scope == nil || a.scope.Account == "" || a.scope.Region == "" || len(r.Coverage) == 0 || r.Nodes == nil || r.Reasons == nil {
		return a, nil, errInvalidAssessment
	}
	if a.scope.Partition == "" {
		if a.scope.Region == "global" {
			return a, nil, errors.New("global inventory has no partition; rescan with --snapshot-version 2")
		}
		return a, nil, errors.New("private review is missing the AWS partition")
	}
	for _, c := range r.Coverage {
		if _, exists := a.coverage[c.Type]; exists {
			return a, nil, errInvalidAssessment
		}
		status := c.Source
		if destination {
			status = c.Destination
		}
		a.coverage[c.Type] = status
	}
	for i := range r.Nodes {
		n := &r.Nodes[i]
		if n.Item == 0 {
			continue
		}
		parts := strings.Split(n.Key, "/")
		pos := position{n.Type, n.Item}
		_, repeated := a.objects[n.Key]
		_, occupied := positions[pos]
		if len(parts) != 5 || parts[0] != "aws" || parts[2] != a.scope.Region || parts[3] != n.Type || parts[4] == "" || n.Item < 1 || repeated || occupied || a.coverage[n.Type] == "" || n.Reasons == nil {
			return a, nil, errInvalidAssessment
		}
		if _, ok := inventory.Lookup(n.Type); !ok {
			return a, nil, errInvalidAssessment
		}
		a.objects[n.Key] = i
		positions[pos] = i
		for _, state := range n.States {
			if state < 1 || state > len(a.scope.Lineages) {
				return a, nil, errInvalidAssessment
			}
		}
		for _, state := range n.OtherStates {
			if opposite == nil || state < 1 || state > len(opposite.Lineages) {
				return a, nil, errInvalidAssessment
			}
		}
	}
	// Context nodes cannot substitute for an empty primary inventory.
	if len(a.objects) == 0 && (a.outcome != 3 || !slices.Contains(a.reasons, "no_observations")) {
		return a, nil, errInvalidAssessment
	}
	return a, positions, nil
}

// PrivateReview is a validated, identity-bearing bilateral report ready to compare.
type PrivateReview struct {
	Report Report
	sides  [2]assessment
}

// ReadPrivate accepts exactly the private reports that Diff can join.
func ReadPrivate(input io.Reader) (PrivateReview, error) {
	var r Report
	sides, err := decodeReview(input, &r, privateReviewLimit)
	if err != nil {
		return PrivateReview{}, err
	}
	return PrivateReview{r, sides}, nil
}

// ReadPrevious also rejects a review whose resources omit required fields or
// contradict their own findings. Defaults would hide a former blocker.
func ReadPrevious(input io.Reader) (PrivateReview, error) {
	var r Report
	sides, err := decodeReview(input, &r, privateReviewLimit, nodeDecoder)
	if err != nil {
		return PrivateReview{}, err
	}
	if !r.agrees() {
		return PrivateReview{}, errInconsistent
	}
	return PrivateReview{r, sides}, nil
}

// agrees reports whether the findings of both sides explain their outcomes.
func (r *Report) agrees() bool {
	for i, side := range []*Report{r, r.Destination} {
		if slices.ContainsFunc(side.Reasons, Blocks) != (side.ExitCode != 0) || !consistent(r, side, i == 1) {
			return false
		}
		for i := range side.Nodes {
			if n := &side.Nodes[i]; n.Blocked != slices.ContainsFunc(n.Reasons, Blocks) || n.Blocked && n.Item != 0 && side.ExitCode == 0 {
				return false
			}
		}
	}
	return true
}

// IndexReview prepares a report built in memory. It applies the checks of
// ReadPrivate that such a report can fail.
func IndexReview(r Report) (PrivateReview, error) {
	sides, err := index(&r)
	if err != nil {
		return PrivateReview{}, err
	}
	return PrivateReview{r, sides}, nil
}

var nodeDecoder = json.UnmarshalFromFunc(func(d *jsontext.Decoder, n *Node) error {
	type fields Node
	wire := struct {
		*fields
		Ownership  *string   `json:"ownership"`
		Dependents *int      `json:"dependents"`
		Stage      *int      `json:"stage"`
		States     *[]int    `json:"states"`
		Reasons    *[]string `json:"reasons"`
		Blocked    *bool     `json:"blocked"`
	}{fields: (*fields)(n)}
	if err := json.UnmarshalDecode(d, &wire); err != nil {
		return err
	}
	if wire.Ownership == nil || wire.Dependents == nil || wire.Stage == nil || wire.States == nil || wire.Reasons == nil || wire.Blocked == nil {
		return errInvalidAssessment
	}
	n.Ownership, n.Dependents, n.Stage = *wire.Ownership, *wire.Dependents, *wire.Stage
	if n.Item == 0 && n.Type != "" {
		return errInvalidAssessment // only resources under review have one
	}
	n.States, n.Reasons, n.Blocked = *wire.States, *wire.Reasons, *wire.Blocked
	return nil
})

// Track transport failures separately from syntax errors. A reader can return
// an error with its last bytes, even if those bytes complete a valid review.
type reviewReader struct {
	io.LimitedReader
	failed bool
}

func (r *reviewReader) Read(p []byte) (int, error) {
	n, err := r.LimitedReader.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		r.failed = true
	}
	return n, err
}

func decodeReview(input io.Reader, r *Report, limit int64, extra ...*json.Unmarshalers) ([2]assessment, error) {
	limited := reviewReader{LimitedReader: io.LimitedReader{R: input, N: limit + 1}}
	decoders := json.JoinUnmarshalers(append(extra, reviewDecoder)...)
	err := json.UnmarshalRead(&limited, r, json.RejectUnknownMembers(true), json.WithUnmarshalers(decoders))
	// A limit inside a token can also look like truncated JSON. Never include
	// the decoder's input fragments, object keys or the reader's path.
	var syntax *jsontext.SyntacticError
	switch {
	case limited.N == 0:
		return [2]assessment{}, errTooLarge
	case limited.failed:
		return [2]assessment{}, errors.New("cannot read private review")
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return [2]assessment{}, errors.New("truncated private review JSON")
	case errors.As(err, &syntax):
		return [2]assessment{}, errors.New("invalid JSON in private review")
	case err != nil:
		return [2]assessment{}, errInvalidAssessment
	}
	return index(r)
}

func index(r *Report) ([2]assessment, error) {
	var sides [2]assessment
	if r.Version != 2 || r.Destination == nil || r.Destination.Destination != nil || r.Destination.Version != 1 {
		return sides, errInvalidAssessment
	}
	reports := [2]*Report{r, r.Destination}
	var positions [2]map[position]int
	for i, report := range reports {
		a, items, err := indexReview(report, i == 1, reports[1-i].Observation)
		if err != nil {
			return sides, err
		}
		sides[i], positions[i] = a, items
	}
	for i, report := range reports {
		numbered, err := numbers(report.Nodes)
		if err != nil {
			return sides, err
		}
		a := &sides[i]
		a.dependencies = make([]dependency, len(report.Edges))
		for j, e := range report.Edges {
			from, ok := numbered(e.From)
			to, found := numbered(e.To)
			if !ok || !found {
				return sides, errInvalidAssessment
			}
			a.dependencies[j] = dependency{from: from, to: to}
			if e.Inferred {
				a.dependencies[j].inferred = 1
			}
		}
		sorting.Func(a.dependencies, func(x, y dependency) int {
			return cmp.Or(strings.Compare(a.nodes[x.from].Key, a.nodes[y.from].Key), strings.Compare(a.nodes[x.to].Key, a.nodes[y.to].Key), cmp.Compare(x.inferred, y.inferred))
		})
		for _, d := range r.Decisions {
			if d.Side != "source" && d.Side != "destination" || !validClass(d.Classification) || len(d.Fingerprint) != 64 {
				return sides, errInvalidAssessment
			}
			if (d.Side == "destination") != (i == 1) {
				continue
			}
			if _, ok := numbered(d.Node); d.Node != 0 && !ok {
				return sides, errInvalidAssessment
			}
			a.decisions = append(a.decisions, d.Classification+":"+d.Status+":"+d.Fingerprint)
		}
		slices.Sort(a.decisions)
	}
	// The outer report owns comparison findings. Match both endpoints by
	// physical key, never by their positions in the original collections.
	if len(r.Destination.Changes) != 0 {
		return sides, errInvalidAssessment
	}
	// at returns the key of an endpoint, or "" if it was not observed.
	at := func(i int, kind string, item int) string {
		if node, ok := positions[i][position{kind, item}]; ok {
			return sides[i].nodes[node].Key
		}
		return ""
	}
	if len(r.Changes) > 0 {
		sides[0].fields = make(map[fieldFinding]int, len(r.Changes))
		for _, change := range r.Changes {
			left, right := at(0, change.Type, change.Left), at(1, change.Type, change.Right)
			if change.Left != 0 && left == "" || change.Right != 0 && right == "" {
				return sides, errInvalidAssessment
			}
			sides[0].fields[fieldFinding{change.Type, left, right, change.Field, change.Kind}]++
		}
	}
	for i := range sides {
		sides[i].paired = make(map[int]string, len(r.Matches))
	}
	for _, m := range r.Matches {
		left, okLeft := positions[0][position{m.Type, m.Left}]
		right, okRight := positions[1][position{m.Type, m.Right}]
		if !okLeft || !okRight || sides[0].paired[left] != "" || sides[1].paired[right] != "" {
			return sides, errInvalidAssessment
		}
		sides[0].paired[left] = r.Destination.Nodes[right].Key
		sides[1].paired[right] = r.Nodes[left].Key
	}
	return sides, nil
}

// numbers resolves node numbers to positions. They agree in every review that
// this package builds, but a file may number its nodes differently.
func numbers(nodes []Node) (func(int) (int32, bool), error) {
	var index map[int]int32
	for i := range nodes {
		n := &nodes[i]
		if n.Number <= 0 || n.Key == "" {
			return nil, errInvalidAssessment
		}
		if index == nil && n.Number == i+1 {
			continue
		}
		if index == nil {
			index = make(map[int]int32, len(nodes))
			for j := range nodes[:i] {
				index[j+1] = int32(j)
			}
		}
		if _, repeated := index[n.Number]; repeated {
			return nil, errInvalidAssessment
		}
		index[n.Number] = int32(i)
	}
	return func(number int) (int32, bool) {
		if index != nil {
			i, ok := index[number]
			return i, ok
		}
		return int32(number - 1), number > 0 && number <= len(nodes) //nolint:gosec // The size limit of a review bounds its nodes.
	}, nil
}

// Diff never compares node numbers, stage numbers or state ordinals as IDs.
func Diff(before, after io.Reader, show bool) (Progress, error) {
	old, err := ReadPrivate(before)
	if err != nil {
		return Progress{}, err
	}
	current, err := ReadPrivate(after)
	if err != nil {
		return Progress{}, err
	}
	p, err := old.Compare(current, current.Report.Settled(new(Memory).Next(&old.Report, &current.Report, [2]map[string]bool{}), false))
	if !show {
		p.Redact()
	}
	return p, err
}

// Redact drops the identities.
func (p *Progress) Redact() {
	for i := range p.Events {
		p.Events[i].Key = ""
	}
}

// SameScopes reports whether two reviews cover the same accounts and regions.
func SameScopes(a, b *Report) bool {
	for i, x := range []*Report{a, a.Destination} {
		y := [2]*Report{b, b.Destination}[i]
		if x.Observation.Account != y.Observation.Account || x.Observation.Region != y.Observation.Region || x.Observation.Partition != y.Observation.Partition {
			return false
		}
	}
	return true
}

// Newer reports for each side whether its main scan ended after an earlier one.
func (r *Report) Newer(earlier *Report) (newer [2]bool) {
	for i, side := range []*Report{r, r.Destination} {
		before := [2]*Report{earlier, earlier.Destination}[i].Observation.Completed
		newer[i] = !before.IsZero() && side.Observation.Completed.After(before)
	}
	return newer
}

// ErrScopes rejects reviews of different places.
var ErrScopes = errors.New("review scopes changed; compare the same accounts, regions and partitions")

// Compare reports what changed from r to the later review, whose judge knows
// what else is missing. The events carry identities.
func (r PrivateReview) Compare(after PrivateReview, settled *Settled) (Progress, error) {
	p := Progress{Version: 1, Events: []Event{}}
	if !SameScopes(&r.Report, &after.Report) {
		return Progress{}, ErrScopes
	}
	p.Lost = settled.Lost
	newer := after.Report.Newer(&r.Report)
	for i, side := range []string{"source", "destination"} {
		a, b := &r.sides[i], &after.sides[i]
		add := func(kind string, n *Node, code int) {
			e := Event{Side: side, Kind: kind, code: code}
			if n != nil {
				e.Type = n.Type
				e.Stage = n.Stage
				spec, _ := inventory.Lookup(n.Type)
				e.Service = spec.Service
				e.Key = n.Key
			}
			p.Events = append(p.Events, e)
			p.ExitCode = max(p.ExitCode, code)
		}
		stale := !newer[i]
		if stale {
			add("freshness_unverified", nil, 3)
		}
		if !maps.Equal(a.fields, b.fields) {
			add("configuration_changed", nil, 2)
		}
		if !slices.Equal(a.decisions, b.decisions) {
			add("policy_changed", nil, 2)
		}
		if !a.sameDependencies(b) {
			add("dependencies_changed", nil, 2)
		}
		if !maps.Equal(a.coverage, b.coverage) {
			add("coverage_changed", nil, 3)
		}
		if !slices.Equal(a.reasons, b.reasons) || a.outcome != b.outcome {
			add("review_findings_changed", nil, 2)
		}
		if b.outcome == 3 {
			add("incomplete_review", nil, 3)
		}
		for _, status := range b.coverage {
			if status != inventory.Complete {
				add("incomplete_coverage", nil, 3)
				break
			}
		}
		keys := make([]string, 0, len(a.objects)+len(b.objects))
		for k := range a.objects {
			keys = append(keys, k)
		}
		for k := range b.objects {
			if _, ok := a.objects[k]; !ok {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		for _, key := range keys {
			x, y := a.object(key), b.object(key)
			var before, now []string
			if x != nil {
				before = a.owners(x)
			}
			if y != nil {
				now = b.owners(y)
			}
			unknownLineage := slices.Contains(before, "") || slices.Contains(now, "")
			if unknownLineage {
				if y != nil {
					add("lineage_unverified", y, 3)
				} else {
					add("lineage_unverified", x, 3)
				}
			}
			switch {
			case x == nil:
				add("new_observation", y, 2)
			case y == nil:
				if settled.Absent(i, x.Type, !stale) {
					add("missing_from_complete_scan", x, 2)
				} else {
					add("observation_unavailable", x, 3)
				}
			default:
				if b.coverage[y.Type] != inventory.Complete {
					add("incomplete_evidence", y, 3)
				}
				if a.paired[a.objects[key]] != b.paired[b.objects[key]] {
					add("mapping_evidence_changed", y, 2)
				}
				if x.Ownership != y.Ownership || !unknownLineage && !slices.Equal(before, now) {
					add("ownership_changed", y, 2)
				}
				vague := slices.Contains(before, "")
				if x.Blocked && !y.Blocked && !slices.ContainsFunc(x.Reasons, func(reason string) bool {
					return Blocks(reason) && settled.Judge(Former{Side: i, Key: key, Type: x.Type, Primary: true, Reason: reason, Vague: vague, Newer: newer}, y) != Solved
				}) {
					add("blocker_resolved", y, 2)
				}
				if x.Blocked && y.Blocked {
					add("recurring_blocker", y, 0)
				}
				if !x.Blocked && y.Blocked {
					add("new_blocker", y, 2)
				}
				for _, reason := range []string{"configuration_drift", "missing_dependency", "insufficient_discovery", "duplicate_ownership", "cross_state_conflict"} {
					if slices.Contains(y.Reasons, reason) && !slices.Contains(x.Reasons, reason) {
						add(reason, y, 2)
					}
				}
				if !slices.Equal(x.Reasons, y.Reasons) {
					add("findings_changed", y, 2)
				}
				if x.Stage != y.Stage {
					add("stage_changed", y, 2)
				}
			}
		}
	}
	return p, nil
}
