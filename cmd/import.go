// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/terraformerstring"
	"github.com/chenrui333/terraformer/terraformutils/terraformoutput"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type ImportOptions struct {
	run           *importRun
	dropped       []string // requested services that the connected target does not have
	earlier       *earlierOutput
	Resources     []string
	Excludes      []string
	PathPattern   string
	PathOutput    string
	State         string
	Bucket        string
	Profile       string
	Verbose       bool
	Zone          string
	Regions       []string
	Projects      []string
	ResourceGroup string
	Connect       bool
	Compact       bool
	Filter        []string
	Plan          bool `json:"-"`
	Output        string
	NoSort        bool
	RetryCount    int
	RetrySleepMs  int
}

type importResourcesPostProcessor interface {
	PostProcessImportResources(map[string][]terraformutils.Resource) map[string][]terraformutils.Resource
}

// A partial build must reject incompatible selectors before wildcard expansion,
// exclusion or splitting the request into independently published scopes.
type serviceSelectionValidator interface {
	ValidateServiceSelection(string) error
}

func (options *ImportOptions) validateServiceSelection(provider terraformutils.ProviderGenerator, inventory map[string][]terraformutils.Resource) error {
	validator, ok := provider.(serviceSelectionValidator)
	if !ok {
		return nil
	}
	for _, names := range [][]string{options.Resources, options.Excludes} {
		for _, name := range names {
			if err := validator.ValidateServiceSelection(name); err != nil {
				return err
			}
		}
	}
	for name := range inventory {
		if err := validator.ValidateServiceSelection(name); err != nil {
			return err
		}
	}
	return nil
}

type importValidator interface {
	ValidateImport(resources []string) error
}

type importPlanValidator interface {
	ValidateImportPlan(map[string][]terraformutils.Resource) error
}

type contextResourceInitializer interface {
	InitResourcesContext(context.Context) error
}

type importProviderConfigurer interface {
	ConfigureImportProvider(*providerwrapper.ProviderWrapper) error
}

type importFilterValidator interface {
	ValidateFilters(filters []string, resources []string) error
}

const DefaultPathPattern = "{output}/{provider}/{service}/"
const DefaultPathOutput = "generated"
const DefaultState = "local"

const planFile = "plan.json"

// An importRun spans the scopes of one command, never saved plan data.
type importRun struct {
	ctx context.Context
	// cmd is the command to run, once its flags are valid.
	cmd    *cobra.Command
	report *importreport.Report
	path   string
	// format is the encoding of the report file.
	format  string
	command string
	strict  bool
	accept  []string
	// A strict command publishes nothing until every scope is complete, or
	// lacks only what the user accepts. Until then it holds the plans on disk.
	pending []pendingScope
	held    heldPlans
	outputs map[string]bool // folders of the pending scopes
	needs   []terraformoutput.Need
	folders map[int]string // path pattern with real names, by scope
}

// pendingScope is a scope that a strict command can publish.
type pendingScope struct{ check, publish func() error }

const (
	reportEvents  = "events"
	reportOutcome = "outcome"
)

func (run *importRun) finish() error {
	if run.report == nil {
		return nil
	}
	if run.strict && run.format != reportOutcome {
		run.addNotFound()
	}
	if run.report.EventCount() > 0 {
		run.report.Print()
	}
	if run.path == "" {
		return nil
	}
	if run.format == reportOutcome {
		return run.report.Outcome(run.outcome()).WriteFile(run.path)
	}
	return run.report.WriteJSONFile(run.path)
}

// outcomeFlags are persistent, so every provider command accepts them.
func (run *importRun) outcomeFlags(cmd *cobra.Command) {
	cmd.PersistentFlags().BoolVar(&run.strict, "strict", false, "publish nothing and exit 8 if the import is incomplete, except for skips that --strict-accept accepts")
	cmd.PersistentFlags().StringSliceVar(&run.accept, "strict-accept", nil, "reasons of known skips that --strict accepts; the import stays incomplete: "+strings.Join(acceptable(), ", "))
	cmd.PersistentFlags().StringVar(&run.format, "report-format", reportEvents, "content of the --report file: events (names resources) or outcome (counts and reason codes only)")
}

func (run *importRun) checkOutcomeFlags(cmd *cobra.Command) error {
	if len(run.accept) != 0 && !run.strict {
		return errors.New("--strict-accept needs --strict")
	}
	for _, code := range run.accept {
		if !slices.Contains(acceptable(), code) {
			return fmt.Errorf("--strict-accept takes only %s", strings.Join(acceptable(), ", "))
		}
	}
	if flag := cmd.Flags().Lookup("report-format"); flag != nil && flag.Changed {
		if run.format != reportEvents && run.format != reportOutcome {
			return errors.New("--report-format must be events or outcome")
		}
		if run.path == "" {
			return errors.New("--report-format needs --report")
		}
	}
	return nil
}

func newImportCmd(run *importRun) *cobra.Command {
	options := ImportOptions{run: run}
	cmd := &cobra.Command{
		Use:           "import",
		Short:         "Import current state to Terraform configuration",
		Long:          "Import current state to Terraform configuration",
		SilenceUsage:  true,
		SilenceErrors: false,
	}

	run.outcomeFlags(cmd)
	cmd.AddCommand(newCmdPlanImporter(options))
	for _, subcommand := range providerImporterSubcommands() {
		providerCommand := subcommand(options)
		_ = providerCommand.MarkPersistentFlagRequired("resources")
		cmd.AddCommand(providerCommand)
	}
	return cmd
}

