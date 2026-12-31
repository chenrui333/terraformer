// SPDX-License-Identifier: Apache-2.0

package importreport

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/schematest"
)

const outcomeSchema = "../../docs/schemas/import-outcome-v1.schema.json"

var sampleOutput = Output{Kind: "configuration", State: "local"}

func encodeOutcome(t *testing.T, o Outcome) string {
	t.Helper()
	var out bytes.Buffer
	if err := o.Write(&out); err != nil {
		t.Fatal(err)
	}
	s := schematest.Read(t, outcomeSchema)
	s.Open = true
	for _, problem := range s.Validate(out.String()) {
		t.Errorf("the outcome does not match its schema: %s", problem)
	}
	return out.String()
}

func TestOutcomeSchemaDescribesTheCode(t *testing.T) {
	s := schematest.Read(t, outcomeSchema)
	s.Describe(t, reflect.TypeFor[Outcome](), s.Root, "outcome", false)
	reason := s.Root["$defs"].(map[string]any)["reasons"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
	var codes []Reason
	for _, code := range reason["code"].(map[string]any)["enum"].([]any) {
		codes = append(codes, Reason(code.(string)))
	}
	if !slices.Equal(codes, Reasons()) {
		t.Errorf("the schema lists %v, the code %v", codes, Reasons())
	}
	doc, err := os.ReadFile("../../docs/import-outcome.md")
	if err != nil {
		t.Fatal(err)
	}
	_, tables, _ := strings.Cut(string(doc), "## Reason codes")
	expected, others, _ := strings.Cut(tables, "All other reasons do:")
	for _, code := range Reasons() {
		row := "| `" + string(code) + "` |"
		if strings.Contains(expected, row) != code.Expected() || strings.Contains(others, row) == code.Expected() {
			t.Errorf("docs/import-outcome.md puts %s in the wrong table", code)
		}
	}
}

// Every scope of a command has its own events, skips and result.
func TestOutcomeCounts(t *testing.T) {
	r := New()
	output := Output{Kind: "configuration", State: "local", Location: "{output}/{provider}/{service}/"}
	r.BeginScope("sample", 2, output)
	r.AcceptTarget("sample", "us-east-1")
	r.RecognizeService("disks").Add(Skip{Reason: ReasonCredential, Type: "sample_disk", Objects: 2})
	r.ServiceDiscovered("disks", 1, 5)
	r.RecognizeService("disks").Add(Skip{Reason: ReasonCredential, Type: "sample_disk", Objects: 1}) // after refresh
	r.RecognizeService("nets").Add(Skip{Reason: ReasonOwnership, Type: "sample_net", Objects: 4})
	r.RecognizeService("nets").Add(Skip{Reason: ReasonUnavailable, Type: "sample_route", Lists: 1})
	r.ServiceDiscovered("nets", 0, 1)
	r.ServiceSkips("nets").Omitted("sample_net", 2)
	r.ServiceSkips("nets").Omitted("sample_net", 1)
	r.ServiceSkips("nets").Omitted("canary.name", 1)
	// An object that fails in two steps counts once.
	for _, category := range []ErrorCategory{CategoryConvert, CategoryAPI} {
		r.Add(ResourceEvent{Service: "disks", ResourceType: "sample_disk", ResourceID: "sample_disk.canary", Status: StatusFailed, Category: category, Error: "canary"})
	}
	r.Add(ResourceEvent{Service: "disks", ResourceType: "sample_disk", ResourceID: "sample_disk.other", Status: StatusPanic, Category: CategoryPanic})
	r.Add(ResourceEvent{Service: "nets", Status: StatusSuccess})

	r.BeginScope("sample", 0, output)
	r.AcceptTarget("sample", "canary-payroll-prod")
	r.RecognizeService("disks")
	r.ServiceDiscovered("disks", 0, 3)
	r.RequestService("canary-service")
	r.Add(ResourceEvent{Service: "canary-service", Status: StatusFailed, Category: CategoryAPI, Reason: ReasonPermission, Error: "canary"})
	r.RecognizeService("later")
	r.ScopePublished(0, map[string]int{"disks": 3, "nets": 1})
	r.ScopePublished(7, nil)

	o := r.Outcome(Options{Command: CommandImport})
	if text := encodeOutcome(t, o); strings.Contains(strings.ToLower(text), "canary") {
		t.Errorf("the outcome shows private text: %s", text)
	}
	if o.Complete || o.Published || len(o.Scopes) != 2 {
		t.Fatalf("complete %v, published %v, %d scopes", o.Complete, o.Published, len(o.Scopes))
	}
	first, second := o.Scopes[0], o.Scopes[1]
	if first.Counts != (Counts{Requested: 2, Observed: 12, Imported: 4, Skipped: 7, Failed: 2}) || first.Region != "us-east-1" || !first.Output.Published || first.Complete {
		t.Errorf("first scope: %+v", first)
	}
	disks, nets := first.Services[0], first.Services[1]
	if disks.Status != ServiceFailed || disks.Complete || disks.Counts != (Counts{Requested: 1, Observed: 7, Imported: 3, Skipped: 3, Failed: 2}) ||
		!slices.Equal(codesOf(disks.Reasons), []Reason{ReasonConversion, ReasonCredential, ReasonInternal}) {
		t.Errorf("disks: %+v", disks)
	}
	if nets.Status != ServicePublished || !nets.Complete || len(nets.Reasons) != 2 || nets.Reasons[1].UnreadLists != 1 ||
		!slices.Equal(nets.Notes, []Note{{noteRejected, "sample_net", 3}}) {
		t.Errorf("nets: %+v", nets)
	}
	if second.Region != "" || second.Output.Published || second.Services[0].Service != unrecognized || second.Services[0].Status != ServiceFailed ||
		second.Services[0].Reasons[0].Code != ReasonPermission || second.Services[1].Status != ServiceWithheld || !second.Services[1].Complete ||
		second.Services[2].Status != ServiceNotStarted || second.Services[2].Complete {
		t.Errorf("second scope: %+v", second)
	}
}

func codesOf(rows []ReasonCount) []Reason {
	codes := make([]Reason, len(rows))
	for i, row := range rows {
		codes[i] = row.Code
	}
	return codes
}

// A failed service is incomplete even if the code is expected for a skip.
func TestExpectedReasonsDoNotExcuseFailures(t *testing.T) {
	for _, reason := range Reasons() {
		skipped, failed := New(), New()
		for _, r := range []*Report{skipped, failed} {
			r.BeginScope("sample", 0, sampleOutput)
			r.RecognizeService("disks")
			r.ServiceDiscovered("disks", 0, 0)
		}
		skipped.RecognizeService("disks").Add(Skip{Reason: reason, Objects: 1})
		failed.Add(ResourceEvent{Service: "disks", Status: StatusFailed, Reason: reason})
		// The user can accept some skips, but no failure and nothing unknown.
		all := Options{Command: CommandImport, Strict: true, Accept: Reasons()}
		for _, accept := range [][]Reason{nil, all.Accept} {
			allowed := reason.Expected() || accept != nil && reason.Acceptable()
			if skipped.ScopeBlocked(0, accept) == allowed || !failed.ScopeBlocked(0, accept) {
				t.Errorf("%s: accept %v: skipped is blocked %v, failed %v", reason, accept, skipped.ScopeBlocked(0, accept), failed.ScopeBlocked(0, accept))
			}
		}
		o, bad := skipped.Outcome(all), failed.Outcome(all)
		if o.Complete != reason.Expected() || o.Blocked() != (!reason.Expected() && !reason.Acceptable()) || bad.Complete || !bad.Blocked() {
			t.Errorf("%s: complete %v, blocked %v", reason, o.Complete, o.Blocked())
		}
		if row := o.Scopes[0].Services[0].Reasons[0]; row.Accepted != reason.Acceptable() {
			t.Errorf("%s: accepted %v", reason, row.Accepted)
		}
	}
	for _, reason := range []Reason{ReasonAuthentication, ReasonCancelled, ReasonIncompleteDiscovery, ReasonInternal, ReasonNotFound, ReasonPermission, ReasonProviderError} {
		if reason.Acceptable() {
			t.Errorf("%s must not be acceptable", reason)
		}
	}
	empty := New().Outcome(Options{Command: CommandImport})
	if !New().ScopeBlocked(-1, nil) || empty.Complete || !empty.Blocked() {
		t.Error("an import without a scope counts as complete")
	}
}

// Nobody knows what an unread list contains. A list that was not requested is
// different: the user knows what they did not select. Skips with one code share
// a row, so an acceptable one must not cover the others.
func TestUnreadListsAreNotAccepted(t *testing.T) {
	for _, reason := range Reasons() {
		if !reason.Acceptable() {
			continue
		}
		for name, tc := range map[string]struct {
			skips   []Skip
			blocked bool
		}{
			"unread":                {[]Skip{{Lists: 1}}, true},
			"unread and objects":    {[]Skip{{Objects: 1}, {Lists: 1}}, true},
			"unread and unselected": {[]Skip{{Lists: 1}, {Unselected: 1}}, true},
			"unselected":            {[]Skip{{Unselected: 1}, {Objects: 1}}, false},
		} {
			r := New()
			r.BeginScope("sample", 0, sampleOutput)
			lists := 0
			for _, skip := range tc.skips {
				skip.Reason = reason
				lists += skip.Lists + skip.Unselected
				r.RecognizeService("disks").Add(skip)
			}
			r.ServiceDiscovered("disks", 0, 0)
			o := r.Outcome(Options{Command: CommandImport, Strict: true, Accept: Reasons()})
			rows := o.Scopes[0].Services[0].Reasons
			if o.Blocked() != tc.blocked || r.ScopeBlocked(0, Reasons()) != tc.blocked || o.Complete || len(rows) != 1 || rows[0].Accepted == tc.blocked || rows[0].UnreadLists != lists {
				t.Errorf("%s, %s: blocked %v, %+v", reason, name, o.Blocked(), rows)
			}
		}
	}
}

// A service that never started is not a known skip. The refusal must name it.
func TestUnstartedServicesAreNotAccepted(t *testing.T) {
	for _, started := range []bool{true, false} {
		r := New()
		r.BeginScope("sample", 0, sampleOutput)
		r.RecognizeService("disks").Add(Skip{Reason: ReasonOperatorInput, Unselected: 1})
		if started {
			r.ServiceDiscovered("disks", 0, 0)
		}
		o := r.Outcome(Options{Command: CommandImport, Strict: true, Accept: []Reason{ReasonOperatorInput}})
		if row := o.Scopes[0].Services[0].Reasons[0]; row.Accepted != started || o.Blocked() == started {
			t.Errorf("started %v: accepted %v, blocked %v", started, row.Accepted, o.Blocked())
		}
	}
}

// A filter that names an object by ID asks for it.
func TestRequestedObjectsAreNeverExpectedSkips(t *testing.T) {
	for _, reason := range Reasons() {
		r := New()
		r.BeginScope("sample", 1, sampleOutput)
		r.RecognizeService("disks").Add(Skip{Reason: reason, Type: "sample_disk", Objects: 2})
		r.RecognizeService("disks").Add(Skip{Reason: reason, Type: "sample_disk", Objects: 1, Requested: true})
		r.ServiceDiscovered("disks", 1, 0)
		o := r.Outcome(Options{Command: CommandImport, Strict: true})
		encodeOutcome(t, o)
		rows := o.Scopes[0].Services[0].Reasons
		if o.Complete || len(rows) != 2 || rows[0].Expected != reason.Expected() || rows[1].Expected || !rows[1].Requested || rows[1].Action == "None." {
			t.Errorf("%s: complete %v, %+v", reason, o.Complete, rows)
		}
	}
}

func TestScopeSkips(t *testing.T) {
	r := New()
	r.CountScope(Skip{Reason: ReasonIncompleteDiscovery, Lists: 1}) // no scope yet
	r.BeginScope("sample", 0, sampleOutput)
	r.RecognizeService("disks")
	r.ServiceDiscovered("disks", 0, 0)
	r.CountScope(Skip{Reason: ReasonIncompleteDiscovery, Lists: 2})
	o := r.Outcome(Options{Command: CommandImport, Strict: true})
	encodeOutcome(t, o)
	if rows := o.Scopes[0].Reasons; o.Complete || len(rows) != 1 || rows[0].UnreadLists != 2 || rows[0].Effect != effectSkipped || !o.Scopes[0].Services[0].Complete {
		t.Errorf("got %+v", o)
	}
}

func TestRegionNames(t *testing.T) {
	for region, public := range map[string]bool{
		"us-east-1": true, "us-gov-west-1": true, "eusc-de-east-1": true, "aws-global": true, "global": true, "northamerica-northeast1": true,
		"": false, "canary-payroll-prod": false, "canary": false, "us-east-1/canary": false,
	} {
		r := New()
		r.AcceptTarget("sample", region) // no scope yet
		r.BeginScope("sample", 0, sampleOutput)
		r.AcceptTarget("sample", region)
		o := r.Outcome(Options{Command: CommandImport})
		encodeOutcome(t, o)
		if (o.Scopes[0].Region == region) != (public || region == "") {
			t.Errorf("%q: got %q", region, o.Scopes[0].Region)
		}
	}
}

// A command can stop between two scopes.
func TestStoppedCommandIsNotPublished(t *testing.T) {
	r := New()
	r.BeginScope("sample", 0, sampleOutput)
	r.RecognizeService("disks")
	r.ServiceDiscovered("disks", 0, 0)
	r.ScopePublished(0, nil)
	if o := r.Outcome(Options{Command: CommandImport}); !o.Published || !o.Complete {
		t.Errorf("got %+v", o)
	}
	r.SetStopped()
	if o := r.Outcome(Options{Command: CommandImport}); o.Published || o.Complete || !o.Scopes[0].Output.Published {
		t.Errorf("got %+v", o)
	}
}

func TestOutcomeAfterCancellation(t *testing.T) {
	r := New()
	output := Output{Kind: "plan", State: "bucket", Location: "{output}/{provider}/terraformer/plan.json"}
	r.BeginScope("sample", 0, output)
	r.RecognizeService("disks")
	r.ServiceDiscovered("disks", 0, 1)
	r.ScopePublished(0, map[string]int{"disks": 1})
	r.BeginScope("sample", 0, output)
	r.RecognizeService("disks")
	r.ServiceDiscovered("disks", 0, 1)
	r.RecognizeService("nets")
	r.ScopeCancelled()
	r.SetStopped()
	o := r.Outcome(Options{Command: CommandPlan})
	encodeOutcome(t, o)
	if !o.Scopes[0].Complete || o.Complete || !slices.Contains(o.Limits, limitStopped) {
		t.Errorf("cancellation changed the published scope or is missing: %+v", o)
	}
	last := o.Scopes[1]
	if !slices.Equal(codesOf(last.Reasons), []Reason{ReasonCancelled}) || last.Services[0].Status != ServiceWithheld || last.Services[1].Status != ServiceNotStarted {
		t.Errorf("got %+v", last)
	}
	for _, service := range last.Services {
		if service.Complete || !slices.Equal(codesOf(service.Reasons), []Reason{ReasonCancelled}) {
			t.Errorf("got %+v", service)
		}
	}
}

func TestOutcomeFileIsPrivateAndNew(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outcome.json")
	o := New().Outcome(Options{Command: CommandReplay})
	encodeOutcome(t, o)
	if err := o.WriteFile(path); err != nil {
		t.Fatal(err)
	}
	if err := o.WriteFile(path); !os.IsExist(err) {
		t.Errorf("replaced a file: %v", err)
	}
}

// An ID is missing only if every scope answered and none has it.
func TestMissingRequests(t *testing.T) {
	disk := func(id string, found bool) Request {
		return Request{Key: "disk" + id, Type: "disk", FullType: "sample_disk", ID: id, Found: found}
	}
	scope := func(r *Report, name string, requests ...Request) {
		r.BeginScope("sample", 0, sampleOutput)
		for _, service := range []string{name, "other"} {
			r.RecognizeService(service)
			r.ServiceDiscovered(service, 0, 1)
		}
		r.Requested(name, requests, map[string]bool{"disk": true})
	}
	two := func() *Report {
		r := New()
		scope(r, "storage", disk("canary-a", true), disk("canary-b", false), disk("canary-c", false))
		scope(r, "storage", disk("canary-a", false), disk("canary-b", true), disk("canary-c", false))
		return r
	}
	r := two()
	if r.ScopeBlocked(1, nil) {
		t.Error("decided before a later scope could find the IDs")
	}
	accept := slices.DeleteFunc(Reasons(), func(reason Reason) bool { return !reason.Acceptable() })
	o := r.Outcome(Options{Command: CommandImport, Accept: accept})
	if text := encodeOutcome(t, o); strings.Contains(text, "canary") {
		t.Errorf("the outcome shows an ID: %s", text)
	}
	if o.NotFound != 1 || o.Complete || !o.Blocked() || len(r.NotFound()) != 1 || r.NotFound()[0].ID != "canary-c" {
		t.Errorf("got %d missing IDs, %+v", o.NotFound, r.NotFound())
	}
	for i, scope := range o.Scopes {
		other, storage := scope.Services[0], scope.Services[1]
		if !other.Complete || storage.Complete || len(storage.Reasons) != 1 || storage.Status != ServiceWithheld ||
			storage.Reasons[0].Code != ReasonNotFound || storage.Reasons[0].Objects != 1 || storage.Reasons[0].Type != "sample_disk" || storage.Counts.Failed != 0 {
			t.Errorf("scope %d: %+v", i, scope)
		}
	}

	for name, change := range map[string]func(*Report){
		"denied service": func(r *Report) { r.RequestService("denied") },
		"cancelled":      func(r *Report) { r.ScopeCancelled() },
		"stopped":        func(r *Report) { r.SetStopped() },
		"failed scope":   func(r *Report) { r.FailScope(1, ResourceEvent{Status: StatusFailed}) },
	} {
		r := two()
		change(r)
		if o := r.Outcome(Options{Command: CommandImport}); o.NotFound != 0 || o.Complete {
			t.Errorf("%s: claims that %d IDs are missing", name, o.NotFound)
		}
	}

	r = New()
	scope(r, "storage", Request{Key: "disk", Type: "disk", ID: "d"}, Request{Key: "any", ID: "x"})
	o = r.Outcome(Options{Command: CommandImport})
	if o.NotFound != 2 || len(o.Scopes[0].Reasons) != 1 || o.Scopes[0].Reasons[0].Type != "" {
		t.Errorf("got %+v", o)
	}
	r.AttributeFilters(map[string]bool{"name": false, "size": false})
	r.AttributeFilters(map[string]bool{"name": true, "size": false})
	if o = r.Outcome(Options{Command: CommandImport}); o.UnmatchedFilters != 1 {
		t.Errorf("%d unmatched filters", o.UnmatchedFilters)
	}
}

func TestFailedNamesakesCountSeparately(t *testing.T) {
	r := New()
	r.BeginScope("sample", 0, Output{Kind: "configuration", State: "local"})
	r.RecognizeService("rules")
	r.ServiceDiscovered("rules", 0, 3)
	one, two, three := new(int), new(int), new(int)
	for _, object := range []*int{one, one, two} { // One object fails in two steps.
		r.Add(ResourceEvent{Service: "rules", ResourceType: "sample_rule", ResourceID: "sample_rule.tfer--1", Object: object, Status: StatusFailed, Category: CategoryAPI})
	}
	r.Add(ResourceEvent{Service: "rules", ResourceType: "sample_rule", ResourceID: "sample_rule.tfer--1", Object: three, Status: StatusPanic, Category: CategoryPanic})
	if got := r.Outcome(Options{Command: CommandImport}).Scopes[0].Services[0].Counts.Failed; got != 3 {
		t.Errorf("the outcome counts %d failed objects, want 3", got)
	}
	if s := r.Summary(); s.ResourcesFailed != 2 || s.ResourcesPanic != 1 {
		t.Errorf("the summary counts %d failed objects and %d panics, want 2 and 1", s.ResourcesFailed, s.ResourcesPanic)
	}
}

func TestOutputStatus(t *testing.T) {
	schema := struct {
		Properties struct {
			Scopes struct {
				Items struct {
					Properties struct {
						Output struct {
							Properties struct{ Status struct{ Enum []OutputStatus } }
						}
					}
				}
			}
		}
	}{}
	data, err := os.ReadFile("../../docs/schemas/import-outcome-v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	documented := schema.Properties.Scopes.Items.Properties.Output.Properties.Status.Enum
	for _, tc := range []struct {
		name string
		act  func(*Report)
		want OutputStatus
	}{
		{"not written", func(*Report) {}, OutputWithheld},
		{"cancelled", func(r *Report) { r.ScopeCancelled() }, OutputWithheld},
		{"written", func(r *Report) { r.ScopePublished(0, nil) }, OutputPublished},
		{"interrupted service", func(r *Report) {
			r.Add(ResourceEvent{Service: "disks", Status: StatusFailed, Reason: ReasonCancelled})
			r.ScopeCancelled()
		}, OutputWithheld},
		{"failed service before an interrupt", func(r *Report) {
			r.Add(ResourceEvent{Service: "disks", Status: StatusFailed})
			r.ScopeCancelled()
		}, OutputFailed},
		{"failed service", func(r *Report) { r.Add(ResourceEvent{Service: "disks", Status: StatusFailed}) }, OutputFailed},
		{"failed write", func(r *Report) { r.FailScope(0, ResourceEvent{Status: StatusFailed}) }, OutputFailed},
		{"journal after a failed write", func(r *Report) {
			r.FailScope(0, ResourceEvent{Status: StatusFailed})
			r.ScopeUnfinished(0)
		}, OutputNeedsRecovery},
		{"journal after the write", func(r *Report) {
			r.ScopePublished(0, nil)
			r.ScopeUnfinished(0)
		}, OutputNeedsRecovery},
	} {
		r := New()
		r.BeginScope("sample", 0, Output{})
		r.RecognizeService("disks")
		r.ServiceDiscovered("disks", 0, 1)
		tc.act(r)
		got := r.Outcome(Options{Command: CommandImport}).Scopes[0].Output.Status
		if got != tc.want || !slices.Contains(documented, got) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
