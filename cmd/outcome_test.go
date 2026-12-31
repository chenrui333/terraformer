// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chenrui333/terraformer/internal/schematest"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/hashicorp/go-plugin"
	"github.com/spf13/cobra"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/encoding"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/encoding/protowire"
)

// rawCodec passes encoded messages through, because the generated protocol
// types are internal to the packages that use them.
type rawCodec struct{}

func (rawCodec) Marshal(v any) ([]byte, error) { return *v.(*[]byte), nil }
func (rawCodec) Unmarshal(data []byte, v any) error {
	*v.(*[]byte) = slices.Clone(data)
	return nil
}
func (rawCodec) Name() string { return "proto" }

var _ encoding.Codec = rawCodec{}

func field(number protowire.Number, parts ...[]byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(nil, number, protowire.BytesType), slices.Concat(parts...))
}

func flag(number protowire.Number) []byte {
	return protowire.AppendVarint(protowire.AppendTag(nil, number, protowire.VarintType), 1)
}

// samplePlugin serves sample_disk {id, name} over the plugin protocol. A read
// returns the state that it got, unless the state contains "broken".
func samplePlugin(t *testing.T) *providerwrapper.ProviderWrapper {
	t.Helper()
	attribute := func(name string, kind protowire.Number) []byte {
		return field(2, field(1, []byte(name)), field(2, []byte(`"string"`)), flag(kind))
	}
	schema := field(2, attribute("id", 6), attribute("name", 5)) // Schema.block
	handler := func(_ any, stream grpc.ServerStream) error {
		var request []byte
		if err := stream.RecvMsg(&request); err != nil {
			return err
		}
		var reply []byte
		switch method, _ := grpc.MethodFromServerStream(stream); method {
		case "/tfplugin5.Provider/GetSchema":
			reply = slices.Concat(field(1, field(2)), field(2, field(1, []byte("sample_disk")), field(2, schema)))
		case "/tfplugin5.Provider/ReadResource":
			if strings.Contains(string(request), "broken") {
				reply = field(2, flag(1), field(2, []byte("canary-remote-text")))
				break
			}
			for rest := request; len(rest) != 0; {
				number, _, n := protowire.ConsumeField(rest)
				if number == 2 {
					value, _ := protowire.ConsumeBytes(rest[protowire.SizeTag(number):n])
					reply = slices.Concat(field(1, value), field(3, []byte("provider-private")))
				}
				rest = rest[n:]
			}
		}
		return stream.SendMsg(&reply)
	}
	server := grpc.NewServer(grpc.ForceServerCodec(rawCodec{}), grpc.UnknownServiceHandler(handler))
	listener := bufconn.Listen(1 << 16)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///sample", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	client, err := providerproto.VersionedPlugins[5][providerproto.ProviderPluginName].(plugin.GRPCPlugin).GRPCClient(t.Context(), nil, conn)
	if err != nil {
		t.Fatal(err)
	}
	return &providerwrapper.ProviderWrapper{Provider: client.(*providerproto.GRPCProvider)}
}

// outcomeService runs a scripted discovery.
type outcomeService struct {
	terraformutils.Service
	discover    func(*terraformutils.Service) error
	postConvert func(*terraformutils.Service) error
}

func (s *outcomeService) InitResources() error { return s.discover(&s.Service) }
func (s *outcomeService) PostConvertHook() error {
	if s.postConvert == nil {
		return nil
	}
	return s.postConvert(&s.Service)
}

type outcomeProvider struct {
	outputTestProvider
	catalog map[string]terraformutils.ServiceGenerator
}

func (p *outcomeProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	return p.catalog
}

var errThrottled = errors.New("canary-throttled")

func (*outcomeProvider) Throttled(err error) bool { return errors.Is(err, errThrottled) }

func (p *outcomeProvider) InitService(name string, verbose bool) error {
	if !terraformutils.SelectProviderService(&p.Provider, p.catalog, name, verbose, p.name) {
		return fmt.Errorf("%s is not supported", name)
	}
	return nil
}

func addDisks(s *terraformutils.Service, names ...string) {
	for _, name := range names {
		s.Resources = append(s.Resources, terraformutils.NewResource("canary-id-"+name, "canary-name-"+name, "sample_disk", "sample",
			map[string]string{"name": "canary-value-" + name}, nil, nil))
	}
}

func disks(names ...string) *outcomeService {
	return &outcomeService{discover: func(s *terraformutils.Service) error {
		addDisks(s, names...)
		return nil
	}}
}

// importSample runs the part of Import that follows the plugin start.
func importSample(t *testing.T, run *importRun, dir, region string, services map[string]*outcomeService, filters ...string) error {
	t.Helper()
	provider := &outcomeProvider{outputTestProvider{testProvider{name: "sample"}}, map[string]terraformutils.ServiceGenerator{}}
	options := ImportOptions{run: run, PathPattern: DefaultPathPattern + region + "/", PathOutput: dir, State: "local", Output: "hcl",
		Filter: filters, Plan: run.command == importreport.CommandPlan}
	for name, service := range services {
		if service != nil { // the provider does not know the others
			provider.catalog[name] = service
		}
		options.Resources = append(options.Resources, name)
	}
	slices.Sort(options.Resources)
	report := options.startReport()
	options.beginScope(report, provider)
	recognizeServices(report, provider, options.Resources)
	defer func() {
		if run.ctx != nil && run.ctx.Err() != nil {
			report.ScopeCancelled()
		}
	}()
	return importScope(provider, options, nil, region, samplePlugin(t), report)
}

// readOutcome ends the command like Execute and checks its public report.
func readOutcome(t *testing.T, run *importRun, err error) (importreport.Outcome, error) {
	t.Helper()
	if err == nil {
		err = run.publishPending()
	}
	run.path, run.format = filepath.Join(t.TempDir(), "outcome.json"), reportOutcome
	err = run.end(err)
	data := savedFile(t, run.path)
	s := schematest.Read(t, "../docs/schemas/import-outcome-v1.schema.json")
	s.Open = true
	for _, problem := range s.Validate(string(data)) {
		t.Errorf("the outcome does not match its schema: %s", problem)
	}
	var o importreport.Outcome
	if err := json.Unmarshal(data, &o); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "canary") {
		t.Errorf("the outcome shows private text: %s", data)
	}
	return o, err
}

func files(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

func quietLog(t *testing.T) {
	old := log.Writer()
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(old) })
}

