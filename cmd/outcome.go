// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/terraformoutput"
	"github.com/spf13/cobra"
)

// exitStrict follows the detailed exit codes of the review commands (2 to 7).
const exitStrict = 8

// strictError means that a strict command refused to publish. Other errors of
// a strict command keep their own exit code.
type strictError struct{ outcome importreport.Outcome }

func (e *strictError) Error() string {
	var text strings.Builder
	text.WriteString("strict import refused: nothing was published")
	row := func(scope importreport.ScopeOutcome, service string, r importreport.ReasonCount) {
		if r.Expected || r.Accepted {
			return
		}
		fmt.Fprintf(&text, "\n  %s", scope.Provider)
		for _, name := range []string{scope.Region, service} {
			if name != "" {
				fmt.Fprintf(&text, " %s", name)
			}
		}
		fmt.Fprintf(&text, ": %s", r.Code)
		if r.Type != "" {
			fmt.Fprintf(&text, ", %s", r.Type)
		}
		if r.Objects != 0 {
			fmt.Fprintf(&text, ", %d objects", r.Objects)
		}
		fmt.Fprintf(&text, ". %s", r.Action)
	}
	for _, scope := range e.outcome.Scopes {
		for _, reason := range scope.Reasons {
			row(scope, "", reason)
		}
		for _, service := range scope.Services {
			for _, reason := range service.Reasons {
				row(scope, service.Service, reason)
			}
		}
	}
	return text.String()
}

// checkStarted refuses a provider command that selected nothing, if the user
// asked for a check or a summary. Without a scope there is neither.
func (run *importRun) checkStarted(cmd *cobra.Command) error {
	if !run.strict && (run.path == "" || run.format != reportOutcome) || run.report != nil && run.report.CurrentScope() >= 0 {
		return nil
	}
	if !importsProvider(cmd) {
		return nil // for example the list of services
	}
	return errors.New("nothing was imported: --resources and --excludes select no service")
}

func importsProvider(cmd *cobra.Command) bool {
	parent := cmd.Parent()
	return parent != nil && (parent.Name() == "import" || parent.Name() == "plan") && cmd.Flags().Lookup("resources") != nil
}

// reportEarly adds a failure that ended an import before its first scope, for
// example because the target could not be reached. Without it, --report would
// write no file, and automation could not tell why.
func (run *importRun) reportEarly(failure error) {
	if run.cmd == nil || run.path == "" || run.report != nil && run.report.CurrentScope() >= 0 {
		return
	}
	event := importreport.ResourceEvent{
		Service: run.cmd.Name(), Status: importreport.StatusFailed, Category: importreport.ClassifyError(failure),
		Error: failure.Error(), Reason: importreport.ReasonFor(failure, importreport.ReasonOperatorInput),
	}
	options := ImportOptions{run: run}
	flags := run.cmd.Flags()
	switch {
	case importsProvider(run.cmd):
		i := slices.IndexFunc(providers, func(p providerDescriptor) bool { return p.key == run.cmd.Name() })
		if i < 0 {
			return
		}
		options.Plan = run.cmd.Parent().Name() == "plan"
		options.PathPattern = flags.Lookup("path-pattern").Value.String()
		options.State = flags.Lookup("state").Value.String()
		if filters, err := flags.GetStringSlice("filter"); err == nil {
			options.Filter = filters
		}
		provider := providers[i].create()
		event.Service = provider.GetName()
		options.beginScope(options.startReport(), provider)
	case run.cmd.Name() == "plan" && run.cmd.Parent().Name() == "import" && !run.cmd.HasSubCommands():
		event.Error = "plan replay failed" // the plan can contain credentials
		run.command = importreport.CommandReplay
		options.startReport().BeginScope("", 0, importreport.Output{
			Kind: "configuration", State: "local", Location: publicLocation(DefaultPathPattern),
		})
	default:
		return
	}
	run.report.FailScope(run.report.CurrentScope(), event)
	if run.ctx != nil && run.ctx.Err() != nil {
		run.report.ScopeCancelled()
	}
}

// publishPending ends a strict command. It publishes nothing if a scope lacks
// something that is neither expected nor accepted.
func (run *importRun) publishPending() error {
	if !run.strict || run.report == nil {
		return nil
	}
	if ctx := run.ctx; ctx != nil && ctx.Err() != nil {
		run.report.ScopeCancelled()
		return ctx.Err()
	}
	outcome := run.report.Outcome(run.outcome())
	if outcome.Blocked() {
		return &strictError{outcome}
	}
	pending := run.pending
	run.pending = nil
	// Check every scope before the first one replaces files.
	var refused []error
	for _, scope := range pending {
		refused = append(refused, scope.check())
	}
	if err := errors.Join(refused...); err != nil {
		if ctx := run.ctx; ctx != nil && ctx.Err() != nil {
			run.report.ScopeCancelled()
		}
		return fmt.Errorf("nothing was published: %w", err)
	}
	if warning := terraformoutput.SpaceWarning(run.needs); warning != "" {
		log.Println(warning)
	}
	for i, scope := range pending {
		pending[i] = pendingScope{} // free the resources of the scope
		if err := scope.publish(); err != nil {
			if ctx := run.ctx; ctx != nil && ctx.Err() != nil {
				run.report.ScopeCancelled()
			}
			return err
		}
	}
	return nil
}

