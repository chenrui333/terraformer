// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/internal/sorting"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/hashicorp/hcl/v2/hcldec"
	"github.com/zclconf/go-cty/cty"
)

// Convert turns refreshed resources into configuration and state.
func (p *ProvidersMapping) Convert(ctx context.Context, wrapper *providerwrapper.ProviderWrapper, report *importreport.Report, eventStart int) {
	p.ConvertTFStates(wrapper, report)
	// change structs with additional data for each resource
	p.CleanupProviders(ctx, report, eventStart)
	if !report.HasIncompleteSince(eventStart) {
		p.dropRejectedValues(ctx, wrapper, report)
	}
	p.ConvertTypedStates(wrapper, report)
	p.ReviewSensitiveValues(wrapper, report)
}

// dropRejectedValues removes empty and zero arguments that the provider does
// not accept. Providers read many unset arguments as such values, and the
// schema does not tell them from values that a user can write.
func (p *ProvidersMapping) dropRejectedValues(ctx context.Context, wrapper *providerwrapper.ProviderWrapper, report *importreport.Report) {
	const maxWorkers = 8
	var validator *configValidator
	isType := func(name string) bool { return validator.schema.ResourceTypes[name].Block != nil }
	type job struct {
		r     *Resource
		skips *importreport.Skips
	}
	jobs := make(chan job)
	var wg sync.WaitGroup
	for _, name := range p.GetServices() {
		rows := p.services[name].GetResources()
		var references *referenceCheck
		for i := range rows {
			if rows[i].InstanceInfo.Type == "kubernetes_manifest" || ctx.Err() != nil {
				continue // Its writer already omits null fields.
			}
			if validator == nil {
				validator = &configValidator{provider: wrapper.Provider, schema: wrapper.GetSchema()}
				for range maxWorkers {
					wg.Go(func() {
						for job := range jobs {
							dropped := validator.dropRejected(ctx, job.r)
							if len(dropped) == 0 {
								continue
							}
							rejected, untested := split(dropped)
							if len(rejected) != 0 {
								log.Printf("[WARN] %s.%s: left out %s, which the provider does not accept with the other values", job.r.InstanceInfo.Type, job.r.ResourceName, describe(rejected))
							}
							if len(untested) != 0 {
								log.Printf("[WARN] %s.%s: also left out %d values of %s without testing them, because the search for rejected values reached its limit of %d validations; compare them with the state",
									job.r.InstanceInfo.Type, job.r.ResourceName, len(untested), describe(untested), maxValidations)
							}
							job.skips.Omitted(job.r.InstanceInfo.Type, len(dropped))
						}
					})
				}
			}
			if references == nil {
				references = newReferenceCheck(rows, isType)
			}
			if err := references.resolve(&rows[i]); err != nil {
				report.Add(importreport.ResourceEvent{
					Service: name, ResourceType: rows[i].InstanceInfo.Type, ResourceID: rows[i].InstanceInfo.Id, Object: rows[i].InstanceInfo,
					Status: importreport.StatusFailed, Category: importreport.CategoryConvert, Error: err.Error(),
					Reason: importreport.ReasonConversion,
				})
				continue
			}
			jobs <- job{&rows[i], report.ServiceSkips(name)}
		}
	}
	close(jobs)
	wg.Wait()
}

type configValidator struct {
	provider interface {
		ValidateResourceConfig(typeName string, config cty.Value) providerproto.Diagnostics
	}
	schema *providerproto.GetProviderSchemaResponse
	specs  sync.Map // resource type -> hcldec.Spec
}

// A resource with hundreds of blocks takes long to validate. Without a limit,
// one with many rejected values would hold up the import.
const maxValidations = 300

// A valueSearch looks for the values of one resource that a provider accepts.
type valueSearch struct {
	*configValidator
	ctx   context.Context
	r     *Resource
	block *configschema.Block
	left  int // objections to the current configuration
	calls int
}

func (s *valueSearch) stopped() bool { return s.calls >= maxValidations || s.ctx.Err() != nil }

func (s *valueSearch) objections() (int, map[string]bool) {
	s.calls++
	return s.configValidator.objections(s.r, s.block)
}

