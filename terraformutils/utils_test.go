// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/hashicorp/go-plugin"
)

func TestOutputType(t *testing.T) {
	tests := []struct {
		name     string
		typeName string
		value    interface{}
		want     string
	}{
		{"explicit type", "list", nil, "list"},
		{"bool value", "", true, "bool"},
		{"int value", "", 42, "number"},
		{"float value", "", 3.14, "number"},
		{"plan number", "", json.Number("9007199254740993"), "number"},
		{"string value", "", "hello", "string"},
		{"nil value defaults to string", "", nil, "string"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := outputType(tc.typeName, tc.value)
			if got != tc.want {
				t.Errorf("outputType(%q, %v) = %v, want %v", tc.typeName, tc.value, got, tc.want)
			}
		})
	}
}

func TestSchemaVersion(t *testing.T) {
	tests := []struct {
		name string
		meta map[string]interface{}
		want uint64
	}{
		{"nil meta", nil, 0},
		{"empty meta", map[string]interface{}{}, 0},
		{"int version", map[string]interface{}{"schema_version": 3}, 3},
		{"int64 version", map[string]interface{}{"schema_version": int64(5)}, 5},
		{"float64 version", map[string]interface{}{"schema_version": float64(2)}, 2},
		{"uint64 version", map[string]interface{}{"schema_version": uint64(7)}, 7},
		{"negative int", map[string]interface{}{"schema_version": -1}, 0},
		{"negative float", map[string]interface{}{"schema_version": float64(-1)}, 0},
		{"string version", map[string]interface{}{"schema_version": "bad"}, 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := schemaVersion(tc.meta); got != tc.want {
				t.Errorf("schemaVersion() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestNewTfStateStructure(t *testing.T) {
	r := NewResource("id-1", "name-1", "aws_vpc", "aws",
		map[string]string{"cidr": "10.0.0.0/16"}, nil, nil)

	state := NewTfState([]Resource{r})

	if state.Version != 4 {
		t.Errorf("Version = %d, want 4", state.Version)
	}
	if state.TerraformVersion != tfStateTerraformVersion {
		t.Errorf("TerraformVersion = %q, want %q", state.TerraformVersion, tfStateTerraformVersion)
	}
	if len(state.Resources) != 1 {
		t.Fatalf("Resources count = %d, want 1", len(state.Resources))
	}
	res := state.Resources[0]
	if res.Mode != "managed" {
		t.Errorf("Mode = %q, want %q", res.Mode, "managed")
	}
	if res.Type != "aws_vpc" {
		t.Errorf("Type = %q, want %q", res.Type, "aws_vpc")
	}
}

func TestStateInstancesStayIndependentAcrossSortAndAppend(t *testing.T) {
	a := NewSimpleResource("one", "z", "example_item", "aws", nil)
	b := NewSimpleResource("two", "a", "example_item", "cloudflare", nil)
	c := NewSimpleResource("three", "b", "example_item", "aws", nil)
	state := NewTfState([]Resource{a, b, c})
	first := &state.Resources[0]
	first.Instances = append(first.Instances, TfInstanceV4{})
	for i, want := range []struct{ id, provider string }{{"two", "cloudflare"}, {"three", "aws"}, {"one", "aws"}} {
		r := state.Resources[i]
		if r.Instances[0].AttributesFlat["id"] != want.id || r.Provider != ProviderConfigAddress(want.provider) {
			t.Fatalf("state entry %d lost its identity", i)
		}
	}
}

func FuzzResourceIdentity(f *testing.F) {
	f.Add("a/b", "a-002F-b", "same", "different")
	f.Add("ü", "ü", "shared", "shared")
	f.Fuzz(func(t *testing.T, left, right, firstID, secondID string) {
		a := NewSimpleResource(firstID, left, "example_item", "example", nil)
		b := NewSimpleResource(secondID, right, "example_item", "example", nil)
		s := Service{Resources: []Resource{a, b}, Filter: []ResourceFilter{{ServiceName: "other", FieldPath: "id"}}}
		s.InitialCleanup()
		if (len(s.Resources) == 1) != (firstID != "" && firstID == secondID) {
			t.Fatal("deduplication confused a sanitized name with a remote identity")
		}
		for _, r := range s.Resources {
			if r.InstanceInfo.Id != r.InstanceInfo.Type+"."+r.ResourceName {
				t.Fatal("resource label and instance address diverged")
			}
		}
	})
}

func TestNewTfStateOutputs(t *testing.T) {
	r := NewResource("id-1", "name-1", "aws_vpc", "aws", nil, nil, nil)
	r.Outputs = Outputs{{Name: "vpc_id", OutputState: tfcompat.OutputState{Type: "string", Value: "vpc-123"}}}

	state := NewTfState([]Resource{r})

	out, ok := state.Outputs["vpc_id"]
	if !ok {
		t.Fatal("output vpc_id not found")
	}
	if out.Value != "vpc-123" {
		t.Errorf("output value = %v, want %q", out.Value, "vpc-123")
	}
}

func TestNewTfStateSortsResources(t *testing.T) {
	r1 := NewResource("id-2", "b-name", "aws_subnet", "aws", map[string]string{}, nil, nil)
	r2 := NewResource("id-1", "a-name", "aws_vpc", "aws", map[string]string{}, nil, nil)
	r3 := NewResource("id-3", "a-name", "aws_subnet", "aws", map[string]string{}, nil, nil)

	state := NewTfState([]Resource{r1, r2, r3})

	if len(state.Resources) != 3 {
		t.Fatalf("Resources count = %d, want 3", len(state.Resources))
	}
	first := state.Resources[0].Type + "." + state.Resources[0].Name
	last := state.Resources[2].Type + "." + state.Resources[2].Name
	if first >= last {
		t.Errorf("resources not sorted: first=%q last=%q", first, last)
	}
}

func TestNewTfInstanceTypedAttributes(t *testing.T) {
	r := NewResource("id-1", "name-1", "aws_vpc", "aws", nil, nil, nil)
	r.InstanceState.TypedAttributes = json.RawMessage(`{"id":"id-1"}`)

	instance := newTfInstance(&r, nil)

	if instance.Attributes == nil {
		t.Fatal("Attributes should be set from TypedAttributes")
	}
	if instance.AttributesFlat != nil {
		t.Error("AttributesFlat should be nil when TypedAttributes is set")
	}
	if instance.SensitiveAttributes == nil {
		t.Error("SensitiveAttributes should be initialized")
	}
}

func TestNewTfInstanceFlatAttributes(t *testing.T) {
	r := NewResource("id-1", "name-1", "aws_vpc", "aws",
		map[string]string{"cidr": "10.0.0.0/16"}, nil, nil)

	instance := newTfInstance(&r, nil)

	if instance.AttributesFlat == nil {
		t.Fatal("AttributesFlat should be set")
	}
	if instance.AttributesFlat["id"] != "id-1" {
		t.Errorf("flat id = %q, want %q", instance.AttributesFlat["id"], "id-1")
	}
	if instance.Attributes != nil {
		t.Error("Attributes should be nil when using flat attributes")
	}
}

func TestParseFilterValues(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{"single value", "myid", []string{"myid"}},
		{"colon separated", "id1:id2:id3", []string{"id1", "id2", "id3"}},
		{"quoted value with colon", "'project:dataset'", []string{"project:dataset"}},
		{"quoted leading colon", "':id'", []string{":id"}},
		{"quoted colon", "':'", []string{":"}},
		{"mixed", "id1:'a:b':id2", []string{"id1", "a:b", "id2"}},
		{"leading colon", ":myid", []string{"myid"}},
		{"empty", "", nil},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseFilterValues(tc.input)
			if err != nil {
				t.Fatalf("ParseFilterValues(%q) error = %v", tc.input, err)
			}
			if len(got) != len(tc.want) {
				t.Errorf("ParseFilterValues(%q) = %v, want %v", tc.input, got, tc.want)
				return
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("ParseFilterValues(%q)[%d] = %q, want %q", tc.input, i, got[i], tc.want[i])
				}
			}
		})
	}

	if _, err := ParseFilterValues("'unbalanced"); err == nil {
		t.Fatal("ParseFilterValues() error = nil for unbalanced quote")
	}
}

