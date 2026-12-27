// SPDX-License-Identifier: Apache-2.0

package importreport

import (
	"bytes"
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

	o := r.Outcome(CommandImport, false)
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
		skipped.RecognizeService("disks").Add(Skip{Reason: reason, Lists: 1})
		failed.Add(ResourceEvent{Service: "disks", Status: StatusFailed, Reason: reason})
		if skipped.ScopeComplete(0) != reason.Expected() || failed.ScopeComplete(0) {
			t.Errorf("%s: skipped %v, failed %v", reason, skipped.ScopeComplete(0), failed.ScopeComplete(0))
		}
	}
	if New().ScopeComplete(-1) || New().Outcome(CommandImport, true).Complete {
		t.Error("an import without a scope counts as complete")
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
		o := r.Outcome(CommandImport, true)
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
	o := r.Outcome(CommandImport, true)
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
		o := r.Outcome(CommandImport, false)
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
	if o := r.Outcome(CommandImport, false); !o.Published || !o.Complete {
		t.Errorf("got %+v", o)
	}
	r.SetStopped()
	if o := r.Outcome(CommandImport, false); o.Published || o.Complete || !o.Scopes[0].Output.Published {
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
	o := r.Outcome(CommandPlan, false)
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
	o := New().Outcome(CommandReplay, false)
	encodeOutcome(t, o)
	if err := o.WriteFile(path); err != nil {
		t.Fatal(err)
	}
	if err := o.WriteFile(path); !os.IsExist(err) {
		t.Errorf("replaced a file: %v", err)
	}
}