func TestImportOutcomes(t *testing.T) {
	quietLog(t)
	const typ = "sample_disk"
	for _, tc := range []struct {
		name     string
		service  *outcomeService
		counts   importreport.Counts
		status   importreport.ServiceStatus // without --strict
		reasons  []importreport.Reason
		complete bool
		fails    bool // without --strict
	}{
		{name: "complete", service: disks("a", "b"), complete: true, status: importreport.ServicePublished,
			counts: importreport.Counts{Observed: 2, Imported: 2}},
		{name: "empty", service: disks(), complete: true, status: importreport.ServicePublished},
		{name: "expected skip", complete: true, status: importreport.ServicePublished,
			service: &outcomeService{discover: func(s *terraformutils.Service) error {
				addDisks(s, "a")
				s.CountUnread(importreport.ReasonUnavailable, "sample_other")
				return s.SkipResource(importreport.ReasonProviderManaged, typ, "canary-id-b", "the platform manages it")
			}},
			counts:  importreport.Counts{Observed: 2, Imported: 1, Skipped: 1},
			reasons: []importreport.Reason{importreport.ReasonProviderManaged, importreport.ReasonUnavailable}},
		{name: "credential after refresh", status: importreport.ServicePublished,
			service: &outcomeService{
				discover: func(s *terraformutils.Service) error {
					addDisks(s, "a", "b")
					return nil
				},
				postConvert: func(s *terraformutils.Service) error {
					return s.SkipRefreshed(importreport.ReasonCredential, typ, "it has a secret", func(r *terraformutils.Resource) bool {
						return r.InstanceState.ID == "canary-id-b"
					})
				}},
			counts:  importreport.Counts{Observed: 2, Imported: 1, Skipped: 1},
			reasons: []importreport.Reason{importreport.ReasonCredential}},
		{name: "lost in a hook", status: importreport.ServicePublished,
			service: &outcomeService{
				discover: func(s *terraformutils.Service) error {
					addDisks(s, "a", "b")
					return nil
				},
				postConvert: func(s *terraformutils.Service) error {
					s.Resources = s.Resources[:1]
					return nil
				}},
			counts:  importreport.Counts{Observed: 2, Imported: 1, Skipped: 1},
			reasons: []importreport.Reason{importreport.ReasonUnexplained}},
		{name: "denied list", status: importreport.ServicePublished,
			service: &outcomeService{discover: func(s *terraformutils.Service) error {
				addDisks(s, "a")
				s.CountUnread(importreport.ReasonPermission, "sample_other")
				return nil
			}},
			counts:  importreport.Counts{Observed: 1, Imported: 1},
			reasons: []importreport.Reason{importreport.ReasonPermission}},
		{name: "denied service", status: importreport.ServiceFailed, fails: true,
			service: &outcomeService{discover: func(*terraformutils.Service) error {
				return importreport.WithReason(importreport.ReasonPermission, errors.New("canary-remote-text"))
			}},
			reasons: []importreport.Reason{importreport.ReasonPermission}},
		{name: "throttled service", status: importreport.ServiceFailed, fails: true,
			service: &outcomeService{discover: func(s *terraformutils.Service) error {
				addDisks(s, "a")
				return fmt.Errorf("second page: %w", errThrottled)
			}},
			reasons: []importreport.Reason{importreport.ReasonRateLimit}},
		{name: "partial refresh", service: disks("a", "broken"), status: importreport.ServiceFailed, fails: true,
			counts:  importreport.Counts{Observed: 2, Failed: 1},
			reasons: []importreport.Reason{importreport.ReasonProviderError}},
	} {
		for _, strict := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s strict=%v", tc.name, strict), func(t *testing.T) {
				run, dir := &importRun{ctx: t.Context(), strict: strict}, t.TempDir()
				o, err := readOutcome(t, run, importSample(t, run, dir, "one", map[string]*outcomeService{"disks": {discover: tc.service.discover, postConvert: tc.service.postConvert}}))
				status, counts, published := tc.status, tc.counts, !tc.fails
				if strict && !tc.complete {
					published, counts.Imported = false, 0
					if !tc.fails {
						status = importreport.ServiceWithheld
					}
				}
				code, _ := ExitStatus(err)
				want := 0
				if strict && !tc.complete {
					want = exitStrict
				} else if tc.fails {
					want = 1
				}
				if code != want {
					t.Errorf("exit %d, want %d: %v", code, want, err)
				}
				if got := files(t, dir) != 0; got != published {
					t.Errorf("published files: %v, want %v", got, published)
				}
				if len(o.Scopes) != 1 || len(o.Scopes[0].Services) != 1 {
					t.Fatalf("got %+v", o)
				}
				service := o.Scopes[0].Services[0]
				if service.Status != status || service.Counts != counts || service.Complete != tc.complete || o.Complete != tc.complete || o.Published != published {
					t.Errorf("got %+v, complete %v, published %v", service, o.Complete, o.Published)
				}
				var reasons []importreport.Reason
				for _, reason := range service.Reasons {
					reasons = append(reasons, reason.Code)
				}
				if !slices.Equal(reasons, tc.reasons) {
					t.Errorf("reasons %v, want %v", reasons, tc.reasons)
				}
				if err != nil && strings.Contains(err.Error(), "canary") {
					t.Errorf("the error shows private text: %v", err)
				}
			})
		}
	}
}

func namesakes(names ...string) *outcomeService {
	return &outcomeService{discover: func(s *terraformutils.Service) error {
		for i, name := range names {
			s.Resources = append(s.Resources, terraformutils.NewResource(fmt.Sprint(i+1), "web", "sample_disk", "sample", map[string]string{"name": name}, nil, nil))
		}
		return nil
	}}
}

