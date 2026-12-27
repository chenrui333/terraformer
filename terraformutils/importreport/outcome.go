// SPDX-License-Identifier: Apache-2.0

package importreport

import (
	"cmp"
	"encoding/json"
	"io"
	"maps"
	"regexp"
	"slices"
	"time"

	"github.com/chenrui333/terraformer/internal/sorting"
	terraformerVersion "github.com/chenrui333/terraformer/version"
)

// An Outcome is the part of a report that is safe to publish. It has counts,
// types and codes, but no names, IDs, values or error text.
// docs/schemas/import-outcome-v1.schema.json describes its encoding.
type Outcome struct {
	Version     int      `json:"version"`
	Terraformer string   `json:"terraformer"`
	Command     string   `json:"command"`
	StartedAt   string   `json:"started_at"`
	DurationMs  int      `json:"duration_ms"`
	Strict      bool     `json:"strict"`
	Accepted    []Reason `json:"accepted"`
	Complete    bool     `json:"complete"`
	Published   bool     `json:"published"`
	// IDs that matched nothing in any scope, and other filters that did not.
	NotFound         int            `json:"not_found"`
	UnmatchedFilters int            `json:"unmatched_filters"`
	Scopes           []ScopeOutcome `json:"scopes"`
	Limits           []Limit        `json:"limits"`
}

// A ScopeOutcome covers one region, project or account of a command.
type ScopeOutcome struct {
	Provider string           `json:"provider"`
	Region   string           `json:"region,omitempty"`
	Complete bool             `json:"complete"`
	Output   Output           `json:"output"`
	Counts   Counts           `json:"counts"`
	Reasons  []ReasonCount    `json:"reasons"`
	Services []ServiceOutcome `json:"services"`
	blocked  bool
}

// Output says what a scope writes and where. Location is a path pattern.
type Output struct {
	Published bool `json:"published"`
	// Outcome always sets the status. Releases before v0.23.0 do not have it.
	Status   OutputStatus `json:"status,omitempty"`
	Kind     string       `json:"kind"`
	State    string       `json:"state"`
	Location string       `json:"location"`
}

// An OutputStatus says what a scope wrote and what is left to do.
type OutputStatus string

const (
	// The new output is live and complete.
	OutputPublished OutputStatus = "published"
	// Terraformer did not try to write it. Its files are as before.
	OutputWithheld OutputStatus = "withheld"
	// Discovery, a check or the write failed. Its files are as before.
	OutputFailed OutputStatus = "failed"
	// This or an earlier import left a journal. terraformer recover must
	// finish it. If Published is true, the new output is live and complete.
	OutputNeedsRecovery OutputStatus = "needs-recovery"
)

type Counts struct {
	Requested int `json:"requested"`
	Observed  int `json:"observed"`
	Imported  int `json:"imported"`
	Skipped   int `json:"skipped"`
	Failed    int `json:"failed"`
}

// A ServiceStatus says how far a service got.
type ServiceStatus string

const (
	ServicePublished  ServiceStatus = "published"
	ServiceWithheld   ServiceStatus = "withheld"
	ServiceFailed     ServiceStatus = "failed"
	ServiceNotStarted ServiceStatus = "not-started"
)

type ServiceOutcome struct {
	Service  string        `json:"service"`
	Status   ServiceStatus `json:"status"`
	Complete bool          `json:"complete"`
	Counts   Counts        `json:"counts"`
	Reasons  []ReasonCount `json:"reasons"`
	Notes    []Note        `json:"notes,omitempty"`
}

// A Note counts a change to imported objects. It leaves nothing out, so it does
// not make an import incomplete.
type Note struct {
	Code      string `json:"code"`
	Type      string `json:"type"`
	Arguments int    `json:"arguments"`
}

const noteRejected = "rejected-values"

// A ReasonCount counts what one reason left out.
type ReasonCount struct {
	Code        Reason `json:"code"`
	Effect      string `json:"effect"`
	Expected    bool   `json:"expected"`
	Requested   bool   `json:"requested,omitempty"`
	Accepted    bool   `json:"accepted"`
	Type        string `json:"type,omitempty"`
	Objects     int    `json:"objects"`
	UnreadLists int    `json:"unread_lists"`
	Action      string `json:"action"`
}

const (
	effectSkipped = "skipped"
	effectFailed  = "failed"
	effectMissing = "missing"
)

// blocks reports that --strict must refuse the import.
func (r *ReasonCount) blocks() bool { return !r.Expected && !r.Accepted }

