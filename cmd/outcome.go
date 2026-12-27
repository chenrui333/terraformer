// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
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
		if r.Expected {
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

// publishPending ends a strict command. It publishes every scope, or nothing
// if one of them is incomplete.
func (run *importRun) publishPending() error {
	if !run.strict || run.report == nil {
		return nil
	}
	if ctx := run.ctx; ctx != nil && ctx.Err() != nil {
		run.report.ScopeCancelled()
		return ctx.Err()
	}
	outcome := run.report.Outcome(run.command, true)
	if !outcome.Complete {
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
	report.BeginScope(provider.GetName(), countIDs(options.Filter, nil), output)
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

// countIDs counts the distinct IDs that filters name. It leaves out filters
// that keep refuses.
func countIDs(raw []string, keep func(*terraformutils.ResourceFilter) bool) int {
	filters, err := terraformutils.ParseFilters(raw)
	if err != nil {
		return 0 // a provider with its own syntax reads them
	}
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
func requestedIDs(raw []string, service string, resources []terraformutils.Resource) int {
	if len(raw) == 0 {
		return 0
	}
	names := []string{service}
	for i := range resources {
		typ := resources[i].InstanceInfo.Type
		if _, short, _ := strings.Cut(typ, "_"); !slices.Contains(names, typ) {
			names = append(names, typ, short)
		}
	}
	return countIDs(raw, func(filter *terraformutils.ResourceFilter) bool {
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