func (options ImportOptions) context() context.Context {
	if options.run != nil && options.run.ctx != nil {
		return options.run.ctx
	}
	return context.Background()
}

func (options ImportOptions) startReport() *importreport.Report {
	if options.run == nil {
		return importreport.New()
	}
	if options.run.report == nil {
		options.run.report = importreport.New()
	}
	return options.run.report
}

func Import(provider terraformutils.ProviderGenerator, options ImportOptions, args []string) error {
	if err := options.validateServiceSelection(provider, nil); err != nil {
		return err
	}
	processReport := options.startReport()
	ctx := options.context()
	if err := ctx.Err(); err != nil {
		return err
	}
	options.beginScope(processReport, provider)
	defer func() {
		if ctx.Err() != nil {
			processReport.ScopeCancelled()
		}
	}()
	// Separate argument tuples unambiguously without retaining raw credentials
	// as map keys for the lifetime of a multi-scope command.
	encoded, _ := json.Marshal(args)
	sessionKey := provider.GetName() + ":" + fmt.Sprintf("%x", sha256.Sum256(encoded))
	if err := validateImportFilters(provider, options.Filter, options.Resources, options.Excludes); err != nil {
		processReport.FailScope(processReport.CurrentScope(), importreport.ResourceEvent{
			Service:  provider.GetName(),
			Status:   importreport.StatusFailed,
			Category: importreport.ClassifyError(err),
			Error:    err.Error(),
			Reason:   importreport.ReasonFor(err, importreport.ReasonOperatorInput),
		})
		return err
	}

	countDropped(processReport, provider, options.dropped)
	wildcard := slices.Contains(options.Resources, "*")
	providerWrapper, options, err := initOptionsAndWrapper(provider, options, args)
	err = limited(provider, err)
	recognizeServices(processReport, provider, options.Resources)
	if err == nil {
		acceptTarget(processReport, provider)
		if wildcard {
			countUnreadCatalog(processReport, provider)
		}
	}
	if err != nil {
		cat := importreport.ClassifyError(err)
		if cat == importreport.CategoryAuth {
			processReport.SetAuthFailed(sessionKey)
		}
		processReport.FailScope(processReport.CurrentScope(), importreport.ResourceEvent{
			Service:  provider.GetName(),
			Status:   importreport.StatusFailed,
			Category: cat,
			Error:    err.Error(),
			Reason:   importreport.ReasonFor(err, importreport.ReasonOperatorInput),
		})
		if _, stop := errors.AsType[*importreport.StopError](err); stop {
			return options.endDiscovery(processReport, err)
		}
		return err
	}
	defer providerWrapper.Kill()
	return importScope(provider, options, args, sessionKey, providerWrapper, processReport)
}

// importScope discovers, refreshes and publishes one initialized target.
func importScope(provider terraformutils.ProviderGenerator, options ImportOptions, args []string, sessionKey string, providerWrapper *providerwrapper.ProviderWrapper, processReport *importreport.Report) error {
	ctx := options.context()
	providerMapping := terraformutils.NewProvidersMapping(provider)
	eventStart := processReport.EventCount()

	options.nameScope(processReport, provider.GetName())
	if err := options.inspectOutput(provider); err != nil {
		if options.run != nil && options.run.strict {
			err = fmt.Errorf("nothing was published: %w", err)
		}
		return failPublication(processReport, processReport.CurrentScope(), provider.GetName(), err)
	}
	stopped := initAllServicesResources(providerMapping, options, sessionKey, providerWrapper, processReport)
	if err := ctx.Err(); err != nil {
		return err
	}
	if stopped != nil {
		return options.endDiscovery(processReport, stopped)
	}

	err := refreshScope(ctx, providerMapping, providerWrapper, processReport, sessionKey)
	if err != nil {
		return err
	}

	providerMapping.Convert(ctx, providerWrapper, processReport, eventStart)

	return importFromPlan(providerMapping, options, args, processReport, eventStart)
}

func refreshScope(ctx context.Context, mapping *terraformutils.ProvidersMapping, wrapper *providerwrapper.ProviderWrapper, report *importreport.Report, sessionKey string) error {
	batch, finish := wrapper.ForRefresh(ctx)
	defer finish()
	if err := terraformutils.RefreshResourcesByProvider(mapping, batch, report, sessionKey); err != nil {
		return err
	}
	return ctx.Err()
}

func validateImportFilters(provider terraformutils.ProviderGenerator, filters, resources, excludes []string) error {
	parsed, err := parseFilters(provider, filters)
	if err == nil {
		if err := terraformutils.CheckFilters(provider.GetName(), parsed, nil); err != nil {
			return err
		}
	}
	if validator, ok := provider.(importFilterValidator); ok {
		selected, err := filterValidationResources(provider, resources, excludes)
		if err != nil {
			return err
		}
		return validator.ValidateFilters(filters, selected)
	}
	return err
}