// Filters on attributes run after the refresh. A name that is unique after them
// keeps the address that it had before names were separated.
func TestNamesAreSeparatedAfterAttributeFilters(t *testing.T) {
	quietLog(t)
	for _, tc := range []struct {
		filters, want []string
	}{
		{[]string{"Name=name;Value=prod"}, []string{"tfer--web"}},
		{nil, []string{"tfer--web-6b86b273ff34fce1", "tfer--web-d4735e3a265e16ee"}},
	} {
		dir := t.TempDir()
		run := &importRun{ctx: t.Context()}
		if err := importSample(t, run, dir, "", map[string]*outcomeService{"disks": namesakes("prod", "test")}, tc.filters...); err != nil {
			t.Fatal(err)
		}
		var got []string
		err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.Name() != "terraform.tfstate" {
				return err
			}
			var state struct{ Resources []struct{ Name string } }
			if err := json.Unmarshal(savedFile(t, path), &state); err != nil {
				return err
			}
			for _, r := range state.Resources {
				got = append(got, r.Name)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(got)
		if !slices.Equal(got, tc.want) {
			t.Errorf("filters %q: names %q, want %q", tc.filters, got, tc.want)
		}
	}
}

func TestFailedNamesakesAreCountedInOutcome(t *testing.T) {
	quietLog(t)
	run := &importRun{ctx: t.Context()}
	err := importSample(t, run, t.TempDir(), "", map[string]*outcomeService{"disks": namesakes("broken-a", "broken-b")})
	o, _ := readOutcome(t, run, err)
	if got := o.Scopes[0].Services[0].Counts; got.Observed != 2 || got.Failed != 2 {
		t.Errorf("counts = %+v, want 2 observed and 2 failed", got)
	}
}

// One incomplete region keeps the complete ones from being published too, and
// all of them keep what an earlier import wrote.
func TestStrictDecidesBeforeAnyScopeIsPublished(t *testing.T) {
	quietLog(t)
	denied := &outcomeService{discover: func(s *terraformutils.Service) error {
		s.CountUnread(importreport.ReasonPermission, "sample_disk")
		return nil
	}}
	dir := t.TempDir()
	first := &importRun{ctx: t.Context(), strict: true}
	if err := errors.Join(importSample(t, first, dir, "one", map[string]*outcomeService{"disks": disks("a")}),
		importSample(t, first, dir, "two", map[string]*outcomeService{"disks": disks("a")})); err != nil {
		t.Fatal(err)
	}
	if files(t, dir) != 0 {
		t.Fatal("published before the last scope was checked")
	}
	if o, err := readOutcome(t, first, nil); err != nil || !o.Published || !o.Strict || o.Command != "import" {
		t.Fatalf("complete scopes: %+v, %v", o, err)
	}
	state := filepath.Join(dir, "sample", "disks", "one", "terraform.tfstate")
	before := savedFile(t, state)

	second := &importRun{ctx: t.Context(), strict: true}
	if err := errors.Join(importSample(t, second, dir, "one", map[string]*outcomeService{"disks": disks("a", "b")}),
		importSample(t, second, dir, "two", map[string]*outcomeService{"disks": denied})); err != nil {
		t.Fatal(err)
	}
	o, err := readOutcome(t, second, nil)
	if code, _ := ExitStatus(err); code != exitStrict || !strings.Contains(err.Error(), "sample disks: permission, sample_disk") {
		t.Fatalf("exit %d: %v", code, err)
	}
	if string(savedFile(t, state)) != string(before) || o.Published || !o.Scopes[0].Complete || o.Scopes[0].Output.Published || o.Scopes[1].Complete {
		t.Errorf("changed the output or lost a scope: %+v", o)
	}
	if o.Scopes[0].Output.Location != "{output}/{provider}/{service}/{folder}/" {
		t.Errorf("location %q", o.Scopes[0].Output.Location)
	}
}

// A provider can drop resources after every service is done.
func TestPostProcessingLosses(t *testing.T) {
	quietLog(t)
	for name, want := range map[string]importreport.Reason{"explained": importreport.ReasonDuplicate, "silent": importreport.ReasonUnexplained} {
		for _, strict := range []bool{false, true} {
			provider, plan, _ := replayFixture(t)
			var target terraformutils.ProviderGenerator = &overlappingServicesProvider{*provider}
			if want == importreport.ReasonDuplicate {
				target = &explainedOverlapProvider{overlappingServicesProvider{*provider}}
			}
			run := &importRun{ctx: t.Context(), strict: strict}
			options := plan.Options
			options.run, options.Resources = run, []string{"configmaps", "configmapdata"}
			dir := options.PathOutput
			report := options.startReport()
			options.beginScope(report, target)
			mapping := terraformutils.NewProvidersMapping(target)
			for service, typ := range map[string]string{"configmaps": "sample_config_map", "configmapdata": "sample_config_map_data"} {
				mapping.AddService(service, &terraformutils.Service{Resources: []terraformutils.Resource{replayResource("1", "one", typ)}})
				report.RecognizeService(service)
				report.ServiceDiscovered(service, 0, 1)
			}
			o, err := readOutcome(t, run, importFromPlan(mapping, options, nil, report, 0))
			data := o.Scopes[0].Services[0]
			if data.Service != "configmapdata" || len(data.Reasons) != 1 || data.Reasons[0].Code != want || data.Reasons[0].Objects != 1 ||
				o.Complete != want.Expected() {
				t.Errorf("%s: %+v", name, o)
			}
			code, _ := ExitStatus(err)
			refused := strict && !want.Expected()
			if (code == exitStrict) != refused || code != 0 && !refused || (files(t, dir) == 0) != refused {
				t.Errorf("%s strict=%v: exit %d, %v", name, strict, code, err)
			}
		}
	}
}

type explainedOverlapProvider struct{ overlappingServicesProvider }

func (*explainedOverlapProvider) DroppedDuplicates() map[string][]importreport.Skip {
	return map[string][]importreport.Skip{"configmapdata": {{Reason: importreport.ReasonDuplicate, Type: "sample_config_map_data", Objects: 1}}}
}

// What one scope would refuse must show before another scope replaces files.
func TestStrictChecksEveryDestinationFirst(t *testing.T) {
	quietLog(t)
	for _, plan := range []bool{false, true} {
		for name, damage := range map[string]func(*testing.T, string){
			"fewer resources": func(*testing.T, string) {},
			"foreign file": func(t *testing.T, folder string) {
				if err := os.RemoveAll(folder); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(folder, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			},
		} {
			t.Run(fmt.Sprintf("%s plan=%v", name, plan), func(t *testing.T) {
				dir := t.TempDir()
				importBoth := func(first, second *outcomeService) (importreport.Outcome, error) {
					run := &importRun{ctx: t.Context(), strict: true, command: map[bool]string{true: importreport.CommandPlan}[plan]}
					return readOutcome(t, run, errors.Join(importSample(t, run, dir, "one", map[string]*outcomeService{"disks": first}),
						importSample(t, run, dir, "two", map[string]*outcomeService{"disks": second})))
				}
				if _, err := importBoth(disks("a"), disks("a", "b")); err != nil {
					t.Fatal(err)
				}
				service, file := "disks", "terraform.tfstate"
				if plan {
					service, file = "terraformer", "plan.json"
				}
				first := filepath.Join(dir, "sample", service, "one", file)
				before := savedFile(t, first)
				damage(t, filepath.Join(dir, "sample", service, "two"))
				o, err := importBoth(disks("a", "b"), disks("a"))
				if code, _ := ExitStatus(err); code != 1 || !strings.Contains(err.Error(), "nothing was published") {
					t.Fatalf("exit %d, %v", code, err)
				}
				if o.Scopes[0].Output.Published || o.Published || o.Scopes[1].Reasons[0].Code != importreport.ReasonPublication || len(o.Scopes[0].Reasons) != 0 {
					t.Errorf("got %+v", o)
				}
				if string(savedFile(t, first)) != string(before) {
					t.Error("the first scope changed its files")
				}
			})
		}
	}
}

// Both folders are still empty, so only a comparison finds the collision.
func TestStrictScopesCannotShareAnOutput(t *testing.T) {
	quietLog(t)
	for _, command := range []string{importreport.CommandImport, importreport.CommandPlan} {
		run, dir := &importRun{ctx: t.Context(), strict: true, command: command}, t.TempDir()
		if err := importSample(t, run, dir, "one", map[string]*outcomeService{"disks": disks("a")}); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(dir, link); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		o, err := readOutcome(t, run, importSample(t, run, link, "one", map[string]*outcomeService{"disks": disks("a")}))
		if code, _ := ExitStatus(err); code != 1 || !strings.Contains(err.Error(), "would write to") {
			t.Errorf("%s: exit %d, %v", command, code, err)
		}
		if files(t, dir) != 0 || o.Published || len(o.Scopes[1].Reasons) != 1 || o.Scopes[1].Reasons[0].Code != importreport.ReasonPublication {
			t.Errorf("%s: %+v", command, o)
		}
	}
}

type filteringProvider struct{ overlappingServicesProvider }

func (*filteringProvider) DroppedByFilters() map[string]map[string]int {
	return map[string]map[string]int{"configmapdata": {"sample_config_map_data": 1}}
}

func TestPostProcessingFilters(t *testing.T) {
	report := importreport.New()
	report.BeginScope("sample", 0, importreport.Output{})
	mapping := terraformutils.NewProvidersMapping(nil)
	mapping.AddService("configmapdata", &terraformutils.Service{Resources: []terraformutils.Resource{replayResource("1", "one", "sample_config_map_data")}})
	report.RecognizeService("configmapdata")
	losses := mapping.CheckLosses(report)
	explainPostProcessing(report, &filteringProvider{})
	losses(nil)
	if rows := report.ServiceSkips("configmapdata").All(); len(rows) != 0 {
		t.Errorf("a filtered object counts as lost: %v", rows)
	}
}

// The temporary disk can be full or fail. The report must say so.
func TestHeldPlanFailuresAreReported(t *testing.T) {
	quietLog(t)
	for name, tc := range map[string]struct {
		prepare func(*testing.T)
		damage  func(*testing.T, *importRun)
		want    string
	}{
		"store": {prepare: func(t *testing.T) {
			missing := filepath.Join(t.TempDir(), "missing")
			for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
				t.Setenv(name, missing)
			}
		}, want: "cannot hold the import on disk"},
		"load": {damage: func(t *testing.T, run *importRun) {
			if _, err := run.held.file.WriteAt([]byte("!"), 0); err != nil {
				t.Fatal(err)
			}
		}, want: "cannot read the held import"},
	} {
		t.Run(name, func(t *testing.T) {
			run, dir := &importRun{ctx: t.Context(), strict: true, command: importreport.CommandImport}, t.TempDir()
			if tc.prepare != nil {
				tc.prepare(t)
			}
			err := importSample(t, run, dir, "one", map[string]*outcomeService{"disks": disks("a")})
			if tc.damage != nil {
				if err != nil {
					t.Fatal(err)
				}
				tc.damage(t, run)
			}
			o, err := readOutcome(t, run, err)
			if code, _ := ExitStatus(err); code != 1 || !strings.Contains(err.Error(), tc.want) || files(t, dir) != 0 {
				t.Errorf("exit %d, %v", code, err)
			}
			if rows := o.Scopes[0].Reasons; o.Complete || o.Published || len(rows) != 1 || rows[0].Code != importreport.ReasonPublication {
				t.Errorf("got %+v", o)
			}
			if !slices.ContainsFunc(run.report.Events, func(e importreport.ResourceEvent) bool { return e.Status == importreport.StatusFailed }) {
				t.Error("the events report has no failure")
			}
		})
	}
}

// A strict refusal always says which service stopped it.
func TestStrictRefusalNamesUnstartedServices(t *testing.T) {
	report := importreport.New()
	report.BeginScope("sample", 0, importreport.Output{})
	report.RecognizeService("disks").Add(importreport.Skip{Reason: importreport.ReasonOperatorInput, Lists: 1})
	refusal := &strictError{report.Outcome(importreport.Options{Strict: true, Accept: []importreport.Reason{importreport.ReasonOperatorInput}})}
	if text := refusal.Error(); !strings.Contains(text, "sample disks: operator-input") {
		t.Errorf("got %q", text)
	}
}

func TestCancelledImportOutcome(t *testing.T) {
	quietLog(t)
	for _, strict := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		run, dir := &importRun{ctx: ctx, strict: strict}, t.TempDir()
		err := importSample(t, run, dir, "one", map[string]*outcomeService{
			"a": {discover: func(s *terraformutils.Service) error {
				addDisks(s, "a")
				cancel()
				return nil
			}},
			"b": disks("b"),
		})
		o, err := readOutcome(t, run, err)
		if code, _ := ExitStatus(err); code != 1 || !errors.Is(err, context.Canceled) {
			t.Errorf("strict %v: exit %d, %v", strict, code, err)
		}
		services := o.Scopes[0].Services
		if files(t, dir) != 0 || o.Complete || o.Published || services[0].Status != importreport.ServiceWithheld || services[0].Counts.Observed != 1 ||
			services[1].Status != importreport.ServiceNotStarted || services[1].Reasons[0].Code != importreport.ReasonCancelled {
			t.Errorf("strict %v: %+v", strict, o)
		}
	}

	// Between the last check and the first file.
	ctx, cancel := context.WithCancel(t.Context())
	run, dir := &importRun{ctx: ctx, strict: true}, t.TempDir()
	if err := importSample(t, run, dir, "one", map[string]*outcomeService{"a": disks("a")}); err != nil {
		t.Fatal(err)
	}
	cancel()
	if o, err := readOutcome(t, run, nil); !errors.Is(err, context.Canceled) || files(t, dir) != 0 || o.Complete {
		t.Errorf("published after cancellation: %+v, %v", o, err)
	}
}

