// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"maps"
	"math/rand/v2"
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
}

func NewProvidersMapping(base ProviderGenerator) *ProvidersMapping {
	return &ProvidersMapping{baseProvider: base, services: make(map[string]ServiceGenerator)}
}

func (p *ProvidersMapping) GetBaseProvider() ProviderGenerator { return p.baseProvider }

func (p *ProvidersMapping) GetServices() []string { return slices.Sorted(maps.Keys(p.services)) }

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
	for name, service := range p.services {
		resources := service.GetResources()
		for i := range resources {
			rows = append(rows, &resources[i])
			owners[&resources[i]] = name
		}
	}
	rand.Shuffle(len(rows), func(i, j int) { rows[i], rows[j] = rows[j], rows[i] })
	return rows, owners
}

// Retain discovery order rather than letting worker scheduling choose the
// first match when services reference one another.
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

func (p *ProvidersMapping) convert(wrapper *providerwrapper.ProviderWrapper, report *importreport.Report, typed bool) {
	var pass *conversion
	for _, name := range p.GetServices() {
		rows := p.services[name].GetResources()
		for i := range rows {
			r := &rows[i]
			if typed && r.InstanceState.HasCurrentTypedAttributes() {
				continue
			}
			if pass == nil {
				pass = newConversion(wrapper.GetSchema())
			}
			var err error
			if typed {
				err = pass.encode(r)
			} else {
				err = pass.convert(r)
			}
			if err != nil {
				report.Add(importreport.ResourceEvent{
					Service: name, ResourceType: r.InstanceInfo.Type, ResourceID: r.InstanceInfo.Id,
					Status: importreport.StatusFailed, Category: importreport.CategoryConvert, Error: err.Error(),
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

func (p *ProvidersMapping) CleanupProviders(report *importreport.Report) {
	for _, name := range p.GetServices() {
		service := p.services[name]
		service.PostRefreshCleanup()
		if err := service.PostConvertHook(); err != nil {
			report.Add(importreport.ResourceEvent{
				Service: name, Status: importreport.StatusFailed, Category: importreport.CategoryConvert,
				Error: "post-convert hook: " + err.Error(),
			})
		}
	}
}