func filterValidationResources(provider terraformutils.ProviderGenerator, resources, excludes []string) ([]string, error) {
	selected := append([]string(nil), resources...)
	if terraformerstring.ContainsString(selected, "*") {
		var err error
		selected, err = discoverServices(provider)
		if err != nil {
			return nil, err
		}
	}
	if len(excludes) == 0 {
		return selected, nil
	}

	excluded := make(map[string]struct{}, len(excludes))
	for _, resource := range excludes {
		excluded[resource] = struct{}{}
	}
	effective := make([]string, 0, len(selected))
	for _, resource := range selected {
		if _, ok := excluded[resource]; !ok {
			effective = append(effective, resource)
		}
	}
	return effective, nil
}

func initOptionsAndWrapper(provider terraformutils.ProviderGenerator, options ImportOptions, args []string) (*providerwrapper.ProviderWrapper, ImportOptions, error) {
	target := ImportPlan{Provider: provider.GetName(), Args: args}
	if _, err := target.withPublicTarget(target.Provider); err != nil {
		return nil, options, err
	}
	if provider, ok := provider.(interface{ UseContext(context.Context) }); ok {
		provider.UseContext(options.context())
	}
	err := provider.Init(args)
	if err != nil {
		return nil, options, err
	}
	if terraformerstring.ContainsString(options.Resources, "*") {
		log.Println("Attempting an import of ALL resources in " + provider.GetName())
		options.Resources, err = discoverServices(provider)
		if err != nil {
			return nil, options, err
		}
	}

	if len(options.Excludes) > 0 {
		localSlice := []string{}
		for _, r := range options.Resources {
			remove := false
			for _, e := range options.Excludes {
				if r == e {
					remove = true
					log.Println("Excluding resource " + e)
				}
			}
			if !remove {
				localSlice = append(localSlice, r)
			}
		}
		options.Resources = localSlice
	}
	if err := validateImport(provider, options.Resources); err != nil {
		return nil, options, err
	}

	if scoped, ok := provider.(interface {
		PrepareImport(context.Context, []string) error
	}); ok {
		if err := scoped.PrepareImport(options.context(), options.Resources); err != nil {
			return nil, options, err
		}
	}
	var env []string
	if scoped, ok := provider.(interface{ ImportEnvironment() []string }); ok {
		env = scoped.ImportEnvironment()
	}
	providerWrapper, err := providerwrapper.NewProviderWrapperWithEnv(provider.GetName(), provider.GetConfig(), options.Verbose, env, map[string]int{"retryCount": options.RetryCount, "retrySleepMs": options.RetrySleepMs})
	if err != nil {
		return nil, options, importreport.WithReason(importreport.ReasonFor(err, importreport.ReasonProviderError), err)
	}

	return providerWrapper, options, nil
}

func validateImport(provider terraformutils.ProviderGenerator, resources []string) error {
	if validator, ok := provider.(importValidator); ok {
		return validator.ValidateImport(resources)
	}
	return nil
}

func initAllServicesResources(providersMapping *terraformutils.ProvidersMapping, options ImportOptions, sessionKey string, providerWrapper *providerwrapper.ProviderWrapper, report *importreport.Report) error {
	provider := providersMapping.GetBaseProvider()
	seen := make(map[string]bool, len(options.Resources))
	for _, service := range options.Resources {
		if err := options.context().Err(); err != nil {
			return err
		}
		if seen[service] {
			continue
		}
		seen[service] = true
		if report.IsAuthFailed(sessionKey) {
			report.Add(importreport.ResourceEvent{
				Service:  service,
				Status:   importreport.StatusSkipped,
				Category: importreport.CategoryAuth,
				Error:    "skipped due to prior auth failure",
				Reason:   importreport.ReasonAuthentication,
			})
			continue
		}

		// InitService is the provider's factory. Capture its newly selected
		// generator before selecting the next service on this scope.
		check, err := initServiceResources(service, provider, options, providerWrapper, report)
		if options.context().Err() != nil && errors.Is(err, context.Canceled) {
			// The next services never started, but this one did.
			report.Add(importreport.ResourceEvent{
				Service:  service,
				Status:   importreport.StatusFailed,
				Category: importreport.CategoryUnknown,
				Error:    "discovery was interrupted",
				Reason:   importreport.ReasonCancelled,
			})
			return options.context().Err()
		}
		if err != nil {
			cat := importreport.ClassifyError(err)
			if cat == importreport.CategoryAuth {
				report.SetAuthFailed(sessionKey)
			}
			report.Add(importreport.ResourceEvent{
				Service:  service,
				Status:   importreport.StatusFailed,
				Category: cat,
				Error:    err.Error(),
				Reason:   importreport.ReasonFor(err, importreport.ReasonIncompleteDiscovery),
			})
			if _, stop := errors.AsType[*importreport.StopError](err); stop {
				return err
			}
		} else {
			providersMapping.AddService(service, provider.GetService())
			providersMapping.CheckFilters(service, check)
			report.Add(importreport.ResourceEvent{
				Service: service,
				Status:  importreport.StatusSuccess,
			})
		}
	}
	return nil
}

// endDiscovery ends the command without a refresh of what it already found:
// the provider plugin would meet the same limit. The failure is in the report.
func (options ImportOptions) endDiscovery(report *importreport.Report, err error) error {
	if run := options.run; run != nil && run.strict {
		report.SetStopped()
		return run.publishPending() // It refuses, with the exit code of --strict.
	}
	return err
}