func TestContainsResource(t *testing.T) {
	r1 := NewSimpleResource("shared-id", "a", "aws_vpc", "aws", nil)
	r2 := NewSimpleResource("different-id", "b", "aws_vpc", "aws", nil)
	sameRemoteObject := NewSimpleResource("shared-id", "different-name", "aws_vpc", "aws", nil)
	differentResourceType := NewSimpleResource("shared-id", "same-id-subnet", "aws_subnet", "aws", nil)
	differentProvider := NewSimpleResource("shared-id", "different-provider", "aws_vpc", "customaws", nil)
	addressCollision := NewSimpleResource("different-id", "a", "aws_vpc", "aws", nil)

	list := []Resource{r1}

	if !ContainsResource(list, r1) {
		t.Error("should contain r1")
	}
	if ContainsResource(list, r2) {
		t.Error("should not contain r2")
	}
	if !ContainsResource(list, sameRemoteObject) {
		t.Error("should contain the same provider, resource type, and import ID")
	}
	if ContainsResource(list, differentResourceType) {
		t.Error("should not treat different Terraform resource types with the same import ID as duplicates")
	}
	if ContainsResource(list, differentProvider) {
		t.Error("should not treat different providers with the same resource type and import ID as duplicates")
	}
	if ContainsResource(list, addressCollision) {
		t.Error("an address collision is not proof of remote identity")
	}
}

