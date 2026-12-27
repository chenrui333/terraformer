// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"bytes"
	"context"
	"log"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"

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
	jobs := make(chan *Resource)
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
						for r := range jobs {
							validator.dropRejected(r)
						}
					})
				}
			}
			if references == nil {
				references = newReferenceCheck(rows, isType)
			}
			if err := references.resolve(&rows[i]); err != nil {
				report.Add(importreport.ResourceEvent{
					Service: name, ResourceType: rows[i].InstanceInfo.Type, ResourceID: rows[i].InstanceInfo.Id,
					Status: importreport.StatusFailed, Category: importreport.CategoryConvert, Error: err.Error(),
					Reason: importreport.ReasonConversion,
				})
				continue
			}
			jobs <- &rows[i]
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

// dropRejected keeps as many of the values as the provider accepts. It starts
// without any, because a provider can object to two of them for one reason.
func (v *configValidator) dropRejected(r *Resource) {
	block := v.schema.ResourceTypes[r.InstanceInfo.Type].Block
	if block == nil {
		return
	}
	unset := func(attr *configschema.Attribute, value any) bool {
		return (attr == nil || !attr.Required) && holdsNothing(value)
	}
	computed := func(attr *configschema.Attribute, _ any) bool { return attr != nil && attr.Optional && attr.Computed }
	candidates := findArguments(nil, nil, r.Item, block.Attributes, block.BlockTypes, unset)
	kept := findArguments(nil, nil, r.Item, block.Attributes, block.BlockTypes, computed)
	if len(candidates) == 0 && len(kept) == 0 {
		return
	}
	before, names := v.objections(r, block)
	if before == 0 {
		return
	}
	kept, _ = named(kept, names)
	left, rest := before, candidates
	candidates = nil
	for left != 0 { // An argument can need another one that is gone by then.
		var found []argument
		if found, rest = named(rest, names); len(found) == 0 && candidates == nil {
			found, rest = rest, nil // No message has to name the cause.
		}
		if len(found) == 0 {
			break
		}
		for _, c := range found {
			delete(c.parent, c.name)
		}
		candidates = append(candidates, found...)
		left, names = v.objections(r, block)
	}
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
			groups[path] = v.restore(r, block, groups[path], &left, allowed)
		}
	}
	if left >= before {
		for _, c := range candidates {
			c.parent[c.name] = c.value
		}
	}
	// Terraform keeps the state of a computed argument that is not configured.
	// Providers read both of two exclusive ones, such as a name and its prefix.
	sorting.StableFunc(kept, func(a, b argument) int { return strings.Compare(b.path, a.path) })
	for _, c := range kept {
		value, ok := c.parent[c.name]
		if left == 0 || !ok {
			continue
		}
		delete(c.parent, c.name)
		if now, _ := v.objections(r, block); now < left {
			left = now
			log.Printf("[WARN] %s.%s: left out %s, which the provider does not accept here", r.InstanceInfo.Type, r.ResourceName, c.path)
		} else {
			c.parent[c.name] = value
		}
	}
	if left != 0 {
		// Diagnostics can quote values, so leave them to Terraform.
		log.Printf("[WARN] %s.%s: the provider does not accept the generated configuration; run terraform validate", r.InstanceInfo.Type, r.ResourceName)
	}
}

// restore returns the arguments that the provider does not accept.
func (v *configValidator) restore(r *Resource, block *configschema.Block, group []argument, left *int, allowed int) []argument {
	if len(group) == 0 {
		return nil
	}
	for _, c := range group {
		c.parent[c.name] = c.value
	}
	if now, _ := v.objections(r, block); now < *left+allowed {
		*left = now
		return nil
	}
	for _, c := range group {
		delete(c.parent, c.name)
	}
	if len(group) == 1 {
		return group
	}
	var refused []argument
	for i := range group {
		refused = append(refused, v.restore(r, block, group[i:i+1], left, allowed)...)
	}
	return refused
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

var identifier = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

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
}

// findArguments lists the innermost ones first, so that a block without any
// accepted argument can go as a whole. A block that the schema requires stays.
func findArguments(found []argument, path []string, item map[string]any, attributes map[string]*configschema.Attribute, blocks map[string]*configschema.NestedBlock, match func(*configschema.Attribute, any) bool) []argument {
	for _, name := range slices.Sorted(maps.Keys(item)) {
		value := item[name]
		here := append(slices.Clip(path), name)
		attr, block := attributes[name], blocks[name]
		if attr != nil && attr.NestedType != nil {
			found = eachObject(found, here, value, attr.NestedType.Nesting == configschema.NestingMap, attr.NestedType.Attributes, nil, match)
		} else if block != nil {
			found = eachObject(found, here, value, block.Nesting == configschema.NestingMap, block.Attributes, block.BlockTypes, match)
		}
		if (block == nil || block.MinItems == 0) && match(attr, value) {
			found = append(found, argument{strings.Join(here, "."), item, name, value})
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