// limited marks an error as throttling if the provider can tell. Many SDKs have
// their own error for it.
func limited(provider terraformutils.ProviderGenerator, err error) error {
	if p, ok := provider.(interface{ Throttled(error) bool }); ok && err != nil && p.Throttled(err) {
		return importreport.WithReason(importreport.ReasonRateLimit, err)
	}
	return err
}

func importFromPlan(providerMapping *terraformutils.ProvidersMapping, options ImportOptions, args []string, report *importreport.Report, eventStart int) error {
	if err := options.context().Err(); err != nil {
		return err
	}
	scope := report.CurrentScope()
	strict := options.run != nil && options.run.strict
	if strict && report.ScopeBlocked(scope, options.run.outcome().Accept) {
		return nil // publishPending refuses the command after the last scope.
	}
	// Services in one invocation may reference each other's state. A failed
	// service must not leave the rest pointing at a stale or missing generation.
	if report.HasIncompleteSince(eventStart) {
		return fmt.Errorf("incomplete %s import; refusing to publish output", providerMapping.GetBaseProvider().GetName())
	}

	resourcesByService := providerMapping.GetResourcesByService()
	if provider, ok := providerMapping.GetBaseProvider().(importResourcesPostProcessor); ok {
		losses := providerMapping.CheckLosses(report)
		if err := terraformutils.CatchPanic(func() error {
			resourcesByService = provider.PostProcessImportResources(resourcesByService)
			return nil
		}); err != nil {
			err = fmt.Errorf("post-process hook: %w", err)
			report.FailScope(scope, importreport.ResourceEvent{
				Service: providerMapping.GetBaseProvider().GetName(), Status: importreport.StatusFailed, Category: importreport.CategoryConvert,
				Error: err.Error(), Reason: importreport.ReasonInternal,
			})
			return err
		}
		explainPostProcessing(report, provider)
		losses(resourcesByService)
		if strict && report.ScopeBlocked(scope, options.run.outcome().Accept) {
			return nil
		}
		// A provider may remove an entire overlapping service (e.g. Kubernetes
		// configmapdata). Only drop selections known to have completed discovery;
		// genuinely missing results must still fail validation, including replay.
		options.Resources = slices.DeleteFunc(slices.Clone(options.Resources), func(service string) bool {
			_, kept := resourcesByService[service]
			return providerMapping.HasService(service) && !kept
		})
	}

	if scoped, ok := providerMapping.GetBaseProvider().(interface{ DiscoveryArgs() []string }); ok {
		args = scoped.DiscoveryArgs()
	}
	plan := &ImportPlan{
		Provider:         providerMapping.GetBaseProvider().GetName(),
		ProviderVersion:  providerMapping.ProviderVersion(),
		Options:          options,
		Args:             args,
		ImportedResource: resourcesByService,
	}

	provider := providerMapping.GetBaseProvider()
	if !strict {
		return plan.publish(provider, report, scope)
	}
	// Find what validation can find before the next scope starts.
	if err := plan.validateForPublication(provider); err != nil {
		return plan.publicationFailed(report, scope, err)
	}
	return options.run.hold(plan, provider, report, scope)
}

// preflight checks the identity and the destination of a scope. It writes
// nothing, and publish repeats the checks.
func (plan *ImportPlan) preflight(provider terraformutils.ProviderGenerator) error {
	scoped, err := plan.withPublicTarget(provider.GetName())
	if err != nil {
		return err
	}
	checked := *scoped
	if err := checked.bindScope(provider); err != nil {
		return err
	}
	if checked.Options.Plan {
		return checked.checkPlanDestination(checked.planFolder(provider), planFile)
	}
	return checked.preflightFolders(provider)
}

// preflightFolders needs a plan that is bound to its scope.
func (plan *ImportPlan) preflightFolders(provider terraformutils.ProviderGenerator) error {
	bucket, err := plan.Options.bucketState()
	if err != nil {
		return err
	}
	return terraformoutput.Preflight(plan.Options.context(), plan.destinations(provider), bucket)
}

func (plan *ImportPlan) planFolder(provider terraformutils.ProviderGenerator) string {
	return plan.Options.folder(provider.GetName(), "terraformer")
}

func (plan *ImportPlan) publish(provider terraformutils.ProviderGenerator, report *importreport.Report, scope int) error {
	var err error
	if plan.Options.Plan {
		err = validateImportPlan(provider, plan)
		if err == nil {
			err = plan.bindScope(provider)
		}
		if err == nil {
			err = ExportPlanFile(plan, plan.planFolder(provider), planFile)
		}
	} else {
		err = ImportFromPlan(provider, plan)
	}
	if err != nil {
		if plan.exported {
			report.ScopePublished(scope, plan.serviceCounts())
			plan.recordPublished(report)
		}
		return plan.publicationFailed(report, scope, err)
	}
	report.ScopePublished(scope, plan.serviceCounts())
	if plan.unfinished {
		report.ScopeUnfinished(scope)
	}
	plan.recordPublished(report)
	return nil
}

func (plan *ImportPlan) publicationFailed(report *importreport.Report, scope int, err error) error {
	return failPublication(report, scope, plan.Provider, err)
}

