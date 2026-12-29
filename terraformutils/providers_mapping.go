// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"context"
	"log"
	"maps"
	"runtime"
	"runtime/debug"
	"slices"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
)

// ProvidersMapping owns the selected generators for one initialized scope.
// Each generator owns its slice. Pointers from refreshBatch become invalid
// when retain compacts the slice or a cleanup hook replaces it.
type ProvidersMapping struct {
	baseProvider ProviderGenerator
	services     map[string]ServiceGenerator
	checks       map[string]*FilterCheck
	version      string
}

// CheckFilters remembers which filters to compare with refreshed resources.
func (p *ProvidersMapping) CheckFilters(name string, check *FilterCheck) {
	if check == nil {
		return
	}
	if p.checks == nil {
		p.checks = make(map[string]*FilterCheck)
	}
	p.checks[name] = check
}

func NewProvidersMapping(base ProviderGenerator) *ProvidersMapping {
	return &ProvidersMapping{baseProvider: base, services: make(map[string]ServiceGenerator)}
}

func (p *ProvidersMapping) GetBaseProvider() ProviderGenerator { return p.baseProvider }

// ProviderVersion is the plugin version that converted the resources.
func (p *ProvidersMapping) ProviderVersion() string { return p.version }

func (p *ProvidersMapping) GetServices() []string { return slices.Sorted(maps.Keys(p.services)) }

func (p *ProvidersMapping) HasService(name string) bool {
	_, found := p.services[name]
	return found
}

func (p *ProvidersMapping) AddService(name string, service ServiceGenerator) {
	p.services[name] = service
}

func (p *ProvidersMapping) refreshBatch() ([]*Resource, map[*Resource]string) {
	count := 0
	for _, service := range p.services {
		count += len(service.GetResources())
	}
	rows := make([]*Resource, 0, count)
	owners := make(map[*Resource]string, count)
	// Interleave services deterministically so a large discovery cannot
	// monopolize the workers ahead of every smaller service.
	active := p.GetServices()
	for i := 0; len(active) != 0; i++ {
		next := active[:0]
		for _, name := range active {
			resources := p.services[name].GetResources()
			if i < len(resources) {
				rows = append(rows, &resources[i])
				owners[&resources[i]] = name
				if i+1 < len(resources) {
					next = append(next, name)
				}
			}
		}
		active = next
	}
	return rows, owners
}

// Keep discovery order independent of refresh worker scheduling.
func (p *ProvidersMapping) retain(keep map[*Resource]bool) {
	for _, service := range p.services {
		rows := service.GetResources()
		n := 0
		for i := range rows {
			if keep[&rows[i]] {
				if n != i {
					rows[n] = rows[i]
				}
				n++
			}
		}
		clear(rows[n:])
		service.SetResources(rows[:n])
	}
}

func (p *ProvidersMapping) GetResourcesByService() map[string][]Resource {
	result := make(map[string][]Resource, len(p.services))
	for name, service := range p.services {
		// Post-processors may compact or reorder their input in place.
		result[name] = slices.Clone(service.GetResources())
	}
	return result
}

// CheckLosses remembers the resources of every service. The returned function
// counts those that the provider dropped without a reason.
func (p *ProvidersMapping) CheckLosses(report *importreport.Report) func(map[string][]Resource) {
	checks := make(map[string]*LossCheck, len(p.services))
	for name, service := range p.services {
		checks[name] = NewLossCheck(service, nil, report.ServiceSkips(name)).remember(p.checks[name])
	}
	return func(remaining map[string][]Resource) {
		groups := slices.Collect(maps.Values(remaining))
		for name, check := range checks {
			check.Finish(remaining[name], groups...)
		}
	}
}

func (p *ProvidersMapping) convert(wrapper *providerwrapper.ProviderWrapper, report *importreport.Report, typed bool) {
	p.version = wrapper.Version
	var pass *conversion
	for _, name := range p.GetServices() {
		rows := p.services[name].GetResources()
		for i := range rows {
			r := &rows[i]
			if typed && r.InstanceState.HasCurrentTypedAttributes() {
				continue
			}
			if pass == nil {
				pass = newConversion(wrapper.GetSchema(), wrapper.Version)
			}
			var err error
			if typed {
				err = pass.encode(r)
			} else {
				err = pass.convert(r)
			}
			if err != nil {
				report.Add(importreport.ResourceEvent{
					Service: name, ResourceType: r.InstanceInfo.Type, ResourceID: r.InstanceInfo.Id, Object: r.InstanceInfo,
					Status: importreport.StatusFailed, Category: importreport.CategoryConvert, Error: err.Error(),
					Reason: importreport.ReasonConversion,
				})
			}
		}
	}
}

func (p *ProvidersMapping) ConvertTFStates(wrapper *providerwrapper.ProviderWrapper, report *importreport.Report) {
	p.convert(wrapper, report, false)
}

func (p *ProvidersMapping) ConvertTypedStates(wrapper *providerwrapper.ProviderWrapper, report *importreport.Report) {
	p.convert(wrapper, report, true)
}

// PostConvert lets services that need a final API read use the import context.
// Facades must forward the same context to the wrapped service.
func PostConvert(ctx context.Context, service ServiceGenerator) error {
	return CatchPanic(func() error {
		if hook, ok := service.(interface {
			PostConvertHookContext(context.Context) error
		}); ok {
			return hook.PostConvertHookContext(ctx)
		}
		return service.PostConvertHook()
	})
}

// CatchPanic turns a panic in the code of a provider into an error, so that
// one service cannot end the whole command.
func CatchPanic(hook func() error) (err error) {
	defer func() {
		cause := recover()
		if cause == nil {
			return
		}
		log.Printf("[ERROR] a hook crashed:\n%s", debug.Stack())
		text := "it crashed"
		// Another panic value could quote a value of the user.
		if fault, ok := cause.(runtime.Error); ok {
			text += ": " + fault.Error()
		}
		err = importreport.WithReason(importreport.ReasonInternal, importreport.Guidance(text+"; report a bug with the redacted log"))
	}()
	return hook()
}

func (p *ProvidersMapping) CleanupProviders(ctx context.Context, report *importreport.Report, eventStart int) {
	// Cleanup can issue requests. Don't start them after another resource
	// has made this scope unpublishable.
	if report.HasIncompleteSince(eventStart) {
		return
	}
	for _, name := range p.GetServices() {
		if ctx.Err() != nil {
			return
		}
		service := p.services[name]
		report.AttributeFilters(p.checks[name].Attributes(service))
		skips := report.ServiceSkips(name)
		losses := NewLossCheck(service, service.GetFilters(), skips).remember(p.checks[name])
		err := CatchPanic(func() error {
			service.PostRefreshCleanup()
			losses.Finish(service.GetResources())
			losses = NewLossCheck(service, nil, skips).remember(p.checks[name])
			return service.ApplyCredentialRules()
		})
		if err == nil {
			SeparateAddresses(service.GetResources())
			err = PostConvert(ctx, service)
		}
		if err != nil {
			report.Add(importreport.ResourceEvent{
				Service: name, Status: importreport.StatusFailed, Category: importreport.CategoryConvert,
				Error: "post-convert hook: " + err.Error(), Reason: importreport.ReasonFor(err, importreport.ReasonConversion),
			})
			return
		}
		losses.Finish(service.GetResources())
	}
}