func acceptable() []string {
	var codes []string
	for _, reason := range importreport.Reasons() {
		if reason.Acceptable() {
			codes = append(codes, string(reason))
		}
	}
	return codes
}

func (run *importRun) outcome() importreport.Options {
	o := importreport.Options{Command: run.command, Strict: run.strict}
	for _, code := range run.accept {
		o.Accept = append(o.Accept, importreport.Reason(code))
	}
	return o
}

// addNotFound names the missing IDs of a strict command in its private report.
// Without --strict, the report keeps its format and the command its result.
func (run *importRun) addNotFound() {
	for _, q := range run.report.NotFound() {
		run.report.Add(importreport.ResourceEvent{
			Service: q.Type, ResourceType: q.FullType, ResourceID: q.ID, Status: importreport.StatusFailed,
			Category: "not_found", Error: "no object matches this ID filter", Reason: importreport.ReasonNotFound,
		})
	}
}

// withFullTypes completes the short types of filters that the provider has.
func withFullTypes(requests []importreport.Request, provider string, wrapper *providerwrapper.ProviderWrapper) []importreport.Request {
	if len(requests) == 0 || wrapper == nil {
		return requests
	}
	known := wrapper.GetSchema().ResourceTypes
	for i := range requests {
		short := requests[i].Type
		for _, name := range []string{short, strings.TrimSuffix(provider, "-beta") + "_" + short} {
			if _, ok := known[name]; ok && short != "" {
				requests[i].FullType = name
			}
		}
	}
	return requests
}

// explainPostProcessing collects why a provider dropped resources after all of
// its services were done.
func explainPostProcessing(report *importreport.Report, provider any) {
	if reporter, ok := provider.(interface {
		DroppedDuplicates() map[string][]importreport.Skip
	}); ok {
		for service, skips := range reporter.DroppedDuplicates() {
			for _, skip := range skips {
				report.ServiceSkips(service).Add(skip)
			}
		}
	}
	if reporter, ok := provider.(interface {
		DroppedByFilters() map[string]map[string]int
	}); ok {
		for service, types := range reporter.DroppedByFilters() {
			for typ, n := range types {
				report.ServiceSkips(service).Filtered(typ, n)
			}
		}
	}
}

// claimOutputs refuses a scope that would write to a folder of an earlier one.
// Both folders can still be empty, so their own checks do not see it.
func (run *importRun) claimOutputs(paths []string) error {
	if run.outputs == nil {
		run.outputs = make(map[string]bool)
	}
	for _, path := range paths {
		output, err := terraformoutput.ResolveDestination(path)
		if err != nil {
			return err
		}
		if run.outputs[output] {
			return fmt.Errorf("two regions, projects or accounts would write to %s; use a --path-pattern that separates them", path)
		}
		run.outputs[output] = true
	}
	return nil
}

// hold moves the resources of a scope to disk until every scope is checked.
func (run *importRun) hold(plan *ImportPlan, provider terraformutils.ProviderGenerator, report *importreport.Report, scope int) error {
	need := terraformoutput.Need{Folders: map[string]terraformoutput.Folder{}}
	paths := []string{plan.planFolder(provider)}
	if !plan.Options.Plan {
		paths = paths[:0]
		for _, generation := range plan.destinations(provider) {
			paths = append(paths, generation.Path)
		}
	}
	for _, path := range paths {
		need.Folders[path] = terraformoutput.Folder{}
		if earlier := plan.Options.earlier; earlier != nil {
			need.Folders[path] = earlier.folders[path]
		}
	}
	if err := run.claimOutputs(paths); err != nil {
		return plan.publicationFailed(report, scope, err)
	}
	part, err := run.held.store(plan.ImportedResource)
	if err != nil {
		return plan.publicationFailed(report, scope, fmt.Errorf("cannot hold the import on disk; check the free space or set TMPDIR: %w", err))
	}
	need.Size = part.length
	run.needs = append(run.needs, need)
	plan.ImportedResource = nil
	if last := provider.GetService(); last != nil {
		last.SetResources(nil) // the provider keeps its last service
	}
	// Each step loads the resources again, so that only one scope is in memory.
	with := func(step func() error) func() error {
		return func() (err error) {
			if plan.ImportedResource, err = run.held.load(part); err != nil {
				return plan.publicationFailed(report, scope, fmt.Errorf("cannot read the held import: %w", err))
			}
			defer func() { plan.ImportedResource = nil }()
			return step()
		}
	}
	run.pending = append(run.pending, pendingScope{
		check: with(func() error {
			if err := plan.preflight(provider); err != nil {
				return plan.publicationFailed(report, scope, err)
			}
			return nil
		}),
		publish: with(func() error { return plan.publish(provider, report, scope) }),
	})
	return nil
}