// A Limit names something that the outcome does not prove.
type Limit struct {
	Code string `json:"code"`
	Text string `json:"text"`
}

var (
	outcomeLimits = []Limit{
		{"requested-only", "Terraformer checked only the requested services, regions and filters."},
		{"unreported-omissions", "Discovery of some services can leave objects out without reporting them. The counts cover reported omissions."},
		{"unmatched-filters", "Only ID filters must match something. unmatched_filters counts the others."},
	}
	limitReplay  = Limit{"saved-plan", "This command used a saved plan. What discovery left out of the plan is not known."}
	limitStopped = Limit{"stopped-early", "The command stopped at an error. Regions, projects and services that it did not reach are missing here or not started."}
)

// unrecognized stands for a provider or service that Terraformer does not
// know. Its text came from the user and could be anything.
const unrecognized = "unrecognized"

type scope struct {
	provider, region string
	output           Output
	requested        int
	start            int // first event
	cancelled        bool
	unfinished       bool
	services         []*service
	failures         []ReasonCount
	skips            Skips    // what belongs to no service
	requests         []string // keys of Report.requests
}

// A Request is an ID that a filter names.
type Request struct {
	Key string // the same in every service and scope
	// Type is the short type of the filter, FullType the Terraform type if
	// the provider has it. ID is private.
	Type, FullType, ID string
	Found              bool
	Parent             bool // the ID names a parent of something that was found
}

type service struct {
	name       string
	recognized bool
	discovered bool
	requested  int
	observed   int
	imported   int
	skips      *Skips
	emits      map[string]bool // short types that discovery returned
}

func (r *Report) current() *scope {
	if len(r.scopes) == 0 {
		return nil
	}
	return r.scopes[len(r.scopes)-1]
}

func (r *Report) service(name string) *service {
	s := r.current()
	if s == nil {
		return nil
	}
	if i := slices.IndexFunc(s.services, func(s *service) bool { return s.name == name }); i >= 0 {
		return s.services[i]
	}
	added := &service{name: name, skips: &Skips{}}
	s.services = append(s.services, added)
	return added
}

// The form of AWS and Google Cloud regions.
var regionName = regexp.MustCompile(`^((aws-)?global|[a-z]{2,4}(-[a-z]+)+-[0-9]+|[a-z]+-[a-z]+[0-9]+)$`)

// BeginScope starts the part of the outcome that later calls and events
// describe. Imports without a scope only have events. The filters of the scope
// name the given number of IDs.
func (r *Report) BeginScope(provider string, requested int, output Output) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.scopes = append(r.scopes, &scope{provider: cmp.Or(provider, unrecognized), requested: requested, output: output, start: len(r.Events)})
}

// AcceptTarget records what the current scope reads. Call it only after the
// provider accepted its arguments: they can select another provider name, and
// until then the region is text that the user typed.
func (r *Report) AcceptTarget(provider, region string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.current()
	if s == nil {
		return
	}
	s.provider = cmp.Or(provider, s.provider)
	if regionName.MatchString(region) {
		s.region = region
	}
}

// RequestService adds a service. Until RecognizeService confirms its name, the
// outcome does not print it.
func (r *Report) RequestService(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.service(name)
}

func (r *Report) RecognizeService(name string) *Skips {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.service(name)
	if s == nil {
		return nil
	}
	s.recognized = true
	return s.skips
}

// CountScope adds a skip that belongs to no single service.
func (r *Report) CountScope(skip Skip) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s := r.current(); s != nil {
		s.skips.Add(skip)
	}
}

// ServiceSkips returns the collector of a service in the current scope, or nil.
func (r *Report) ServiceSkips(name string) *Skips {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.current()
	if s == nil {
		return nil
	}
	if i := slices.IndexFunc(s.services, func(s *service) bool { return s.name == name }); i >= 0 {
		return s.services[i].skips
	}
	return nil
}

// ServiceDiscovered records a completed discovery. The skips that it reported
// count as observed. Later skips are among the objects already.
func (r *Report) ServiceDiscovered(name string, requested, objects int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s := r.service(name); s != nil {
		s.discovered, s.requested, s.observed = true, requested, objects
		for _, skip := range s.skips.All() {
			s.observed += skip.Objects
		}
	}
}

// ScopePublished records the output of the scope with the given index.
func (r *Report) ScopePublished(index int, services map[string]int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if index < 0 || index >= len(r.scopes) {
		return
	}
	scope := r.scopes[index]
	scope.output.Published = true
	for _, s := range scope.services {
		s.imported = services[s.name]
	}
}