// Both reports must tell the interrupted service from the next one, also if its
// client answers the interrupt with an error of its own.
func TestInterruptedServiceIsReported(t *testing.T) {
	quietLog(t)
	ctx, cancel := context.WithCancel(t.Context())
	run, dir := &importRun{ctx: ctx}, t.TempDir()
	err := importSample(t, run, dir, "one", map[string]*outcomeService{
		"a": {discover: func(*terraformutils.Service) error {
			cancel()
			return errors.New("429 Too Many Requests")
		}},
		"b": disks("b"),
	})
	var events []string
	for _, e := range run.report.Events {
		events = append(events, fmt.Sprintf("%s %s %s", e.Service, e.Status, e.Error))
	}
	if !slices.Equal(events, []string{"a failed discovery was interrupted"}) {
		t.Errorf("events = %q", events)
	}
	o, err := readOutcome(t, run, err)
	if code, _ := ExitStatus(err); code != 1 || !errors.Is(err, context.Canceled) {
		t.Errorf("exit %d, %v", code, err)
	}
	scope := o.Scopes[0]
	a, b := scope.Services[0], scope.Services[1]
	if a.Status != importreport.ServiceFailed || len(a.Reasons) != 1 || a.Reasons[0].Code != importreport.ReasonCancelled ||
		b.Status != importreport.ServiceNotStarted || scope.Output.Status != importreport.OutputWithheld {
		t.Errorf("%+v", scope)
	}
}

// Discovery has its own goroutine, where a crash would end the process without
// a report and leave the plugin running.
func TestDiscoveryCrashIsReported(t *testing.T) {
	quietLog(t)
	run, dir := &importRun{ctx: t.Context()}, t.TempDir()
	err := importSample(t, run, dir, "one", map[string]*outcomeService{
		"a": {discover: func(*terraformutils.Service) error { panic("canary") }},
		"b": disks("b"),
	})
	o, err := readOutcome(t, run, err)
	if code, _ := ExitStatus(err); code != 1 || strings.Contains(err.Error(), "canary") {
		t.Errorf("exit %d, %v", code, err)
	}
	if service := o.Scopes[0].Services[0]; files(t, dir) != 0 || o.Published || len(service.Reasons) != 1 || service.Reasons[0].Code != importreport.ReasonInternal ||
		o.Scopes[0].Output.Status != importreport.OutputFailed {
		t.Errorf("%+v", o)
	}
}

// Most services and some SDKs take no context, so an interrupt must not wait
// until their current list ends.
func TestInterruptStopsBlockedDiscovery(t *testing.T) {
	quietLog(t)
	ctx, cancel := context.WithCancel(t.Context())
	release := make(chan struct{})
	defer close(release)
	run, dir := &importRun{ctx: ctx}, t.TempDir()
	done := make(chan error, 1)
	go func() {
		done <- importSample(t, run, dir, "one", map[string]*outcomeService{
			"a": {discover: func(*terraformutils.Service) error {
				cancel()
				<-release
				return nil
			}},
			"b": disks("b"),
		})
	}()
	var err error
	select {
	case err = <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("still waiting for discovery after the interrupt")
	}
	o, err := readOutcome(t, run, err)
	if code, _ := ExitStatus(err); code != 1 || !errors.Is(err, context.Canceled) {
		t.Errorf("exit %d, %v", code, err)
	}
	services := o.Scopes[0].Services
	if files(t, dir) != 0 || o.Complete || o.Published || services[0].Reasons[0].Code != importreport.ReasonCancelled || services[1].Status != importreport.ServiceNotStarted ||
		services[0].Status != importreport.ServiceFailed || o.Scopes[0].Output.Status != importreport.OutputWithheld {
		t.Errorf("%+v", o)
	}
}

// A region that lacks an ID says nothing until every region has answered.
func TestImportFindsRequestedIDs(t *testing.T) {
	quietLog(t)
	const wanted = "disk=canary-id-a:canary-id-b"
	for _, tc := range []struct {
		name          string
		filters       []string
		second        []string // what the second region has
		missing, code int
		unmatched     int
	}{
		{"each region has one", []string{wanted}, []string{"b", "c"}, 0, 0, 0},
		{"neither region has one", []string{wanted}, []string{"c"}, 1, exitStrict, 0},
		{"global filter", []string{"Name=id;Value=canary-id-a:canary-id-x"}, nil, 1, exitStrict, 0},
		{"unknown type", []string{wanted, "canary=canary-id-a"}, []string{"b"}, 1, exitStrict, 0},
		{"other fields", []string{"Type=disk;Name=name;Value=canary-value-b", "Type=disk;Name=name;Value=canary-value-z"}, []string{"b"}, 0, 0, 1},
	} {
		for _, strict := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s strict=%v", tc.name, strict), func(t *testing.T) {
				run, dir := &importRun{ctx: t.Context(), strict: strict}, t.TempDir()
				for i, names := range [][]string{{"a", "c"}, tc.second} {
					service := map[string]*outcomeService{"disks": disks(names...), "other": disks()}
					if err := importSample(t, run, dir, fmt.Sprint("region", i), service, tc.filters...); err != nil {
						t.Fatal(err)
					}
				}
				o, err := readOutcome(t, run, nil)
				want := 0
				if strict {
					want = tc.code
				}
				code, _ := ExitStatus(err)
				if code != want || (files(t, dir) != 0) != (want == 0) {
					t.Errorf("exit %d, want %d: %v", code, want, err)
				}
				if o.NotFound != tc.missing || o.UnmatchedFilters != tc.unmatched || o.Complete != (tc.missing == 0) {
					t.Errorf("%d missing IDs, %d unmatched filters, complete %v", o.NotFound, o.UnmatchedFilters, o.Complete)
				}
			})
		}
	}

	// Only the private report of a strict command names the ID.
	for _, strict := range []bool{false, true} {
		run := &importRun{ctx: t.Context(), strict: strict, path: filepath.Join(t.TempDir(), "events.json"), format: reportEvents}
		if err := importSample(t, run, t.TempDir(), "one", map[string]*outcomeService{"disks": disks("a")}, wanted); err != nil {
			t.Fatal(err)
		}
		err := run.end(run.publishPending())
		if strict == (err == nil) || err != nil && strings.Contains(err.Error(), "canary") {
			t.Errorf("strict %v: %v", strict, err)
		}
		if strings.Contains(string(savedFile(t, run.path)), "canary-id-b") != strict {
			t.Errorf("strict %v: wrong private report", strict)
		}
	}
}

func TestStrictAcceptsKnownSkips(t *testing.T) {
	quietLog(t)
	skip := func(reasons ...importreport.Reason) *outcomeService {
		return &outcomeService{discover: func(s *terraformutils.Service) error {
			addDisks(s, "a")
			for _, reason := range reasons {
				s.CountObjects(reason, "sample_disk", 1)
			}
			return nil
		}}
	}
	unselected := &outcomeService{discover: func(s *terraformutils.Service) error {
		addDisks(s, "a")
		s.CountUnselected("sample_disk")
		return nil
	}}
	for _, tc := range []struct {
		service *outcomeService
		accept  []string
		code    int
	}{
		{skip(importreport.ReasonCredential, importreport.ReasonOwnership), []string{"credential"}, 0},
		{skip(importreport.ReasonCredential, importreport.ReasonUnsupported), []string{"credential"}, exitStrict},
		{skip(importreport.ReasonCredential, importreport.ReasonUnsupported), []string{"unsupported", "credential"}, 0},
		{unselected, acceptable(), 0},
	} {
		run, dir := &importRun{ctx: t.Context(), strict: true, accept: tc.accept}, t.TempDir()
		o, err := readOutcome(t, run, importSample(t, run, dir, "one", map[string]*outcomeService{"disks": tc.service}))
		if code, _ := ExitStatus(err); code != tc.code || (files(t, dir) != 0) != (code == 0) || o.Complete || len(o.Accepted) != len(tc.accept) {
			t.Errorf("accept %v: exit %d, want %d; %+v", tc.accept, code, tc.code, o)
		}
	}
}

type sampleScope struct {
	region   string
	services map[string]*outcomeService
}