// Count only resources in successfully published output.
func (plan *ImportPlan) recordPublished(report *importreport.Report) {
	total := 0
	for _, resources := range plan.ImportedResource {
		total += len(resources)
	}
	// Only the JSON report lists them one by one.
	if run := plan.Options.run; run != nil && (run.path == "" || run.format == reportOutcome) {
		report.AddImported(total)
		return
	}
	report.Grow(total)
	for service, resources := range plan.ImportedResource {
		for i := range resources {
			r := &resources[i]
			id := r.InstanceInfo.Id
			// Saved plans permit renaming a resource without editing its discovery ID.
			if typ, name, _ := strings.Cut(id, "."); typ != r.InstanceInfo.Type || name != r.ResourceName {
				id = r.InstanceInfo.Type + "." + r.ResourceName
			}
			report.Add(importreport.ResourceEvent{
				Service:      service,
				ResourceType: r.InstanceInfo.Type,
				ResourceID:   id,
				Status:       importreport.StatusSuccess,
			})
		}
	}
}

// interruptGrace lets a service that takes the context end its requests.
const interruptGrace = time.Second

// interruptible stops waiting for discovery soon after an interrupt. Many
// services and some SDKs take no context. They only read, and the command
// publishes nothing after an interrupt, so they can be left behind until the
// process exits.
func interruptible(ctx context.Context, discover func() error) error {
	done := make(chan error, 1)
	go func() { done <- terraformutils.CatchPanic(discover) }()
	// Some clients answer an interrupt with an error of their own, or with the
	// last response.
	caused := func(err error) error {
		if err != nil && ctx.Err() != nil {
			return fmt.Errorf("%w: %w", ctx.Err(), err)
		}
		return err
	}
	select {
	case err := <-done:
		return caused(err)
	case <-ctx.Done():
	}
	select {
	case err := <-done:
		return caused(err)
	case <-time.After(interruptGrace):
		return ctx.Err()
	}
}

func initServiceResources(service string, provider terraformutils.ProviderGenerator,
	options ImportOptions, providerWrapper *providerwrapper.ProviderWrapper, report *importreport.Report) (*terraformutils.FilterCheck, error) {
	log.Println(provider.GetName() + " importing... " + service)
	err := provider.InitService(service, options.Verbose)
	if err != nil {
		log.Printf("%s error importing %s, err: %s\n", provider.GetName(), service, err)
		return nil, importreport.WithReason(importreport.ReasonFor(err, importreport.ReasonUnsupported), err)
	}
	selected := provider.GetService()
	skips := report.RecognizeService(service)
	selected.CollectSkips(skips)
	if err := selected.ParseFilters(options.Filter); err != nil {
		log.Printf("%s error parsing filters for %s, err: %s\n", provider.GetName(), service, err)
		return nil, importreport.WithReason(importreport.ReasonOperatorInput, err)
	}
	filters, err := parseFilters(provider, options.Filter)
	if err != nil {
		return nil, importreport.WithReason(importreport.ReasonOperatorInput, err)
	}
	check := terraformutils.NewFilterCheck(options.Filter, selected)
	if service, ok := selected.(interface{ UseContext(context.Context) }); ok {
		service.UseContext(options.context())
	}
	discover := selected.InitResources
	if initializer, ok := selected.(contextResourceInitializer); ok {
		discover = func() error { return initializer.InitResourcesContext(options.context()) }
	}
	if err := limited(provider, interruptible(options.context(), discover)); err != nil {
		return nil, importreport.ProviderFailure("resource discovery", err)
	}
	if err := terraformutils.CheckFilters(provider.GetName(), filters, terraformutils.ResourceTypes(selected.GetResources())); err != nil {
		return nil, err
	}
	if configurer, ok := selected.(importProviderConfigurer); ok {
		if err := configurer.ConfigureImportProvider(providerWrapper); err != nil {
			return nil, importreport.WithReason(importreport.ReasonFor(err, importreport.ReasonProviderError), importreport.ProviderFailure("provider configuration", err))
		}
	}

	check.Discovered(selected, skips)
	selected.InitialCleanup()
	check.Kept(selected)
	if err := terraformutils.PopulateIgnoreKeys(selected.GetResources(), providerWrapper); err != nil {
		return nil, importreport.WithReason(importreport.ReasonFor(err, importreport.ReasonProviderError), fmt.Errorf("read %s schema: %w", service, err))
	}
	report.Requested(service, withFullTypes(check.Requests(), provider.GetName(), providerWrapper), check.Types())
	report.ServiceDiscovered(service, requestedIDs(filters, service, selected.GetResources()), len(selected.GetResources()))
	log.Println(provider.GetName() + " done importing " + service)

	return check, nil
}

func validateImportPlan(provider terraformutils.ProviderGenerator, plan *ImportPlan) error {
	if err := plan.Options.validateServiceSelection(provider, plan.ImportedResource); err != nil {
		return err
	}
	if validator, ok := provider.(importPlanValidator); ok {
		return validator.ValidateImportPlan(plan.ImportedResource)
	}
	return nil
}

// Scope options plus the public target identifiers for fan-out commands.
func (plan *ImportPlan) outputOwner() string {
	o := plan.Options
	bucket := terraformoutput.BucketState{Name: o.Bucket}
	services := slices.Sorted(maps.Keys(plan.ImportedResource))
	fields := []any{plan.Provider, o.Profile, o.Zone, o.Regions, o.Projects, o.ResourceGroup, o.Filter, o.State, bucket.BucketName(), services}
	if target := plan.scopeTarget(); target != nil {
		fields = append(fields, target)
	}
	if plan.VerifiedScope != "" {
		fields = append(fields, plan.VerifiedScope)
	}
	scope, _ := json.Marshal(fields)
	return fmt.Sprintf("%x", sha256.Sum256(scope))
}