// ScopeUnfinished records that a scope needs recovery.
func (r *Report) ScopeUnfinished(index int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if index >= 0 && index < len(r.scopes) {
		r.scopes[index].unfinished = true
	}
}

// CurrentScope returns the index of the last scope, or -1.
func (r *Report) CurrentScope() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.scopes) - 1
}

// Requested records what the ID filters matched in one service. An ID counts as
// found if any service of any scope found it.
func (r *Report) Requested(name string, requests []Request, types map[string]bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	scope := r.current()
	if scope == nil || len(requests) == 0 {
		return
	}
	if r.requests == nil {
		r.requests, r.emitted = make(map[string]*Request), make(map[string]bool)
	}
	r.service(name).emits = types
	for typ := range types {
		r.emitted[typ] = true
	}
	for _, request := range requests {
		known := r.requests[request.Key]
		if known == nil {
			known = &Request{Key: request.Key, Type: request.Type, FullType: request.FullType, ID: request.ID}
			r.requests[request.Key] = known
		}
		known.Found = known.Found || request.Found
		known.Parent = known.Parent || request.Parent
		if !slices.Contains(scope.requests, request.Key) {
			scope.requests = append(scope.requests, request.Key)
		}
	}
}

// AttributeFilters records which filters on other fields matched something.
func (r *Report) AttributeFilters(matched map[string]bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(matched) != 0 && r.attributes == nil {
		r.attributes = make(map[string]bool)
	}
	for key, found := range matched {
		r.attributes[key] = r.attributes[key] || found
	}
}

// Without every answer, an ID that nobody found can still exist.
func (r *Report) answered() bool {
	return !r.stopped && !slices.ContainsFunc(r.scopes, func(s *scope) bool {
		return s.cancelled || len(s.failures) != 0 || slices.ContainsFunc(s.services, func(s *service) bool { return !s.discovered })
	})
}

func (r *Report) missing(key string) bool {
	q := r.requests[key]
	return !q.Found && (!q.Parent || r.emitted[q.Type])
}

// NotFound returns the IDs that no scope found. Print them only in private.
func (r *Report) NotFound() []Request {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.notFound()
}

func (r *Report) notFound() []Request {
	if !r.answered() {
		return nil
	}
	var missing []Request
	for _, key := range slices.Sorted(maps.Keys(r.requests)) {
		if r.missing(key) {
			missing = append(missing, *r.requests[key])
		}
	}
	return missing
}

// owner returns the service that would have returned the object, or nil.
func (s *scope) owner(q *Request) *service {
	if len(s.services) == 1 {
		return s.services[0]
	}
	if q.Type == "" {
		return nil
	}
	for _, service := range s.services {
		if service.name == q.Type || service.emits[q.Type] {
			return service
		}
	}
	return nil
}

// FailScope adds an event that affects a whole scope, not one service.
func (r *Report) FailScope(index int, e ResourceEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e.wholeScope = true
	r.Events = append(r.Events, e)
	if index >= 0 && index < len(r.scopes) {
		s := r.scopes[index]
		s.failures = addReason(s.failures, newReasonCount(reasonOf(&e), effectFailed, "", 0, 0))
	}
}

// ScopeCancelled marks every scope that is not published.
func (r *Report) ScopeCancelled() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.scopes {
		s.cancelled = s.cancelled || !s.output.Published
	}
}

// SetStopped records that the command ended before its last scope.
func (r *Report) SetStopped() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopped = true
}

func reasonOf(e *ResourceEvent) Reason {
	switch {
	case e.Reason != "":
		return e.Reason
	case e.Status == StatusPanic:
		return ReasonInternal
	}
	switch e.Category {
	case CategoryAuth:
		return ReasonAuthentication
	case CategoryRateLimit:
		return ReasonRateLimit
	case CategoryConvert:
		return ReasonConversion
	}
	if e.ResourceID != "" {
		return ReasonProviderError
	}
	return ReasonIncompleteDiscovery
}

func newReasonCount(reason Reason, effect, typ string, objects, lists int, accept ...Reason) ReasonCount {
	return ReasonCount{Code: reason, Effect: effect, Expected: reason.Expected() && effect == effectSkipped,
		Accepted: effect == effectSkipped && acceptable(reason, lists) && slices.Contains(accept, reason), Type: typ, Objects: objects, UnreadLists: lists, Action: reason.Action()}
}