// dropRejected keeps as many of the values as the provider accepts, and returns
// the others. It starts without any, because a provider can object to two of
// them for one reason.
func (v *configValidator) dropRejected(ctx context.Context, r *Resource) []argument {
	block := v.schema.ResourceTypes[r.InstanceInfo.Type].Block
	if block == nil {
		return nil
	}
	unset := func(attr *configschema.Attribute, value any) bool {
		return (attr == nil || !attr.Required) && holdsNothing(value)
	}
	computed := func(attr *configschema.Attribute, _ any) bool { return attr != nil && attr.Optional && attr.Computed }
	candidates := findArguments(nil, nil, r.Item, block.Attributes, block.BlockTypes, unset)
	kept := findArguments(nil, nil, r.Item, block.Attributes, block.BlockTypes, computed)
	if len(candidates) == 0 && len(kept) == 0 {
		return nil
	}
	s := &valueSearch{configValidator: v, ctx: ctx, r: r, block: block}
	before, names := s.objections()
	if before == 0 {
		return nil
	}
	kept, _ = named(kept, names)
	rest := candidates
	candidates = nil
	for s.left = before; s.left != 0; { // An argument can need another one that is gone by then.
		var found []argument
		if found, rest = named(rest, names); len(found) == 0 && candidates == nil {
			found, rest = rest, nil // No message has to name the cause.
		}
		if len(found) == 0 {
			break
		}
		for _, c := range found {
			c.unset()
		}
		candidates = append(candidates, found...)
		s.left, names = s.objections()
	}
	dropped := s.restoreAccepted(candidates)
	if s.left >= before { // Nothing helped.
		restoreAll(dropped)
		dropped = nil
	}
	// Terraform keeps the state of a computed argument that is not configured,
	// unless it has a default. Providers read both of two exclusive ones, such
	// as a name and its prefix.
	sorting.StableFunc(kept, func(a, b argument) int { return strings.Compare(b.path, a.path) })
	for _, c := range kept {
		if _, ok := c.parent[c.name]; s.left == 0 || s.stopped() || !ok {
			continue
		}
		c.unset()
		if now, _ := s.objections(); now < s.left {
			s.left = now
			dropped = append(dropped, c)
		} else {
			c.parent[c.name] = c.value
		}
	}
	if s.left != 0 && ctx.Err() == nil {
		// Diagnostics can quote values, so leave them to Terraform.
		log.Printf("[WARN] %s.%s: the provider does not accept the generated configuration; run terraform validate", r.InstanceInfo.Type, r.ResourceName)
	}
	return dropped
}

func (c argument) unset() {
	if c.field {
		c.parent[c.name] = nil
	} else {
		delete(c.parent, c.name)
	}
}

func restoreAll(arguments []argument) {
	for _, c := range arguments {
		c.parent[c.name] = c.value
	}
}

// restoreAccepted puts back what the provider accepts and returns the rest.
func (s *valueSearch) restoreAccepted(candidates []argument) (dropped []argument) {
	// A rule usually applies to an argument in each of its blocks. Try them
	// together, blocks before their arguments.
	slices.Reverse(candidates)
	groups := make(map[string][]argument)
	var order []string
	for _, c := range candidates {
		if groups[c.path] == nil {
			order = append(order, c.path)
		}
		groups[c.path] = append(groups[c.path], c)
	}
	for _, allowed := range []int{0, 1} { // First those that the provider requires.
		for _, path := range order {
			if allowed == 0 && s.left == 0 {
				break // It misses nothing.
			}
			groups[path] = s.restore(groups[path], allowed)
		}
	}
	for _, path := range order {
		dropped = append(dropped, groups[path]...)
	}
	return dropped
}

// restore returns the arguments that the provider does not accept. It halves a
// group with one of them, so that a single one among many is found quickly.
func (s *valueSearch) restore(group []argument, allowed int) []argument {
	if len(group) == 0 {
		return nil
	}
	if s.stopped() {
		for i := range group {
			group[i].untested = true
		}
		return group
	}
	restoreAll(group)
	now, _ := s.objections()
	if now < s.left+allowed {
		s.left = now
		return nil
	}
	for _, c := range group {
		c.unset()
	}
	// Values that change nothing now are not what the provider requires.
	if len(group) == 1 || now == s.left {
		return group
	}
	half := len(group) / 2
	return append(s.restore(group[:half:half], allowed), s.restore(group[half:], allowed)...)
}

func split(dropped []argument) (rejected, untested []argument) {
	for _, c := range dropped {
		if c.untested {
			untested = append(untested, c)
		} else {
			rejected = append(rejected, c)
		}
	}
	return rejected, untested
}

// describe lists the outermost paths, without values.
func describe(dropped []argument) string {
	var paths []string
	for _, c := range dropped {
		if !slices.ContainsFunc(dropped, func(outer argument) bool { return strings.HasPrefix(c.path, outer.path+".") }) {
			paths = append(paths, c.path)
		}
	}
	slices.Sort(paths)
	return strings.Join(slices.Compact(paths), ", ")
}

// Terraform does not call the provider for a configuration that it cannot
// decode, so any such error counts more than all objections of a provider.
const undecodable = 1 << 16