func TestFilterCleanupOnlyIndexesSurvivors(t *testing.T) {
	first := NewSimpleResource("shared", "excluded", "demo_item", "demo", nil)
	second := NewSimpleResource("shared", "retained", "demo_item", "demo", nil)
	second.InstanceState.Attributes["tag"] = "keep"
	s := Service{
		Resources: []Resource{first, second, second},
		Filter:    []ResourceFilter{{FieldPath: "tag", AcceptableValues: []string{"keep"}}},
	}
	FilterCleanup(&s, false)
	if len(s.Resources) != 1 || s.Resources[0].ResourceName != second.ResourceName {
		t.Fatal("excluded row displaced the first matching object")
	}
}

func TestFilterCleanupDeduplicatesByStableResourceIdentity(t *testing.T) {
	vpc := NewSimpleResource("shared-id", "vpc", "aws_vpc", "aws", nil)
	vpcDuplicate := NewSimpleResource("shared-id", "vpc-copy", "aws_vpc", "aws", nil)
	subnet := NewSimpleResource("shared-id", "subnet", "aws_subnet", "aws", nil)
	service := Service{
		Filter:    []ResourceFilter{{FieldPath: "id", AcceptableValues: []string{"shared-id"}}},
		Resources: []Resource{vpc, vpcDuplicate, subnet},
	}

	service.InitialCleanup()

	if len(service.Resources) != 2 {
		t.Fatalf("InitialCleanup() retained %d resources, want 2", len(service.Resources))
	}
	if service.Resources[0].InstanceInfo.Type != "aws_vpc" || service.Resources[1].InstanceInfo.Type != "aws_subnet" {
		t.Fatalf("InitialCleanup() retained unexpected resource types: %s, %s",
			service.Resources[0].InstanceInfo.Type, service.Resources[1].InstanceInfo.Type)
	}
}

func TestFilterCleanupKeepsEqualIDsOfDifferentParents(t *testing.T) {
	bucket := func(jurisdiction string) Resource {
		r := NewSimpleResource("logs", jurisdiction+"_logs", "cloudflare_r2_bucket", "cloudflare", nil)
		r.InstanceState.Meta = map[string]any{"import_id": "account/logs/" + jurisdiction}
		return r
	}
	service := Service{
		Filter:    []ResourceFilter{{FieldPath: "id", AcceptableValues: []string{"logs"}}},
		Resources: []Resource{bucket("default"), bucket("eu"), bucket("eu")},
	}
	service.InitialCleanup()
	if len(service.Resources) != 2 {
		t.Fatalf("retained %d resources, want one bucket per jurisdiction", len(service.Resources))
	}
}

func BenchmarkFilterCleanup(b *testing.B) {
	for _, n := range []int{100, 400, 2000} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			rows := make([]Resource, n)
			for i := range rows {
				id := "id-" + strconv.Itoa(i)
				rows[i] = NewSimpleResource(id, id, "demo_child", "demo", nil)
			}
			s := Service{Filter: []ResourceFilter{{ServiceName: "sibling", FieldPath: "id"}}}
			b.ReportAllocs()
			for b.Loop() {
				s.Resources = rows
				FilterCleanup(&s, true)
				if len(s.Resources) != n {
					b.Fatal("lost distinct objects")
				}
			}
		})
	}
}

func TestFilterCleanupPreservesDistinctIDsForCollisionValidation(t *testing.T) {
	first := NewSimpleResource("first-id", "shared-name", "aws_vpc", "aws", nil)
	second := NewSimpleResource("second-id", "shared-name", "aws_vpc", "aws", nil)
	service := Service{
		Filter:    []ResourceFilter{{FieldPath: "id", AcceptableValues: []string{"first-id", "second-id"}}},
		Resources: []Resource{first, second},
	}

	service.InitialCleanup()

	if len(service.Resources) != 2 {
		t.Fatal("distinct IDs must reach address validation, not be silently dropped")
	}
}

