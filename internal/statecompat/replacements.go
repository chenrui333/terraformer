// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/zclconf/go-cty/cty"
)

// Replaces lists the arguments for which a provider replaces an object.
type Replaces struct {
	// Changed has arguments for which any other value does so.
	Changed []string `json:"changed,omitempty"`
	// Removed has optional arguments that do so if the configuration loses them.
	// They have no default, because an object with that value would stay.
	Removed []string `json:"removed,omitempty"`
}

const (
	maxValues = 80   // to find two that the provider accepts
	maxProbes = 2500 // requests for one type
	maxOwn    = 60   // requests to find a configuration for one argument
	// A plan never takes this long unless it waits for the API of the provider,
	// which each other plan of the type would do again.
	slowPlan = 10 * time.Second
)

// A prober asks for plans without a trace in the result of the check. Its
// crashes say nothing about Terraformer.
type prober struct {
	*subject
	left    int // requests
	crashes int
}

// replacements changes one argument at a time. The schema of a provider does not
// have this, but its plans do. An argument that is not listed is unknown: the
// probe can lack two valid values, or only some changes replace the object.
func (s *subject) replacements() (r Replaces) {
	p := &prober{subject: s, left: maxProbes / (1 + s.shape.size()/2000)}
	if s.Discovery.Unclear[s.kind] != "" {
		p.left /= 2 // One such type takes as long as hundreds of others.
	}
	type unplanned struct {
		settled
		first cty.Value
	}
	var later []unplanned
	for _, c := range s.settled {
		configured := c.at.in(c.config)
		for _, name := range slices.Sorted(maps.Keys(c.at.shape.attributes)) {
			attr := c.at.shape.attributes[name]
			if !configurable(attr) || attr.WriteOnly || attr.NestedType != nil || attr.Type == cty.NilType || attr.Type == cty.DynamicPseudoType ||
				len(c.at.parent) == 0 && name == "id" {
				continue
			}
			at := c.at
			at.name = name
			first, _ := configured[name].(cty.Value)
			if !p.compare(&r, at, c.config, first) && first == cty.NilVal {
				later = append(later, unplanned{settled{at: at, config: c.config}, sample(attr, "example")})
			}
		}
	}
	// The provider plans no value of these arguments in the found configuration.
	// They can exclude another argument or need one, so look for their own one.
	for _, u := range later {
		if p.left <= 0 || p.crashes >= maxCrashes {
			break
		}
		config := u.config.clone()
		u.at.in(config)[u.at.name] = u.first
		config, ok := p.own(config, u.at.plain())
		if !ok || u.at.in(config) == nil {
			continue
		}
		if value, _ := u.at.in(config)[u.at.name].(cty.Value); value != cty.NilVal {
			p.compare(&r, u.at, config, value)
		}
	}
	slices.Sort(r.Changed)
	slices.Sort(r.Removed)
	return r
}

// compare plans changes of one argument, and tells whether the provider plans any
// value of it.
func (p *prober) compare(r *Replaces, at location, config tree, first cty.Value) bool {
	attr := at.shape.attributes[at.name]
	with := func(value any) cty.Value {
		t := config.clone()
		if at.in(t)[at.name] = value; value == nil {
			delete(at.in(t), at.name)
		}
		return p.shape.value(t)
	}
	worlds := p.accepted(attr, first, with)
	if len(worlds) == 0 {
		return false
	}
	// Another change must not be the reason, so the same configuration has to
	// keep the object. A provider can also refuse only one direction, such as a
	// smaller disk. That depends on the values, so it is not listed.
	replaced := func(from world, config cty.Value) bool {
		return p.replaces(at.plain(), from.state, config) && p.keeps(from.state, from.config)
	}
	if len(worlds) == 2 && replaced(worlds[0], worlds[1].config) && replaced(worlds[1], worlds[0].config) {
		r.Changed = append(r.Changed, at.plain())
	}
	without := with(nil)
	if attr.Required || p.valid(without) != "" || slices.ContainsFunc(worlds, func(w world) bool { return !replaced(w, without) }) {
		return true
	}
	if state, ok := p.create(without); ok && !holds(state, at.plain()) {
		r.Removed = append(r.Removed, at.plain())
	}
	return true
}

// holds reports a value for an argument in any block.
func holds(state cty.Value, name string) (found bool) {
	_ = cty.Walk(state, func(path cty.Path, v cty.Value) (bool, error) {
		if v.IsNull() || !v.IsKnown() {
			return false, nil
		}
		found = found || pathName(path) == name && (!v.Type().IsCollectionType() || v.LengthInt() != 0)
		return !found, nil
	})
	return found
}