// runSample runs an import of several regions through the real command tree,
// so that flags, hooks, report and exit code are the ones of a user.
func runSample(ctx context.Context, t *testing.T, run *importRun, dir string, scopes []sampleScope, filters []string, args ...string) (importreport.Outcome, int, error) {
	t.Helper()
	root := newCmdRoot(run)
	parent, _, err := root.Find([]string{"import"})
	if err != nil {
		t.Fatal(err)
	}
	command := &cobra.Command{Use: "sample", RunE: func(*cobra.Command, []string) error {
		for _, scope := range scopes {
			if err := importSample(t, run, dir, scope.region, scope.services, filters...); err != nil {
				return err
			}
		}
		return nil
	}}
	command.Flags().StringSlice("resources", nil, "")
	parent.AddCommand(command)
	path := filepath.Join(t.TempDir(), "outcome.json")
	root.SetArgs(append([]string{"import", "sample", "--report=" + path, "--report-format=outcome"}, args...))
	root.SetErr(io.Discard)
	code, err := ExitStatus(run.execute(ctx, root))
	data := savedFile(t, path)
	s := schematest.Read(t, "../docs/schemas/import-outcome-v1.schema.json")
	s.Open = true
	for _, problem := range s.Validate(string(data)) {
		t.Errorf("the outcome does not match its schema: %s", problem)
	}
	if strings.Contains(string(data), "canary") {
		t.Errorf("the outcome shows private text: %s", data)
	}
	var o importreport.Outcome
	if err := json.Unmarshal(data, &o); err != nil {
		t.Fatal(err)
	}
	return o, code, err
}

func counting(count func(*terraformutils.Service)) *outcomeService {
	return &outcomeService{discover: func(s *terraformutils.Service) error {
		addDisks(s, "a")
		count(s)
		return nil
	}}
}

// The table in docs/import-outcome.md is a promise to scripts. Each row runs
// with two regions and two services. The second region has the problem.
func TestDocumentedOutcomes(t *testing.T) {
	quietLog(t)
	type situation struct {
		last    *outcomeService // default: complete
		filters []string
		file    string // of the user, in the last output folder
		// between runs before the last region is written
		between func(cancel func())
	}
	cancelled := func(cancel func()) *outcomeService {
		return counting(func(*terraformutils.Service) { cancel() })
	}
	situations := map[string]func(cancel func()) situation{
		"Nothing is left out": func(func()) situation { return situation{} },
		"Only expected exclusions, such as an object that the platform manages": func(func()) situation {
			return situation{last: counting(func(s *terraformutils.Service) {
				s.CountObjects(importreport.ReasonProviderManaged, "sample_disk", 1)
				s.CountUnread(importreport.ReasonUnavailable, "sample_other")
			})}
		},
		"A known skip, such as an object with a secret": func(func()) situation {
			return situation{last: counting(func(s *terraformutils.Service) { s.CountObjects(importreport.ReasonCredential, "sample_disk", 1) })}
		},
		"Two known skips, but you accept only one code": func(func()) situation {
			return situation{last: counting(func(s *terraformutils.Service) {
				s.CountObjects(importreport.ReasonCredential, "sample_disk", 1)
				s.CountObjects(importreport.ReasonUnsupported, "sample_disk", 1)
			})}
		},
		"A list that needs a filter or option from you": func(func()) situation {
			return situation{last: counting(func(s *terraformutils.Service) { s.CountUnselected("sample_disk") })}
		},
		"An unread list, such as an optional service that denies access": func(func()) situation {
			return situation{last: counting(func(s *terraformutils.Service) { s.CountUnread(importreport.ReasonPermission, "sample_disk") })}
		},
		"A service or object that failed": func(func()) situation { return situation{last: disks("a", "broken")} },
		"An ID in a filter that nothing has": func(func()) situation {
			return situation{filters: []string{"disk=canary-id-a:canary-id-z"}}
		},
		"A skipped object that a filter names by ID": func(func()) situation {
			return situation{filters: []string{"disk=canary-id-a:canary-id-z"}, last: counting(func(s *terraformutils.Service) {
				s.CountSkipped(importreport.ReasonCredential, "sample_disk", "canary-id-z")
			})}
		},
		"An interruption during discovery": func(cancel func()) situation { return situation{last: cancelled(cancel)} },
		"A failed check before writing, such as an output folder with a foreign state file": func(func()) situation {
			return situation{file: "terraform.tfstate"}
		},
		"A failure while writing the last region": func(func()) situation { return situation{file: "provider.tf"} },
		"An interruption after the first region was written": func(cancel func()) situation {
			return situation{between: func(func()) { cancel() }}
		},
	}
	_, table, _ := strings.Cut(string(savedFile(t, "../docs/import-outcome.md")), "\n| Situation | Options | Complete | Accepted | Published | Exit code |\n|---|---|---|---|---|---|\n")
	table, _, _ = strings.Cut(table, "\n\n")
	tested := map[string]bool{}
	for line := range strings.Lines(table) {
		cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
		for i := range cells {
			cells[i] = strings.Trim(strings.TrimSpace(cells[i]), "`")
		}
		if len(cells) != 6 || situations[cells[0]] == nil {
			t.Errorf("no test for this row: %s", line)
			continue
		}
		tested[cells[0]] = true
		t.Run(cells[0]+" "+cells[1], func(t *testing.T) {
			var args []string
			switch cells[1] {
			case "none":
			case "--strict":
				args = []string{"--strict"}
			case "--strict-accept":
				args = []string{"--strict", "--strict-accept=credential,operator-input"}
			default:
				t.Fatalf("unknown options %q", cells[1])
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			dir, tc := t.TempDir(), situations[cells[0]](cancel)
			state := func(region, name string) string { return filepath.Join(dir, "sample", "disks", region, name) }
			if tc.file != "" {
				if err := errors.Join(os.MkdirAll(state("two", ""), 0o700), os.WriteFile(state("two", tc.file), []byte("{}"), 0o600)); err != nil {
					t.Fatal(err)
				}
			}
			if tc.last == nil {
				tc.last = disks("a")
			}
			run := &importRun{}
			scopes := []sampleScope{
				{"one", map[string]*outcomeService{"disks": disks("a"), "empty": disks()}},
				{"two", map[string]*outcomeService{"disks": tc.last, "empty": disks()}},
			}
			if tc.between != nil {
				nothing := func() error { return nil }
				first := scopes[1].services["empty"].discover
				scopes[1].services["empty"].discover = func(s *terraformutils.Service) error {
					run.pending = append(run.pending, pendingScope{nothing, func() error { tc.between(cancel); return nil }})
					return first(s)
				}
			}
			o, code, err := runSample(ctx, t, run, dir, scopes, tc.filters, args...)

			accepted := "–"
			for _, scope := range o.Scopes {
				rows := slices.Clone(scope.Reasons)
				for _, service := range scope.Services {
					rows = append(rows, service.Reasons...)
				}
				for _, row := range rows {
					switch {
					case !o.Strict || row.Expected:
					case !row.Accepted:
						accepted = "no"
					case accepted != "no":
						accepted = "yes"
					}
				}
			}
			written := 0
			for i, region := range []string{"one", "two"} {
				data, _ := os.ReadFile(state(region, "terraform.tfstate"))
				onDisk := len(data) > len("{}")
				if onDisk {
					written++
				}
				if i < len(o.Scopes) && o.Scopes[i].Output.Published != onDisk {
					t.Errorf("%s: published %v, but on disk %v", region, o.Scopes[i].Output.Published, onDisk)
				}
			}
			if o.Published != (written == 2) {
				t.Errorf("published %v with %d regions on disk", o.Published, written)
			}
			got := []string{cells[0], cells[1], fmt.Sprint(o.Complete), accepted, []string{"no", "partly", "yes"}[written], fmt.Sprint(code)}
			if !slices.Equal(got, cells) {
				t.Errorf("got  %q\nwant %q\n%v\n%+v", got, cells, err, o)
			}
		})
	}
	for name := range situations {
		if !tested[name] {
			t.Errorf("docs/import-outcome.md has no row for %q", name)
		}
	}
}

// A code says why something is missing. It must not decide alone if the user
// can accept it. Every case also has skips that the user does accept, in the
// same service and with the same codes.
func TestStrictAcceptCoversOnlyKnownSkips(t *testing.T) {
	quietLog(t)
	const exact = "disk=canary-id-a:canary-id-b"
	type hook = func(*terraformutils.Service) error
	failure := func(err error) hook { return func(*terraformutils.Service) error { return err } }
	unread := func(reason importreport.Reason) hook {
		return func(s *terraformutils.Service) error {
			s.CountUnread(reason, "sample_disk")
			return nil
		}
	}
	keepFirst := func(s *terraformutils.Service) error {
		s.Resources = s.Resources[:1]
		return nil
	}
	type testCase struct {
		name        string
		discover    hook
		postConvert hook
		filter      string
		passes      bool
	}
	cases := []testCase{
		{name: "permission", discover: unread(importreport.ReasonPermission)},
		{name: "failed list", discover: unread(importreport.ReasonIncompleteDiscovery)},
		{name: "denied service", discover: failure(importreport.WithReason(importreport.ReasonPermission, errors.New("canary")))},
		{name: "throttled", discover: failure(errors.New("ThrottledException: canary"))},
		{name: "expired session", discover: failure(errors.New("ExpiredToken: canary"))},
		{name: "refresh", discover: func(s *terraformutils.Service) error { addDisks(s, "broken"); return nil }},
		{name: "crash", postConvert: func(*terraformutils.Service) error { panic("canary") }},
		{name: "silent drop", postConvert: keepFirst},
		{name: "missing ID", filter: "disk=canary-id-a:canary-id-z"},
		{name: "missing ID everywhere", filter: "Name=id;Value=canary-id-a:canary-id-z"},
	}
	for _, code := range acceptable() {
		reason := importreport.Reason(code)
		cases = append(cases,
			testCase{name: code + " for an unread list", discover: unread(reason)},
			testCase{name: code + " for a failed service", discover: failure(importreport.WithReason(reason, errors.New("canary")))},
			testCase{name: code + " for a failed hook", postConvert: failure(importreport.WithReason(reason, errors.New("canary")))},
			testCase{name: code + " for a requested object", filter: "disk=canary-id-a:canary-id-z", discover: func(s *terraformutils.Service) error {
				s.CountSkipped(reason, "sample_disk", "canary-id-z")
				return nil
			}},
			testCase{name: code + " for a refused request", filter: "disk=canary-id-a:canary-id-z", discover: func(s *terraformutils.Service) error {
				return s.SkipResource(reason, "sample_disk", "canary-id-z", "canary")
			}},
			testCase{name: code + " for a requested object after discovery", filter: exact, postConvert: func(s *terraformutils.Service) error {
				s.CountObjects(reason, "sample_disk", 1)
				return keepFirst(s)
			}},
		)
	}
	other := func(s *terraformutils.Service) error {
		s.CountObjects(importreport.ReasonUnsupported, "sample_disk", 1)
		return nil
	}
	cases = append(cases,
		testCase{name: "only known skips", passes: true},
		// Some services also count what the filter excludes.
		testCase{name: "another object of a requested type", filter: exact, discover: other, passes: true},
		testCase{name: "another object after discovery", filter: exact, postConvert: other, passes: true},
	)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service := &outcomeService{postConvert: tc.postConvert, discover: func(s *terraformutils.Service) error {
				addDisks(s, "a", "b")
				for _, code := range acceptable() {
					s.CountObjects(importreport.Reason(code), "sample_other", 1)
				}
				s.CountUnselected("sample_disk")
				if tc.discover != nil {
					return tc.discover(s)
				}
				return nil
			}}
			var filters []string
			if tc.filter != "" {
				filters = []string{tc.filter}
			}
			dir := t.TempDir()
			o, code, err := runSample(t.Context(), t, &importRun{}, dir, []sampleScope{
				{"one", map[string]*outcomeService{"disks": disks("a", "b")}},
				{"two", map[string]*outcomeService{"disks": service, "empty": disks()}},
			}, filters, "--strict", "--strict-accept="+strings.Join(acceptable(), ","))
			want := exitStrict
			if tc.passes {
				want = 0
			}
			if code != want || (files(t, dir) != 0) != tc.passes || o.Published != tc.passes || o.Complete {
				t.Errorf("exit %d, want %d: %v\n%+v", code, want, err, o)
			}
			if err != nil && strings.Contains(err.Error(), "canary") {
				t.Errorf("the refusal shows private text: %v", err)
			}
		})
	}
}