// Nobody knows what an unread list contains, so it cannot be accepted. A list
// that needs a filter is different: the user decided not to select anything.
func acceptable(reason Reason, lists int) bool {
	return reason.Acceptable() && (lists == 0 || reason == ReasonOperatorInput)
}

// newSkipCount judges a skip. A filter that names an object by ID asks for it,
// so no reason to leave it out is expected or can be accepted.
func newSkipCount(skip Skip, accept ...Reason) ReasonCount {
	row := newReasonCount(skip.Reason, effectSkipped, skip.Type, skip.Objects, skip.Lists, accept...)
	if skip.Requested {
		row.Requested, row.Expected, row.Accepted = true, false, false
		if skip.Reason.Expected() {
			row.Action = "Remove the ID of the object from the filter."
		}
	}
	return row
}

func addReason(rows []ReasonCount, row ReasonCount) []ReasonCount {
	for i := range rows {
		if r := &rows[i]; r.Code == row.Code && r.Effect == row.Effect && r.Type == row.Type && r.Requested == row.Requested {
			r.Objects += row.Objects
			r.UnreadLists += row.UnreadLists
			return rows
		}
	}
	return append(rows, row)
}

func sortReasons(rows []ReasonCount) []ReasonCount {
	sorting.Func(rows, func(a, b ReasonCount) int {
		return cmp.Or(cmp.Compare(a.Code, b.Code), cmp.Compare(a.Effect, b.Effect), cmp.Compare(a.Type, b.Type), compareBool(a.Requested, b.Requested))
	})
	return rows
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

func blocked(rows []ReasonCount) bool {
	return slices.ContainsFunc(rows, func(row ReasonCount) bool { return row.blocks() })
}

func unexpected(rows []ReasonCount) bool {
	return slices.ContainsFunc(rows, func(row ReasonCount) bool { return !row.Expected })
}

// scopeOutcome leaves out missing IDs while a later scope can still find them.
func (r *Report) scopeOutcome(index int, accept []Reason, final bool) ScopeOutcome {
	in := r.scopes[index]
	end := len(r.Events)
	if index+1 < len(r.scopes) {
		end = r.scopes[index+1].start
	}
	out := ScopeOutcome{Provider: in.provider, Region: in.region, Output: in.output, Reasons: append([]ReasonCount{}, in.failures...), Services: []ServiceOutcome{}}

	failed := make(map[string][]ReasonCount)
	seen := make(map[[2]any]bool) // one object can fail in several steps
	for i := range r.Events[in.start:end] {
		e := &r.Events[in.start+i]
		if e.wholeScope || e.Status != StatusFailed && e.Status != StatusPanic && e.Status != StatusSkipped {
			continue
		}
		objects := 0
		if e.ResourceID != "" {
			key := [2]any{e.Service, e.object()}
			if seen[key] {
				continue
			}
			seen[key] = true
			objects = 1
		}
		typ := e.ResourceType
		if !resourceType.MatchString(typ) {
			typ = ""
		}
		row := newReasonCount(reasonOf(e), effectFailed, typ, objects, 0)
		if !slices.ContainsFunc(in.services, func(s *service) bool { return s.name == e.Service }) {
			out.Reasons = addReason(out.Reasons, row)
		} else {
			failed[e.Service] = addReason(failed[e.Service], row)
		}
	}
	for _, skip := range in.skips.All() {
		out.Counts.Skipped += skip.Objects
		out.Reasons = addReason(out.Reasons, newSkipCount(skip, accept...))
	}
	if in.cancelled {
		out.Reasons = addReason(out.Reasons, newReasonCount(ReasonCancelled, effectFailed, "", 0, 0))
	}
	missing := make(map[*service][]ReasonCount)
	if final && r.answered() {
		for _, key := range in.requests {
			if r.missing(key) {
				q := r.requests[key]
				row := newReasonCount(ReasonNotFound, effectMissing, q.FullType, 1, 0)
				if owner := in.owner(q); owner != nil {
					missing[owner] = addReason(missing[owner], row)
				} else {
					out.Reasons = addReason(out.Reasons, row)
				}
			}
		}
	}
	out.Reasons = sortReasons(out.Reasons)
	out.Complete = !unexpected(out.Reasons)
	out.blocked = blocked(out.Reasons)
	out.Counts.Requested = in.requested

	services := slices.Clone(in.services)
	sorting.StableFunc(services, func(a, b *service) int { return cmp.Compare(a.name, b.name) })
	for _, s := range services {
		row := ServiceOutcome{Service: unrecognized, Status: ServiceWithheld, Reasons: append([]ReasonCount{}, failed[s.name]...),
			Counts: Counts{Requested: s.requested, Observed: s.observed, Imported: s.imported}}
		if s.recognized {
			row.Service = s.name
		}
		for _, reason := range row.Reasons {
			row.Counts.Failed += reason.Objects
		}
		switch {
		case len(row.Reasons) != 0:
			row.Status = ServiceFailed
		case !s.discovered:
			row.Status = ServiceNotStarted
		case in.output.Published:
			row.Status = ServicePublished
		}
		for _, skip := range s.skips.All() {
			row.Counts.Skipped += skip.Objects
			row.Reasons = addReason(row.Reasons, newSkipCount(skip, accept...))
		}
		if !s.discovered {
			row.Counts.Observed = row.Counts.Skipped
			for i := range row.Reasons {
				row.Reasons[i].Accepted = false // nobody knows what the service has
			}
		}
		if in.cancelled && row.Status != ServiceFailed {
			row.Reasons = addReason(row.Reasons, newReasonCount(ReasonCancelled, effectFailed, "", 0, 0))
		}
		row.Notes = s.skips.notes()
		row.Reasons = sortReasons(append(row.Reasons, missing[s]...))
		out.blocked = out.blocked || !s.discovered || blocked(row.Reasons)
		row.Complete = s.discovered && !unexpected(row.Reasons)
		out.Complete = out.Complete && row.Complete
		out.Services = append(out.Services, row)
		out.Counts.Observed += row.Counts.Observed
		out.Counts.Imported += row.Counts.Imported
		out.Counts.Skipped += row.Counts.Skipped
		out.Counts.Failed += row.Counts.Failed
	}
	switch {
	case in.unfinished:
		out.Output.Status = OutputNeedsRecovery
	case in.output.Published:
		out.Output.Status = OutputPublished
	case len(in.failures) != 0 || slices.ContainsFunc(out.Services, func(s ServiceOutcome) bool { return s.Status == ServiceFailed }):
		out.Output.Status = OutputFailed
	default:
		out.Output.Status = OutputWithheld
	}
	return out
}

// Options describe the command to Outcome.
type Options struct {
	Command string
	Strict  bool
	Accept  []Reason // skips that the user accepts
}

// Outcome summarizes the scopes of a command.
func (r *Report) Outcome(o Options) Outcome {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := Outcome{
		Version: 1, Terraformer: terraformerVersion.Version, Command: o.Command, Strict: o.Strict,
		Accepted: append([]Reason{}, o.Accept...), NotFound: len(r.notFound()),
		StartedAt: r.StartTime.UTC().Format(time.RFC3339), DurationMs: int(time.Since(r.StartTime).Milliseconds()),
		Complete: len(r.scopes) != 0 && !r.stopped, Published: len(r.scopes) != 0 && !r.stopped,
		Scopes: make([]ScopeOutcome, len(r.scopes)), Limits: slices.Clone(outcomeLimits),
	}
	for i := range r.scopes {
		out.Scopes[i] = r.scopeOutcome(i, o.Accept, true)
		out.Complete = out.Complete && out.Scopes[i].Complete
		out.Published = out.Published && out.Scopes[i].Output.Published
	}
	for _, matched := range r.attributes {
		if !matched {
			out.UnmatchedFilters++
		}
	}
	slices.Sort(out.Accepted)
	out.Accepted = slices.Compact(out.Accepted)
	if o.Command == CommandReplay {
		out.Limits = append(out.Limits, limitReplay)
	}
	if r.stopped {
		out.Limits = append(out.Limits, limitStopped)
	}
	return out
}

// Values of Outcome.Command.
const (
	CommandImport = "import"
	CommandPlan   = "plan"
	CommandReplay = "import-plan"
)

// Blocked reports whether --strict must refuse the import.
func (o *Outcome) Blocked() bool {
	return len(o.Scopes) == 0 || slices.ContainsFunc(o.Scopes, func(s ScopeOutcome) bool { return s.blocked })
}

// ScopeBlocked is Blocked for one scope so far. A later scope can still find an
// ID that this one lacks. It is true for an unknown scope.
func (r *Report) ScopeBlocked(index int, accept []Reason) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return index < 0 || index >= len(r.scopes) || r.scopeOutcome(index, accept, false).blocked
}

// Write encodes the outcome.
func (o Outcome) Write(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(o)
}