func (plan *ImportPlan) serviceCounts() map[string]int {
	counts := make(map[string]int, len(plan.ImportedResource))
	for service, resources := range plan.ImportedResource {
		counts[service] = len(resources)
	}
	return counts
}

// Validate before connections, which rewrite the projected configuration.
// Exact duplicates count once in both products; never pick a collision winner.
func (plan *ImportPlan) validateResources() error {
	if len(plan.ImportedResource) == 0 {
		return fmt.Errorf("incomplete import: no service results")
	}
	selected := make(map[string]bool, len(plan.Options.Resources))
	for _, service := range plan.Options.Resources {
		if service == "*" {
			return fmt.Errorf("unexpanded wildcard in plan; regenerate the plan")
		}
		if _, ok := plan.ImportedResource[service]; !ok {
			return fmt.Errorf("incomplete import: missing service %q", service)
		}
		selected[service] = true
	}
	for _, service := range plan.Options.Excludes {
		if _, ok := plan.ImportedResource[service]; ok {
			return fmt.Errorf("unexpected result for excluded service %q", service)
		}
	}
	split := strings.Contains(plan.Options.PathPattern, "{service}")
	size := 0
	for _, resources := range plan.ImportedResource {
		if split {
			size = max(size, len(resources))
		} else {
			size += len(resources)
		}
	}
	seen := make(map[tfcompat.ResourceAddress]*terraformutils.Resource, size)
	for _, service := range slices.Sorted(maps.Keys(plan.ImportedResource)) {
		// Direct Go callers may supply just the inventory. When a selection
		// exists, every result must belong to a selected, initialized service.
		if len(selected) != 0 && !selected[service] {
			return fmt.Errorf("unexpected result for unselected service %q", service)
		}
		if !fs.ValidPath(service) || service == "." || strings.Contains(service, `\`) {
			return fmt.Errorf("invalid service path %q", service)
		}
		if split {
			clear(seen)
		}
		resources := plan.ImportedResource[service]
		unique := resources[:0]
		for i := range resources {
			r := &resources[i]
			if r.InstanceInfo == nil || r.InstanceInfo.Type == "" || r.ResourceName == "" || r.InstanceState == nil || r.InstanceState.ID == "" || r.RefreshError != nil {
				return fmt.Errorf("incomplete resource in service %q at index %d", service, i)
			}
			if r.Item == nil {
				return fmt.Errorf("missing configuration in service %q at index %d; regenerate the plan", service, i)
			}
			if !plan.matchesProvider(r) {
				return fmt.Errorf("incompatible resource provider in service %q at index %d; regenerate the plan", service, i)
			}
			if raw := r.InstanceState.TypedAttributes; len(raw) > 0 && !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
				return fmt.Errorf("invalid typed state in service %q at index %d: expected an object", service, i)
			}
			address := tfcompat.ResourceAddress{Type: r.InstanceInfo.Type, Name: r.ResourceName}
			if prior, ok := seen[address]; ok {
				if !reflect.DeepEqual(prior, r) {
					return fmt.Errorf("conflicting resources at Terraform address %s", &address)
				}
				continue
			}
			if len(unique) != i {
				resources[len(unique)] = *r
			}
			unique = resources[:len(unique)+1]
			seen[address] = &unique[len(unique)-1]
		}
		plan.ImportedResource[service] = unique
	}
	return nil
}

func (plan *ImportPlan) validateForPublication(provider terraformutils.ProviderGenerator) error {
	if err := validateImportPlan(provider, plan); err != nil {
		return err
	}
	if err := plan.validateResources(); err != nil {
		return err
	}
	// A replay has already done this in checkCompatibility.
	if !plan.isReplay() {
		if err := plan.checkCredentials(); err != nil {
			return err
		}
	}
	// Saved selections are already expanded and exclusions applied. Check
	// filters for both CLI and Go replay without running discovery-only auth.
	if validator, ok := provider.(importFilterValidator); ok && plan.isReplay() {
		return validator.ValidateFilters(plan.Options.Filter, plan.Options.Resources)
	}
	return nil
}

func ImportFromPlan(provider terraformutils.ProviderGenerator, plan *ImportPlan) error {
	// Unlike the CLI, Go callers can supply both a pre-initialized adapter
	// and a manually decoded (or subsequently edited) saved plan.
	if plan.isReplay() {
		if err := plan.checkCompatibility(); err != nil {
			return err
		}
		if err := plan.Options.validateReplay(); err != nil {
			return err
		}
	}
	if err := plan.validateForPublication(provider); err != nil {
		return err
	}
	if !plan.isReplay() {
		return publishPlan(provider, plan)
	}
	// What the folders contain now concerns only this replay. The caller can use
	// the plan again.
	replay := *plan
	if err := replay.Options.inspectFolders(plan.Provider); err != nil {
		return err
	}
	err := publishPlan(provider, &replay)
	plan.unfinished = replay.unfinished
	return err
}

func (plan *ImportPlan) bindScope(provider terraformutils.ProviderGenerator) error {
	if verifier, ok := provider.(interface {
		VerifiedImportScope(context.Context) (string, error)
	}); ok {
		if !plan.isReplay() {
			scope, err := verifier.VerifiedImportScope(plan.Options.context())
			if err != nil {
				return err
			}
			plan.VerifiedScope = scope
		}
		if plan.VerifiedScope == "" {
			return fmt.Errorf("%s: no verified inventory scope; regenerate into a fresh destination", provider.GetName())
		}
	}
	return plan.checkScope()
}

// publishPlan needs the result of inspectFolders for a replay. A fresh import got
// it before its discovery.
func publishPlan(provider terraformutils.ProviderGenerator, original *ImportPlan) error {
	if original.isReplay() && original.Provider != provider.GetName() {
		return fmt.Errorf("saved plan provider %q does not match the initialized provider %q", original.Provider, provider.GetName())
	}
	plan, err := original.withPublicTarget(provider.GetName())
	if err != nil {
		return err
	}
	if err := plan.bindScope(provider); err != nil {
		return err
	}
	version, err := providerwrapper.Constraint(provider.GetName(), plan.ProviderVersion)
	if err != nil {
		return importreport.WithReason(importreport.ReasonOperatorInput, err)
	}
	if plan.isReplay() {
		if err := plan.preflightFolders(provider); err != nil {
			return err
		}
	}
	options := plan.Options
	importedResource := plan.ImportedResource
	isServicePath := strings.Contains(options.PathPattern, "{service}")

	if options.Connect {
		log.Println(provider.GetName() + " Connecting.... ")
		importedResource = terraformutils.ConnectServices(importedResource, isServicePath, provider.GetResourceConnections())
	}

	generations := plan.destinations(provider)
	render := func(g *terraformoutput.Generation, service string, resources []terraformutils.Resource) {
		path := g.Path
		g.RenderResources = func(stage string) ([]terraformutils.Resource, error) {
			if err := terraformoutput.StageHclFiles(resources, provider, stage, service, options.Compact, options.Output, !options.NoSort, version); err != nil {
				return nil, err
			}
			if err := writeConnectionFiles(provider, service, options, importedResource, path, stage); err != nil {
				return nil, err
			}
			if plan.disposable {
				releaseConfiguration(resources)
			}
			return resources, nil
		}
		g.Staged = func() {
			if plan.disposable {
				releaseState(resources)
			}
		}
	}
	services := slices.Sorted(maps.Keys(importedResource))
	if !isServicePath {
		connections := provider.GetResourceConnections()
		for _, service := range services {
			terraformoutput.SetResourceOutputs(importedResource[service], service, connections)
		}
		compacted := importedResource[services[0]]
		if len(services) > 1 {
			total := 0
			for _, n := range generations[0].Counts {
				total += n
			}
			compacted = make([]terraformutils.Resource, 0, total)
			for _, service := range services {
				compacted = append(compacted, importedResource[service]...)
				if plan.disposable {
					// The copies are staged, and released, instead.
					releaseState(importedResource[service])
				}
			}
		}
		render(&generations[0], "", compacted)
	} else {
		for i, service := range services {
			render(&generations[i], service, importedResource[service])
		}
	}

	bucket, err := options.bucketState()
	if err != nil {
		return err
	}
	live, err := terraformoutput.PublishBatch(options.context(), generations, bucket)
	if live && err != nil {
		log.Println(err)
		_, original.unfinished = errors.AsType[*terraformoutput.UnfinishedError](err)
		return nil
	}
	return err
}

// destinations returns the folders of a plan without their content: one for
// each service in alphabetical order, or one for all of them.
func (plan *ImportPlan) destinations(provider terraformutils.ProviderGenerator) []terraformoutput.Generation {
	options, owner := plan.Options, plan.outputOwner()
	generation := func(service string, counts map[string]int) terraformoutput.Generation {
		g := terraformoutput.Generation{Path: options.folder(provider.GetName(), service), Owner: owner, Counts: counts, Replay: plan.isReplay()}
		if options.earlier != nil {
			if folder, ok := options.earlier.folders[g.Path]; ok {
				g.Since = &folder
			}
		}
		return g
	}
	if !strings.Contains(options.PathPattern, "{service}") {
		return []terraformoutput.Generation{generation("", plan.serviceCounts())}
	}
	generations := make([]terraformoutput.Generation, 0, len(plan.ImportedResource))
	for _, service := range slices.Sorted(maps.Keys(plan.ImportedResource)) {
		generations = append(generations, generation(service, map[string]int{service: len(plan.ImportedResource[service])}))
	}
	return generations
}

func (options ImportOptions) bucketState() (*terraformoutput.BucketState, error) {
	switch options.State {
	case "bucket":
		if options.Bucket == "" {
			return nil, fmt.Errorf("bucket name is required for bucket state")
		}
		return &terraformoutput.BucketState{Name: options.Bucket}, nil
	case "", "local":
		return nil, nil
	}
	return nil, fmt.Errorf("unknown state destination %q", options.State)
}

// releaseConfiguration drops what only the configuration files need. State has
// its own copy of the attributes, except in plans from older providers.
func releaseConfiguration(resources []terraformutils.Resource) {
	for i := range resources {
		r := &resources[i]
		r.Item, r.AdditionalFields, r.DataFiles = nil, nil, nil
		if len(r.InstanceState.TypedAttributes) != 0 {
			r.InstanceState.Attributes = nil
		}
	}
}

func releaseState(resources []terraformutils.Resource) {
	for i := range resources {
		r := &resources[i]
		r.Item, r.AdditionalFields, r.DataFiles = nil, nil, nil
		r.InstanceState, r.Outputs = nil, nil
	}
}

func writeConnectionFiles(provider terraformutils.ProviderGenerator, serviceName string, options ImportOptions, importedResource map[string][]terraformutils.Resource, path, stage string) error {
	ext := terraformoutput.GetFileExtension(options.Output)
	bucket := terraformoutput.BucketState{Name: options.Bucket}
	if options.State == "bucket" {
		data, err := terraformutils.Print(bucket.BucketGetTfData(path), nil, options.Output, !options.NoSort)
		if err != nil {
			return err
		}
		if err := terraformoutput.PrintFile(filepath.Join(stage, "bucket."+ext), data); err != nil {
			return err
		}
	}
	if !options.Connect {
		return nil
	}

	targets := map[string]string{}
	if serviceName == "" {
		targets["local"] = path
	} else {
		for target := range provider.GetResourceConnections()[serviceName] {
			if _, ok := importedResource[target]; ok {
				targets[target] = Path(options.PathPattern, provider.GetName(), target, options.PathOutput)
			}
		}
	}
	if len(targets) == 0 {
		return nil
	}

	sources := make(map[string]interface{}, len(targets))
	for name, target := range targets {
		if options.State == "bucket" {
			sources[name] = map[string]interface{}{"backend": "gcs", "config": bucket.BackendConfig(target)}
			continue
		}
		relative, err := filepath.Rel(path, filepath.Join(target, "terraform.tfstate"))
		if err != nil {
			return fmt.Errorf("resolve state path for %s: %w", name, err)
		}
		sources[name] = map[string]interface{}{
			"backend": "local",
			"config":  map[string]string{"path": filepath.ToSlash(relative)},
		}
	}
	variables := map[string]interface{}{"data": map[string]interface{}{"terraform_remote_state": sources}}
	data, err := terraformutils.Print(variables, map[string]struct{}{"config": {}}, options.Output, !options.NoSort)
	if err != nil {
		return err
	}
	return terraformoutput.PrintFile(filepath.Join(stage, "variables."+ext), data)
}

func Path(pathPattern, providerName, serviceName, output string) string {
	return strings.NewReplacer(
		"{provider}", providerName,
		"{service}", serviceName,
		"{output}", output,
	).Replace(pathPattern)
}

func listCmd(provider terraformutils.ProviderGenerator) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List supported resources for " + provider.GetName() + " provider",
		Long:  "List supported resources for " + provider.GetName() + " provider",
		RunE: func(_ *cobra.Command, _ []string) error {
			services, err := discoverServices(provider)
			if err != nil {
				return err
			}
			for _, k := range services {
				fmt.Println(k)
			}
			return nil
		},
	}
	// Shadow the importer's required flag with a valid optional flag.
	// Rendering help or usage panics if a flag has a nil value.
	cmd.Flags().StringSlice("resources", nil, "")
	_ = cmd.Flags().MarkHidden("resources")
	return cmd
}

func discoverServices(provider terraformutils.ProviderGenerator) ([]string, error) {
	if catalog, ok := provider.(interface{ SupportedServiceNames() ([]string, error) }); ok {
		names, err := catalog.SupportedServiceNames()
		if err != nil {
			return nil, err
		}
		sort.Strings(names)
		return names, nil
	}
	return providerServices(provider), nil
}

// providerServices enumerates a static catalog for pre-initialization routing.
func providerServices(provider terraformutils.ProviderGenerator) []string {
	var services []string
	for k := range provider.GetSupportedService() {
		services = append(services, k)
	}
	sort.Strings(services)
	return services
}

func baseProviderFlags(flag *pflag.FlagSet, options *ImportOptions, sampleRes, sampleFilters string) {
	flag.BoolVarP(&options.Connect, "connect", "c", true, "")
	flag.BoolVarP(&options.Compact, "compact", "C", false, "")
	flag.StringSliceVarP(&options.Resources, "resources", "r", []string{}, sampleRes)
	flag.StringSliceVarP(&options.Excludes, "excludes", "x", []string{}, sampleRes)
	flag.StringVarP(&options.PathPattern, "path-pattern", "p", DefaultPathPattern, "{output}/{provider}/")
	flag.StringVarP(&options.PathOutput, "path-output", "o", DefaultPathOutput, "")
	flag.StringVarP(&options.State, "state", "s", DefaultState, "local or bucket")
	flag.StringVarP(&options.Bucket, "bucket", "b", "", "gs://terraform-state")
	flag.StringSliceVarP(&options.Filter, "filter", "f", []string{}, sampleFilters)
	flag.BoolVarP(&options.Verbose, "verbose", "v", false, "")
	flag.BoolVarP(&options.NoSort, "no-sort", "S", false, "set to disable sorting of HCL")
	flag.StringVarP(&options.Output, "output", "O", "hcl", "output format hcl or json")
	flag.IntVarP(&options.RetryCount, "retry-number", "n", 5, "number of retries to perform when refresh fails")
	flag.IntVarP(&options.RetrySleepMs, "retry-sleep-ms", "m", 300, "time in ms to sleep between retries")
}