// Each value is private for another reason. All must reach the command, and
// none its public report.
func TestPublicReportHasNoPrivateText(t *testing.T) {
	const (
		name     = "payroll-prod-database"
		id       = "i-0123456789abcdef0"
		arn      = "arn:aws:sns:us-east-1:111122223333:board-alerts"
		endpoint = "https://10.20.30.40:8443/internal"
		value    = "cost-center-4711"
		text     = "user alice is not authorized"
		folder   = "acme-prod"
		unknown  = "acme_internal_service"
	)
	private := []string{name, id, arn, "111122223333", "board-alerts", endpoint, "10.20.30.40", value, "alice", folder, unknown}
	object := func(id string) terraformutils.Resource {
		return terraformutils.NewResource(id, name, "sample_disk", "sample", map[string]string{"name": name}, nil, nil)
	}
	add := func(resources ...terraformutils.Resource) *outcomeService {
		return &outcomeService{discover: func(s *terraformutils.Service) error {
			s.Resources = append(s.Resources, resources...)
			return nil
		}}
	}
	remote := importreport.Guidance(text + " at " + endpoint)
	skipping := add(object(id))
	skipping.discover = func(s *terraformutils.Service) error {
		s.Resources = append(s.Resources, object(id))
		s.CountObjects(importreport.ReasonPermission, name, 1) // a mistake: not a type
		return s.SkipResource(importreport.ReasonCredential, "sample_other", arn, value)
	}
	hook := add(object(id))
	hook.postConvert = func(*terraformutils.Service) error {
		return importreport.WithReason(importreport.ReasonConversion, remote)
	}
	crash := add(object(id))
	crash.postConvert = func(*terraformutils.Service) error { panic(text + endpoint) }
	for _, tc := range []struct {
		name     string
		services map[string]*outcomeService
		filters  []string
		occupied bool
		log      []string // proves that the case has the values
	}{
		{name: "imported", services: map[string]*outcomeService{"disks": add(object(id))}},
		{name: "skipped", services: map[string]*outcomeService{"disks": skipping}, log: []string{arn, value}},
		{name: "failed service", services: map[string]*outcomeService{"disks": {discover: func(*terraformutils.Service) error { return remote }}}, log: []string{text, endpoint}},
		{name: "failed object", services: map[string]*outcomeService{"disks": add(object("broken-" + id))}, log: []string{name}},
		{name: "failed hook", services: map[string]*outcomeService{"disks": hook}, log: []string{text, endpoint}},
		{name: "crash", services: map[string]*outcomeService{"disks": crash}},
		{name: "unknown service", services: map[string]*outcomeService{"disks": disks(), unknown: nil}, log: []string{unknown}},
		{name: "missing IDs", services: map[string]*outcomeService{"disks": add(object(id))},
			filters: []string{"disk='" + arn + "'", "Type=disk;Name=name;Value=" + value, unknown + "=" + id}},
		{name: "failed publication", services: map[string]*outcomeService{"disks": add(object(id))}, occupied: true},
	} {
		for _, strict := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s strict=%v", tc.name, strict), func(t *testing.T) {
				var output strings.Builder
				old := log.Writer()
				log.SetOutput(&output)
				defer log.SetOutput(old)
				dir := filepath.Join(t.TempDir(), folder)
				if tc.occupied {
					if err := errors.Join(os.MkdirAll(filepath.Join(dir, "sample", "disks"), 0o700), os.WriteFile(filepath.Join(dir, "sample", "disks", folder), nil, 0o600)); err != nil {
						t.Fatal(err)
					}
				}
				var args []string
				if strict {
					args = []string{"--strict"}
				}
				run := &importRun{}
				o, code, err := runSample(t.Context(), t, run, dir, []sampleScope{{folder, tc.services}}, tc.filters, args...)
				var public, events strings.Builder
				if err := errors.Join(o.Write(&public), run.report.WriteJSON(&events)); err != nil {
					t.Fatal(err)
				}
				if code == exitStrict {
					public.WriteString(err.Error()) // a refusal has only what the outcome has
				}
				for _, secret := range private {
					if strings.Contains(strings.ToLower(public.String()), strings.ToLower(secret)) {
						t.Errorf("the public report shows %q: %s", secret, public.String())
					}
				}
				for _, secret := range tc.log {
					if !strings.Contains(output.String()+events.String(), secret) {
						t.Errorf("the case does not have %q", secret)
					}
				}
			})
		}
	}
}