// A world is a configuration and the state that a provider plans for it.
type world struct{ config, state cty.Value }

// accepted finds up to two values of an argument that the provider plans. The
// value that the check found itself comes last. It can be another one in each
// run, because some providers list the accepted values in a random order.
func (p *prober) accepted(attr *configschema.Attribute, first cty.Value, with func(any) cty.Value) (worlds []world) {
	typ := plainType(attr.Type)
	queue := []cty.Value{sampleType(typ, "example", 1), sampleType(typ, "example-2", 2)}
	if typ == cty.Bool {
		queue = append(queue, cty.False)
	}
	asked := false
	for i := 0; i < maxValues && len(worlds) < 2; i++ {
		if i == len(queue) {
			if first == cty.NilVal {
				break
			}
			queue, first = append(queue, first), cty.NilVal
		}
		if slices.ContainsFunc(queue[:i], queue[i].RawEquals) {
			continue
		}
		config := with(queue[i])
		problem := p.valid(config)
		if problem == "" {
			if state, ok := p.create(config); ok {
				worlds = append(worlds, world{config, state})
			}
			continue
		}
		if !asked { // The message can name accepted values.
			found := candidates(attr.Type, problem, 1)
			// Texts from the message come before the general ones, which have a fixed order.
			slices.SortFunc(found[:max(0, len(found)-len(plainTexts))], func(a, b cty.Value) int { return strings.Compare(a.GoString(), b.GoString()) })
			asked, queue = true, append(queue, found...)
		}
	}
	return worlds
}

// valid returns the first problem of a configuration.
func (p *prober) valid(config cty.Value) string {
	found, err := p.problems(config)
	if err != nil {
		return err.Error()
	}
	if len(found) != 0 {
		return found[0].String()
	}
	return ""
}

func (p *prober) problems(config cty.Value) ([]Problem, error) {
	if p.left--; p.left < 0 || p.crashes >= maxCrashes {
		return nil, errTooMany
	}
	found, err := p.Plugin.Validate(p.kind, config, p.typ)
	if err != nil {
		p.recover(err)
	}
	return found, err
}

// own looks for a configuration with an argument that the provider plans. Its
// requests, crashes and slow plans count like those of the other probes.
func (p *prober) own(base tree, path string) (tree, bool) {
	enough := p.left - maxOwn
	stopped := func() bool { return p.left <= max(0, enough) || p.crashes >= maxCrashes }
	return p.search(base, path, func() {}, func(config cty.Value) ([]Problem, error) {
		if stopped() {
			return nil, errTooMany
		}
		found, err := p.problems(config)
		for i := range found {
			found[i].Path = p.shape.named(found[i], p.legacy)
		}
		return found, err
	}, func(config cty.Value) ([]Problem, error) {
		planned, ok := p.ask(cty.NullVal(p.typ), config)
		if !ok && (len(planned.Problems) == 0 || networkMessage.MatchString(refusal(planned.Problems).Error())) {
			return nil, errTooMany // no answer about the configuration
		}
		return planned.Problems, nil
	})
}

func (p *prober) ask(prior, config cty.Value) (Planned, bool) {
	if p.left--; p.left < 0 || p.crashes >= maxCrashes {
		return Planned{}, false
	}
	started := time.Now()
	planned, err := p.Plugin.Plan(p.kind, prior, p.shape.proposed(prior, config), config, p.typ)
	if time.Since(started) > slowPlan {
		p.left = 0
	}
	if err != nil {
		p.recover(err)
		return Planned{}, false
	}
	return planned, len(planned.Problems) == 0
}

func (p *prober) recover(err error) {
	if errors.Is(err, errCrashed) {
		p.crashes++
		if p.Plugin.restart() != nil {
			p.crashes = maxCrashes
		}
	}
}

func (p *prober) create(config cty.Value) (state cty.Value, ok bool) {
	planned, ok := p.ask(cty.NullVal(p.typ), config)
	if !ok || planned.State.IsNull() {
		return cty.NilVal, false
	}
	return planned.settled(map[string]cty.Value{"id": cty.StringVal("example")}), true
}

// replaces asks if a change of one argument is itself the reason to replace the
// object. Next to any change, a provider can wait for its API to choose another
// argument, and name that one. This happens only if the state does not have it.
func (p *prober) replaces(name string, state, config cty.Value) bool {
	planned, ok := p.ask(state, config)
	return ok && slices.ContainsFunc(planned.Reasons, func(reason string) bool {
		return strings.HasPrefix(name+".", reason+".") || strings.HasPrefix(reason, name+".")
	})
}

func (p *prober) keeps(state, config cty.Value) bool {
	planned, ok := p.ask(state, config)
	return ok && !planned.Replace
}