// objections counts the errors and lists the words in their messages.
func (v *configValidator) objections(r *Resource, block *configschema.Block) (int, map[string]bool) {
	var source bytes.Buffer
	if err := WriteHCLResources(&source, []Resource{*r}, true); err != nil {
		return undecodable, nil
	}
	spec, ok := v.specs.Load(r.InstanceInfo.Type)
	if !ok {
		spec, _ = v.specs.LoadOrStore(r.InstanceInfo.Type, hcldec.Spec(block.DecoderSpec()))
	}
	config, diags := configschema.DecodeResource(source.Bytes(), spec.(hcldec.Spec))
	count, words := 0, make(map[string]bool)
	object := func(summary, detail string) {
		count++
		for _, word := range identifier.FindAllString(summary+" "+detail, -1) {
			words[word] = true
		}
	}
	if diags.HasErrors() {
		for _, diag := range diags {
			object(diag.Summary, diag.Detail)
		}
		return undecodable + count, words
	}
	for _, diag := range v.provider.ValidateResourceConfig(r.InstanceInfo.Type, config) {
		if diag.Severity == providerproto.DiagnosticError {
			object(diag.Summary, diag.Detail)
		}
	}
	return count, words
}

var identifier = lazyregexp.New(`[A-Za-z_][A-Za-z0-9_]*`)

// named separates the arguments that a message names from the others.
func named(arguments []argument, words map[string]bool) (found, rest []argument) {
	for _, a := range arguments {
		if words[a.name] {
			found = append(found, a)
		} else {
			rest = append(rest, a)
		}
	}
	return found, rest
}

type argument struct {
	path   string
	parent map[string]any
	name   string
	value  any
	// field is part of an object argument, which has to keep all of its names.
	field bool
	// untested is set if the search ended before it could try the value.
	untested bool
}

// findArguments lists the innermost ones first, so that a block without any
// accepted argument can go as a whole. A block that the schema requires stays.
func findArguments(found []argument, path []string, item map[string]any, attributes map[string]*configschema.Attribute, blocks map[string]*configschema.NestedBlock, match func(*configschema.Attribute, any) bool) []argument {
	for _, name := range slices.Sorted(maps.Keys(item)) {
		value := item[name]
		here := append(slices.Clip(path), name)
		attr, block := attributes[name], blocks[name]
		switch {
		case attr != nil && attr.NestedType == nil:
			found = findFields(found, here, value, attr.Type, match)
		case attr != nil:
			found = eachObject(found, here, value, attr.NestedType.Nesting == configschema.NestingMap, attr.NestedType.Attributes, nil, match)
		case block != nil:
			found = eachObject(found, here, value, block.Nesting == configschema.NestingMap, block.Attributes, block.BlockTypes, match)
		}
		if (block == nil || block.MinItems == 0) && match(attr, value) {
			found = append(found, argument{path: strings.Join(here, "."), parent: item, name: name, value: value})
		}
	}
	return found
}

// findFields looks for matches in the objects of an argument. The old plugin SDK
// describes some blocks in this way, such as the rules of a network ACL.
func findFields(found []argument, path []string, value any, typ cty.Type, match func(*configschema.Attribute, any) bool) []argument {
	if typ == cty.NilType {
		return found
	}
	switch value := value.(type) {
	case []any:
		if typ.IsListType() || typ.IsSetType() {
			for _, item := range value {
				found = findFields(found, path, item, typ.ElementType(), match)
			}
		}
	case map[string]any:
		for _, name := range slices.Sorted(maps.Keys(value)) {
			switch {
			case typ.IsMapType():
				found = findFields(found, path, value[name], typ.ElementType(), match)
			case typ.IsObjectType() && typ.HasAttribute(name) && value[name] != nil:
				here := append(slices.Clip(path), name)
				found = findFields(found, here, value[name], typ.AttributeType(name), match)
				if match(nil, value[name]) {
					found = append(found, argument{path: strings.Join(here, "."), parent: value, name: name, value: value[name], field: true})
				}
			}
		}
	}
	return found
}

func eachObject(found []argument, path []string, value any, keyed bool, attributes map[string]*configschema.Attribute, blocks map[string]*configschema.NestedBlock, match func(*configschema.Attribute, any) bool) []argument {
	switch value := value.(type) {
	case map[string]any:
		if !keyed {
			return findArguments(found, path, value, attributes, blocks, match)
		}
		for _, key := range slices.Sorted(maps.Keys(value)) {
			found = eachObject(found, path, value[key], false, attributes, blocks, match)
		}
	case []any:
		for _, item := range value {
			found = eachObject(found, path, item, false, attributes, blocks, match)
		}
	}
	return found
}

func holdsNothing(value any) bool {
	switch value := value.(type) {
	case nil:
		return true
	case string:
		return value == "" || value == "0" || value == "false"
	case bool:
		return !value
	case float64: // Some hooks rebuild the configuration from typed state.
		return value == 0
	case json.Number:
		number, err := value.Float64()
		return err == nil && number == 0
	case []string:
		return !slices.ContainsFunc(value, func(text string) bool { return text != "" })
	case map[string]any:
		for _, item := range value {
			if !holdsNothing(item) {
				return false
			}
		}
		return true
	case []any:
		return !slices.ContainsFunc(value, func(item any) bool { return !holdsNothing(item) })
	}
	return false
}