// Strict plans wait on disk. They must publish the same files, with the data
// that saved plans leave out.
func TestHeldPlansPublishTheSameOutput(t *testing.T) {
	quietLog(t)
	t.Setenv("TMPDIR", t.TempDir())
	var want map[string]string
	for _, strict := range []bool{false, true} {
		run, dir := &importRun{ctx: t.Context(), strict: strict}, t.TempDir()
		for _, region := range []string{"one", "two"} {
			if err := importSample(t, run, dir, region, map[string]*outcomeService{"disks": disks("a", "b"), "empty": disks()}); err != nil {
				t.Fatal(err)
			}
		}
		if strict && runtime.GOOS != "windows" {
			if entries, err := os.ReadDir(os.Getenv("TMPDIR")); err != nil || len(entries) != 0 {
				t.Errorf("the held plan has a name: %v, %v", entries, err)
			}
		}
		if err := run.end(run.publishPending()); err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		if err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && !entry.IsDir() && !strings.Contains(path, ".lock") {
				name, _ := filepath.Rel(dir, path)
				got[name] = strings.ReplaceAll(string(savedFile(t, path)), dir, "")
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if want == nil {
			want = got
			state := got[filepath.Join("sample", "disks", "one", "terraform.tfstate")]
			if !strings.Contains(state, base64.StdEncoding.EncodeToString([]byte("provider-private"))) {
				t.Fatalf("the fixture has no private data: %s", state)
			}
			continue
		}
		for name := range want {
			if strings.HasSuffix(name, ".tf") || strings.HasSuffix(name, ".tfstate") {
				if got[name] != want[name] {
					t.Errorf("%s differs:\n%s\n%s", name, got[name], want[name])
				}
			}
		}
		if len(got) != len(want) {
			t.Errorf("wrote %d files, want %d", len(got), len(want))
		}
	}
}

// No exit path can leave a held plan behind.
func TestHeldPlansVanishWithTheProcess(t *testing.T) {
	if os.Getenv("TERRAFORMER_HOLD") != "" {
		held := &heldPlans{}
		if _, err := held.store(map[string][]terraformutils.Resource{"disks": {replayResource("1", "one", "sample_disk")}}); err != nil {
			t.Fatal(err)
		}
		fmt.Println("held")
		time.Sleep(time.Minute)
		return
	}
	signals := []os.Signal{os.Kill}
	if runtime.GOOS != "windows" {
		signals = append(signals, os.Interrupt, syscall.SIGTERM)
	}
	for _, signal := range signals {
		dir := t.TempDir()
		child := exec.Command(os.Args[0], "-test.run=^TestHeldPlansVanishWithTheProcess$", "-test.v") // #nosec G204 G702 -- this test binary
		child.Env = append(os.Environ(), "TERRAFORMER_HOLD=1", "TMPDIR="+dir, "TMP="+dir, "TEMP="+dir)
		out, err := child.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		ready := false
		for lines := bufio.NewScanner(out); !ready && lines.Scan(); {
			ready = lines.Text() == "held"
		}
		err = child.Process.Signal(signal)
		_ = child.Wait()
		if entries, readErr := os.ReadDir(dir); !ready || err != nil || readErr != nil || len(entries) != 0 {
			t.Errorf("%v: ready %v, left %v, %v, %v", signal, ready, entries, err, readErr)
		}
	}
}

// A strict command must not collect the resources of every scope in memory.
func TestStrictMemoryDoesNotGrowWithScopes(t *testing.T) {
	quietLog(t)
	run, dir := &importRun{ctx: t.Context(), strict: true}, t.TempDir()
	live := func() uint64 {
		var m runtime.MemStats
		runtime.GC()
		runtime.GC()
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	padding := strings.Repeat("x", 4096)
	big := func() *outcomeService {
		return &outcomeService{discover: func(s *terraformutils.Service) error {
			names := make([]string, 500)
			for i := range names {
				names[i] = fmt.Sprint(i, padding)
			}
			addDisks(s, names...)
			return nil
		}}
	}
	if err := importSample(t, run, dir, "warm-up", map[string]*outcomeService{"disks": disks("a")}); err != nil {
		t.Fatal(err)
	}
	before := live()
	for i := range 8 {
		if err := importSample(t, run, dir, fmt.Sprint("region", i), map[string]*outcomeService{"disks": big()}); err != nil {
			t.Fatal(err)
		}
	}
	// One region holds at least 6 MiB of names, IDs and values.
	if after := live(); after > before+6<<20 {
		t.Errorf("live memory grew from %d to %d bytes", before, after)
	}
	if err := run.held.close(); err != nil {
		t.Fatal(err)
	}
}

// The default report keeps its format, and a refusal is not worth its exit
// code if automation cannot read the reason.
func TestReportFormats(t *testing.T) {
	quietLog(t)
	run, dir := &importRun{ctx: t.Context()}, t.TempDir()
	run.path = filepath.Join(dir, "events.json")
	run.format = reportEvents
	secret := &outcomeService{discover: func(s *terraformutils.Service) error {
		addDisks(s, "a")
		return s.SkipResource(importreport.ReasonCredential, "sample_disk", "b", "it has a secret")
	}}
	if err := run.end(importSample(t, run, t.TempDir(), "one", map[string]*outcomeService{"disks": secret})); err != nil {
		t.Fatal(err)
	}
	var events map[string]json.RawMessage
	if err := json.Unmarshal(savedFile(t, run.path), &events); err != nil {
		t.Fatal(err)
	}
	summary := run.report.Summary()
	if len(events) != 4 || summary.ResourcesSkipped+summary.ServicesSkipped != 0 || summary.ResourcesImport != 1 {
		t.Errorf("the default report changed: %d keys, %+v", len(events), summary)
	}

	refused := &importRun{ctx: t.Context(), strict: true, path: run.path, format: reportOutcome}
	err := importSample(t, refused, t.TempDir(), "one", map[string]*outcomeService{"disks": {discover: secret.discover}})
	if err != nil {
		t.Fatal(err)
	}
	err = refused.end(refused.publishPending())
	if code, _ := ExitStatus(err); code != 1 || !errors.Is(err, os.ErrExist) || !strings.Contains(err.Error(), "strict import refused") {
		t.Errorf("exit %d: %v", code, err)
	}
}

func TestOutcomeFlags(t *testing.T) {
	dir := t.TempDir()
	report := filepath.Join(dir, "outcome.json")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"import", "plan", "missing.json", "--strict"}, "--strict checks discovery"},
		{[]string{"import", "plan", "missing.json", "--report-format=outcome"}, "needs --report"},
		{[]string{"import", "plan", "missing.json", "--strict-accept=credential"}, "needs --strict"},
		{[]string{"import", "plan", "missing.json", "--strict", "--strict-accept=credential,permission"}, "takes only credential, not-ready, operator-input, unsupported"},
		{[]string{"import", "plan", "missing.json", "--report-format=short", "--report=" + report}, "events or outcome"},
		{[]string{"import", "plan", filepath.Join(dir, "canary.json"), "--report-format=outcome", "--report=" + report}, "canary.json"},
	} {
		run := &importRun{}
		root := newCmdRoot(run)
		root.SetArgs(tc.args)
		err := run.end(root.Execute())
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: got %v", tc.args, err)
		}
	}
	data := string(savedFile(t, report))
	for _, problem := range schematest.Read(t, "../docs/schemas/import-outcome-v1.schema.json").Validate(data) {
		t.Errorf("the outcome does not match its schema: %s", problem)
	}
	if strings.Contains(data, "canary") || !strings.Contains(data, `"import-plan"`) || !strings.Contains(data, `"operator-input"`) || !strings.Contains(data, `"saved-plan"`) {
		t.Errorf("got %s", data)
	}
	for _, command := range []string{"import", "plan"} {
		found, _, err := NewCmdRoot().Find([]string{command})
		if err != nil {
			t.Fatal(err)
		}
		for _, provider := range found.Commands() {
			if provider.InheritedFlags().Lookup("strict") == nil || provider.LocalNonPersistentFlags().Lookup("strict") != nil {
				t.Errorf("%s %s hides --strict", command, provider.Name())
			}
		}
	}
}