func (options ImportOptions) beginScope(report *importreport.Report, provider terraformutils.ProviderGenerator) {
	output := importreport.Output{Kind: "configuration", State: "local", Location: publicLocation(options.PathPattern)}
	command := importreport.CommandImport
	if options.Plan {
		command = importreport.CommandPlan
		output.Kind = "plan"
		output.Location = strings.TrimSuffix(strings.ReplaceAll(output.Location, "{service}", "terraformer"), "/") + "/plan.json"
	}
	if options.State == "bucket" {
		output.State = "bucket"
	}
	if options.run != nil {
		options.run.command = command
	}
	filters, err := parseFilters(provider, options.Filter)
	if err != nil {
		filters = nil // the import reports them
	}
	report.BeginScope(provider.GetName(), countIDs(filters, nil), output)
	options.nameScope(report, provider.GetName())
}

// publicLocation keeps only the placeholders of a path pattern. Other folders
// can be project names or part of a home directory.
func publicLocation(pattern string) string {
	parts := strings.Split(pattern, "/")
	for i, part := range parts {
		switch part {
		case "", "{output}", "{provider}", "{service}":
		default:
			parts[i] = "{folder}"
		}
	}
	return strings.Join(parts, "/")
}

// acceptTarget completes the scope of a prepared provider. Its options can
// change its name, for example to google-beta.
func acceptTarget(report *importreport.Report, provider terraformutils.ProviderGenerator) {
	report.AcceptTarget(provider.GetName(), publicRegion(provider))
}

// publicRegion returns the region that a prepared provider reads. AWS and
// Google Cloud answered a request for it. Other providers do not check theirs,
// so it could be any text.
func publicRegion(provider terraformutils.ProviderGenerator) string {
	switch provider.GetName() {
	case "aws", "google", "google-beta":
		if scoped, ok := provider.(interface{ DiscoveryArgs() []string }); ok {
			if args := scoped.DiscoveryArgs(); len(args) != 0 {
				return args[0]
			}
		}
	}
	return ""
}

// parseFilters uses the syntax of the provider, if it has its own.
func parseFilters(provider terraformutils.ProviderGenerator, raw []string) ([]terraformutils.ResourceFilter, error) {
	if parser, ok := provider.(interface {
		ParseFilters([]string) ([]terraformutils.ResourceFilter, error)
	}); ok {
		return parser.ParseFilters(raw)
	}
	return terraformutils.ParseFilters(raw)
}

// countIDs counts the distinct IDs that filters name. It leaves out filters
// that keep refuses.
func countIDs(filters []terraformutils.ResourceFilter, keep func(*terraformutils.ResourceFilter) bool) int {
	ids := make(map[[2]string]bool)
	for i := range filters {
		filter := &filters[i]
		if filter.FieldPath != "id" || keep != nil && !keep(filter) {
			continue
		}
		for _, id := range filter.AcceptableValues {
			ids[[2]string{filter.ServiceName, id}] = true
		}
	}
	return len(ids)
}

// requestedIDs counts the IDs that filters name for one service. A filter can
// name the service or a type that it found.
func requestedIDs(filters []terraformutils.ResourceFilter, service string, resources []terraformutils.Resource) int {
	if len(filters) == 0 {
		return 0
	}
	names := []string{service}
	for i := range resources {
		typ := resources[i].InstanceInfo.Type
		if _, short, _ := strings.Cut(typ, "_"); !slices.Contains(names, typ) {
			names = append(names, typ, short)
		}
	}
	return countIDs(filters, func(filter *terraformutils.ResourceFilter) bool {
		return filter.ServiceName == "" || slices.Contains(names, filter.ServiceName)
	})
}

// countUnreadCatalog reports that "*" could not select every service.
func countUnreadCatalog(report *importreport.Report, provider terraformutils.ProviderGenerator) {
	if catalog, ok := provider.(interface{ UnreadCatalog() int }); ok {
		report.CountScope(importreport.Skip{Reason: importreport.ReasonIncompleteDiscovery, Lists: catalog.UnreadCatalog()})
	}
}

// countDropped keeps requested services in the outcome that the provider does
// not start, because the connected target is of another kind.
func countDropped(report *importreport.Report, provider terraformutils.ProviderGenerator, names []string) {
	recognizeServices(report, provider, names)
	for _, name := range names {
		report.ServiceSkips(name).Add(importreport.Skip{Reason: importreport.ReasonOperatorInput, Lists: 1})
	}
}

// recognizeServices lets the outcome print the names of a static catalog.
func recognizeServices(report *importreport.Report, provider terraformutils.ProviderGenerator, selected []string) {
	var catalog map[string]terraformutils.ServiceGenerator
	if _, dynamic := provider.(interface{ SupportedServiceNames() ([]string, error) }); !dynamic {
		catalog = provider.GetSupportedService()
	}
	for _, name := range selected {
		if name == "*" {
			continue
		}
		report.RequestService(name)
		if _, ok := catalog[name]; ok {
			report.RecognizeService(name)
		}
	}
}