func TestRefreshBudgetIncludesSlowGroups(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Each slow refresh sleeps 200ms before invoking the provider. A nil
		// provider then exercises recovery and must still release its slot.
		groups := make([][]*Resource, 16)
		for i := range groups {
			r := NewSimpleResource("id", "item", "demo_item", "demo", nil)
			r.SlowQueryRequired = true
			groups[i] = []*Resource{&r}
		}
		start := time.Now()
		got, err := RefreshResources(nil, nil, groups, &sync.Map{}, &atomic.Bool{})
		if err != nil || len(got) != 0 {
			t.Fatalf("failed refreshes returned %d resources, err=%v", len(got), err)
		}
		if elapsed := time.Since(start); elapsed != 400*time.Millisecond {
			t.Fatalf("16 slow groups should require two waves, got %s", elapsed)
		}
	})
}

func TestRegularRefreshStartsBeforeSlowGroupsFinish(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		groups := make([][]*Resource, 16)
		for i := range groups {
			r := NewSimpleResource("slow", "slow", "demo_item", "demo", nil)
			r.SlowQueryRequired = true
			groups[i] = []*Resource{&r}
		}
		regular := NewSimpleResource("fast", "fast", "demo_item", "demo", nil)
		var panics sync.Map
		done := make(chan error, 1)
		go func() {
			_, err := RefreshResources([]*Resource{&regular}, nil, groups, &panics, &atomic.Bool{})
			done <- err
		}()
		synctest.Wait()
		if _, started := panics.Load(&regular); !started {
			t.Error("regular refresh blocked behind slow groups")
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestRefreshResourcesPanicRecovery(t *testing.T) {
	r := NewResource("panic-id", "panic-resource", "aws_backup_framework", "aws",
		map[string]string{}, nil, nil)

	var panicked sync.Map
	got, err := RefreshResources([]*Resource{&r}, nil, nil, &panicked, &atomic.Bool{})
	if err != nil || len(got) != 0 {
		t.Fatalf("panicking refresh returned %d resources, err=%v", len(got), err)
	}

	if r.InstanceState != nil {
		t.Error("expected InstanceState to be nil after panic recovery")
	}

	if _, ok := panicked.Load(&r); !ok {
		t.Errorf("expected %s to be recorded in panicked", r.InstanceInfo.Id)
	}
}

func TestPanicDoesNotExplainFailureOfNamesake(t *testing.T) {
	broken := NewSimpleResource("1", "rule", "demo_item", "demo", nil)
	failed := NewSimpleResource("2", "rule", "demo_item", "demo", nil)
	var panicked sync.Map
	var expired atomic.Bool
	if _, err := RefreshResources([]*Resource{&broken}, nil, nil, &panicked, &atomic.Bool{}); err != nil { // Panics without a provider.
		t.Fatal(err)
	}
	expired.Store(true)
	if _, err := RefreshResources([]*Resource{&failed}, nil, nil, &panicked, &expired); err != nil {
		t.Fatal(err)
	}
	if _, found := panicked.Load(&broken); !found {
		t.Error("lost the panic")
	}
	if _, found := panicked.Load(&failed); found {
		t.Error("the other object with this name counts as a panic")
	}
}

// The guide gives a crashed plugin the code "internal".
func TestPluginCrashIsInternal(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	client, err := providerproto.VersionedPlugins[5][providerproto.ProviderPluginName].(plugin.GRPCPlugin).GRPCClient(ctx, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	stop() // go-plugin does this when the process exits
	batch, finish := (&providerwrapper.ProviderWrapper{Provider: client.(*providerproto.GRPCProvider)}).ForRefresh(t.Context())
	defer finish()
	report := importreport.New()
	report.BeginScope("demo", 1, importreport.Output{})
	report.RecognizeService("examples")
	mapping := NewProvidersMapping(nil)
	mapping.AddService("examples", &Service{Resources: []Resource{NewSimpleResource("1", "one", "demo_item", "demo", nil)}})
	if err := RefreshResourcesByProvider(mapping, batch, report, ""); err != nil {
		t.Fatal(err)
	}
	reasons := report.Outcome(importreport.Options{}).Scopes[0].Services[0].Reasons
	if len(reasons) != 1 || reasons[0].Code != importreport.ReasonInternal {
		t.Errorf("got %+v, want an internal failure", reasons)
	}
}