// Automation that asked for a report must be able to read why nothing started.
func TestReportOfEarlyFailures(t *testing.T) {
	quietLog(t)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	sample := providers[0]
	name := sample.create().GetName()
	valid := []string{"import", sample.key, "--resources=canary", "--filter=canary=canary-id", "--path-pattern=canary/{service}"}
	for _, tc := range []struct {
		name     string
		ctx      context.Context
		args     []string
		err      string
		provider string
		command  string
		reason   importreport.Reason
	}{
		{"missing service", t.Context(), []string{"import", sample.key}, "resources", name, importreport.CommandImport, importreport.ReasonOperatorInput},
		{"cancelled", cancelled, valid, "canceled", name, importreport.CommandImport, importreport.ReasonCancelled},
		{"cancelled plan", cancelled, append([]string{"plan"}, valid[1:]...), "canceled", name, importreport.CommandPlan, importreport.ReasonCancelled},
		{"strict replay", t.Context(), []string{"import", "plan", "canary.json", "--strict"}, "--strict checks", "unrecognized", importreport.CommandReplay, importreport.ReasonOperatorInput},
	} {
		for _, format := range []string{reportOutcome, reportEvents} {
			run := &importRun{}
			root := newCmdRoot(run)
			root.SetErr(io.Discard)
			path := filepath.Join(t.TempDir(), "report.json")
			root.SetArgs(append(slices.Clone(tc.args), "--report="+path, "--report-format="+format))
			if err := run.end(root.ExecuteContext(tc.ctx)); err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s: got %v", tc.name, err)
				continue
			}
			data := savedFile(t, path)
			if format == reportEvents {
				if run.report.Summary().ServicesFailed != 1 || !strings.Contains(string(data), `"status": "failed"`) {
					t.Errorf("%s: got events %s", tc.name, data)
				}
				continue
			}
			s := schematest.Read(t, "../docs/schemas/import-outcome-v1.schema.json")
			for _, problem := range s.Validate(string(data)) {
				t.Errorf("%s: the outcome does not match its schema: %s", tc.name, problem)
			}
			var o importreport.Outcome
			if err := json.Unmarshal(data, &o); err != nil {
				t.Fatal(err)
			}
			if o.Complete || o.Published || o.Command != tc.command || len(o.Scopes) != 1 || o.Scopes[0].Provider != tc.provider ||
				len(o.Scopes[0].Reasons) != 1 || o.Scopes[0].Reasons[0].Code != tc.reason || strings.Contains(string(data), "canary") {
				t.Errorf("%s: got %s", tc.name, data)
			}
		}
	}
	// A list of services and an invalid flag are not imports.
	run := &importRun{}
	root := newCmdRoot(run)
	path := filepath.Join(t.TempDir(), "report.json")
	root.SetArgs([]string{"import", sample.key, "--report=" + path, "--unknown"})
	root.SetErr(io.Discard)
	if err := run.end(root.Execute()); err == nil || run.report != nil {
		t.Errorf("an unparsed command has a report: %v", err)
	}
}

type partialCatalogProvider struct{ outcomeProvider }

func (*partialCatalogProvider) UnreadCatalog() int { return 2 }

func TestUnreadCatalogMakesTheScopeIncomplete(t *testing.T) {
	for _, provider := range []terraformutils.ProviderGenerator{&outcomeProvider{}, &partialCatalogProvider{}} {
		report := importreport.New()
		report.BeginScope("sample", 0, importreport.Output{})
		countUnreadCatalog(report, provider)
		if _, partial := provider.(*partialCatalogProvider); report.ScopeBlocked(0, nil) != partial {
			t.Errorf("%T: blocked %v", provider, report.ScopeBlocked(0, nil))
		}
	}
}

// PAN-OS drops services for the other kind of device.
func TestDroppedServicesStayInTheOutcome(t *testing.T) {
	provider := &outcomeProvider{catalog: map[string]terraformutils.ServiceGenerator{"disks": disks(), "nets": disks()}}
	report := importreport.New()
	report.BeginScope("sample", 0, importreport.Output{})
	recognizeServices(report, provider, []string{"disks"})
	report.ServiceDiscovered("disks", 0, 0)
	countDropped(report, provider, []string{"nets", "canary"})
	o := report.Outcome(importreport.Options{Command: importreport.CommandImport, Strict: true})
	rows := map[string]importreport.ServiceOutcome{}
	for _, service := range o.Scopes[0].Services {
		rows[service.Service] = service
	}
	if o.Complete || len(rows) != 3 || !rows["disks"].Complete {
		t.Fatalf("got %+v", o)
	}
	for _, name := range []string{"nets", "unrecognized"} {
		if row := rows[name]; row.Status != importreport.ServiceNotStarted || len(row.Reasons) != 1 || row.Reasons[0].Code != importreport.ReasonOperatorInput {
			t.Errorf("%s: %+v", name, row)
		}
	}
}

type regionalProvider struct{ outputTestProvider }

func (*regionalProvider) DiscoveryArgs() []string { return []string{"us-east-1", "canary"} }

// Google Cloud gets its final name from --provider-type.
func TestOutcomeNamesThePreparedProvider(t *testing.T) {
	provider := &regionalProvider{outputTestProvider{testProvider{name: "google"}}}
	report := importreport.New()
	ImportOptions{}.beginScope(report, provider)
	provider.name = "google-beta" // Init
	acceptTarget(report, provider)
	if scope := report.Outcome(importreport.Options{Command: importreport.CommandImport}).Scopes[0]; scope.Provider != "google-beta" || scope.Region != "us-east-1" {
		t.Errorf("got %+v", scope)
	}
}

func TestPublicLabels(t *testing.T) {
	for _, tc := range []struct{ pattern, want string }{
		{"{output}/{provider}/canary/{service}/us-east-1", "{output}/{provider}/{folder}/{service}/{folder}"},
		{"/home/canary/{service}/", "/{folder}/{folder}/{service}/"},
		{"canary-{service}", "{folder}"},
	} {
		if got := publicLocation(tc.pattern); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.pattern, got, tc.want)
		}
	}
	for provider, want := range map[string]string{"aws": "us-east-1", "google": "us-east-1", "ibm": "", "tencentcloud": "", "sample": ""} {
		if got := publicRegion(&regionalProvider{outputTestProvider{testProvider{name: provider}}}); got != want {
			t.Errorf("%s: got region %q, want %q", provider, got, want)
		}
	}
	if publicRegion(&outputTestProvider{testProvider{name: "aws"}}) != "" {
		t.Error("printed a region that no provider confirmed")
	}
	r := terraformutils.NewSimpleResource("one", "one", "sample_disk", "sample", nil)
	filters, err := terraformutils.ParseFilters([]string{"disk=one:two", "sample_disk=two", "other=three", "Name=id;Value=four", "Type=disk;Name=size;Value=1"})
	if err != nil {
		t.Fatal(err)
	}
	if got := requestedIDs(filters, "disks", []terraformutils.Resource{r}); got != 4 {
		t.Errorf("requested %d IDs, want 4", got)
	}
	if got := countIDs(filters, nil); got != 5 {
		t.Errorf("the filters name %d IDs, want 5", got)
	}
}

// A StopError ends the command: no other service starts, and the plugin does not
// refresh what the first service found.
func TestStopErrorEndsDiscovery(t *testing.T) {
	quietLog(t)
	for _, strict := range []bool{false, true} {
		third := 0
		services := map[string]*outcomeService{
			"a": disks("broken"), // A refresh would fail.
			"b": {discover: func(*terraformutils.Service) error {
				return &importreport.StopError{Reason: importreport.ReasonRateLimit, Text: "wait for an hour"}
			}},
			"c": {discover: func(*terraformutils.Service) error { third++; return nil }},
		}
		run, dir := &importRun{ctx: t.Context(), strict: strict}, t.TempDir()
		err := importSample(t, run, dir, "one", services)
		if err == nil {
			t.Fatal("the next scope would start")
		}
		o, err := readOutcome(t, run, err)
		want := 1
		if strict {
			want = exitStrict
		}
		if code, _ := ExitStatus(err); code != want {
			t.Errorf("strict=%v: exit %d, want %d: %v", strict, code, want, err)
		}
		if third != 0 || files(t, dir) != 0 || o.Complete || o.Published {
			t.Errorf("strict=%v: started c %d times, %d files, %+v", strict, third, files(t, dir), o)
		}
		if !slices.ContainsFunc(o.Limits, func(l importreport.Limit) bool { return l.Code == "stopped-early" }) {
			t.Errorf("strict=%v: limits %v", strict, o.Limits)
		}
		for _, service := range o.Scopes[0].Services {
			if service.Counts.Failed != 0 {
				t.Errorf("strict=%v: refreshed %+v", strict, service)
			}
			if service.Service == "b" && (service.Status != importreport.ServiceFailed || len(service.Reasons) != 1 || service.Reasons[0].Code != importreport.ReasonRateLimit) {
				t.Errorf("strict=%v: got %+v", strict, service)
			}
		}
	}
}
