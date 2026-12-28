// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"errors"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/zclconf/go-cty/cty"
)

// A settled state is what the provider itself would store for a configuration.
// Its plan for them is empty, so another plan shows what Terraformer changed.
type settled struct {
	at            location
	config, state tree
}

const (
	maxPlans    = 3000
	maxVariants = 400
	maxCrashes  = 3
	stageSchema = "schema"
	stageBuilt  = "built"
	stageRead   = "decoded"
	stageValid  = "valid"
	stagePlan   = "planned"
	stageStable = "unchanged"
)

// Stages gives the reason for each stage that a type does not pass.
type Stages map[string]string

// stop gives the reason for a stage and all stages after it.
func (s Stages) stop(stage, reason string) {
	order := []string{stageSchema, stageBuilt, stageRead, stageValid, stagePlan, stageStable}
	for _, name := range order[slices.Index(order, stage):] {
		s[name] = reason
	}
}

// settle asks for the state of a configuration. An invented state lacks the
// defaults of the provider, which every plan would add. It also returns the
// change that the provider plans for its own state, if any.
func (s *subject) settle(config cty.Value) (state cty.Value, own change, err error) {
	planned, err := s.plan(cty.NullVal(s.typ), config)
	if err != nil {
		return cty.NilVal, own, err
	}
	if planned.State.IsNull() {
		return cty.NilVal, own, errors.New("the provider plans no object")
	}
	// Only the API knows the other values. Add them one by one, because the
	// provider can refuse an invented value, or two of them together.
	unknown := make(map[string]cty.Type)
	chosen := map[string]cty.Value{"id": cty.StringVal("example")}
	_ = cty.Walk(planned.State, func(path cty.Path, value cty.Value) (bool, error) {
		if name := pathName(path); !value.IsKnown() && name != "id" {
			unknown[name] = value.Type()
		}
		return value.IsKnown(), nil
	})
	fill := func() cty.Value {
		state, _ := cty.Transform(planned.State, func(path cty.Path, value cty.Value) (cty.Value, error) {
			if value.IsKnown() {
				return value, nil
			}
			if with, ok := chosen[pathName(path)]; ok && with.Type().Equals(value.Type()) {
				return with, nil
			}
			if typ := value.Type(); planned.Legacy && typ.IsCollectionType() {
				return emptyCollection(typ), nil // The old SDK plans to compute a missing one.
			}
			return cty.NullVal(value.Type()), nil
		})
		return state
	}
	state = fill()
	if own, err = s.change(state, config); err != nil || own.action != "" {
		return state, own, err
	}
	for _, name := range slices.Sorted(maps.Keys(unknown)) {
		values := []cty.Value{invented(unknown[name])}
		for i := 0; i < len(values); i++ {
			chosen[name] = values[i]
			next := fill()
			problem, err := s.objection(next, config)
			if errors.Is(err, errTooMany) {
				return state, own, nil // Without the other values it is a state, too.
			}
			if err != nil {
				return state, own, err
			}
			if problem == "" {
				state = next
				break
			}
			if delete(chosen, name); i == 0 {
				values = append(values, candidates(unknown[name], problem)...)
			}
		}
	}
	return state, own, nil
}

// objection tells why a provider would never return a state for a configuration.
func (s *subject) objection(state, config cty.Value) (string, error) {
	found, err := s.validate(s.shape.desired(state, false))
	if err != nil {
		return "", err
	}
	if len(found) != 0 {
		return found[0].String(), nil
	}
	own, err := s.change(state, config)
	var refused refusal
	if errors.As(err, &refused) && !networkMessage.MatchString(err.Error()) {
		return refused.Error(), nil
	}
	return own.String(), err
}

// invented stands for a value that only the API knows.
func invented(typ cty.Type) cty.Value {
	if typ.IsCollectionType() && !typ.ElementType().IsPrimitiveType() {
		return emptyCollection(typ)
	}
	return sampleType(typ, "example", 1)
}

func emptyCollection(typ cty.Type) cty.Value {
	switch {
	case typ.IsListType():
		return cty.ListValEmpty(typ.ElementType())
	case typ.IsSetType():
		return cty.SetValEmpty(typ.ElementType())
	default:
		return cty.MapValEmpty(typ.ElementType())
	}
}

// A refusal has the errors that a provider reports for a plan.
type refusal []Problem

func (r refusal) Error() string { return r[0].String() }

func (s *subject) plan(prior, config cty.Value) (Planned, error) {
	if s.plans--; s.plans < 0 {
		return Planned{}, errTooMany
	}
	planned, err := s.Plugin.Plan(s.kind, prior, s.shape.proposed(prior, config), config, s.typ)
	if err != nil {
		return Planned{}, s.crash("plan", err)
	}
	if len(planned.Problems) != 0 {
		return Planned{}, refusal(planned.Problems)
	}
	return planned, nil
}

// A change is what a plan does to a state.
type change struct {
	action string // empty for no change
	paths  []string
}

func (c change) String() string {
	if c.action == "" {
		return ""
	}
	return shorten(c.action + " " + strings.Join(c.paths, ", "))
}

func (s *subject) change(prior, config cty.Value) (change, error) {
	planned, err := s.plan(prior, config)
	if err != nil || planned.State.RawEquals(prior) {
		return change{}, err
	}
	c := change{action: "update"}
	if planned.Replace {
		c.action = "replace"
	}
	after, err := cty.Transform(planned.State, func(path cty.Path, value cty.Value) (cty.Value, error) {
		if value.IsKnown() {
			return value, nil
		}
		c.paths = append(c.paths, pathName(path))
		return cty.NullVal(value.Type()), nil
	})
	if err != nil {
		return change{}, err
	}
	found := differences("", prior, after)
	if planned.Legacy {
		// It also rewrites every unset value next to a real change.
		if changed := differences("", withoutZero(prior), withoutZero(after)); len(changed) != 0 {
			found = changed
		}
	}
	for _, d := range found {
		c.paths = append(c.paths, d.path)
	}
	slices.Sort(c.paths)
	c.paths = slices.Compact(c.paths)
	return c, nil
}

// withoutZero replaces the values that the old plugin SDK does not tell from null.
func withoutZero(state cty.Value) cty.Value {
	next, err := cty.Transform(state, func(_ cty.Path, value cty.Value) (cty.Value, error) {
		if !value.IsNull() && (emptyish(value) || value.RawEquals(cty.Zero) || value.RawEquals(cty.False)) {
			return cty.NullVal(value.Type()), nil
		}
		return value, nil
	})
	if err != nil {
		return state
	}
	return next
}

// pathName joins the attributes and map keys of a path.
func pathName(path cty.Path) string {
	var names []string
	for _, step := range path {
		switch step := step.(type) {
		case cty.GetAttrStep:
			names = append(names, step.Name)
		case cty.IndexStep:
			if step.Key.Type() == cty.String {
				names = append(names, step.Key.AsString())
			}
		}
	}
	return strings.Join(names, ".")
}

// plannable changes a valid configuration until the provider also plans it.
// Some providers check their arguments only then.
func (s *subject) plannable(base tree) tree {
	for _, last := range []bool{false, true} {
		s.calls, s.plans = baseCalls, baseCalls
		b := &builder{shape: s.shape, last: last, validate: func(config cty.Value) ([]Problem, error) {
			found, err := s.validate(config)
			if err != nil || len(found) != 0 {
				return found, err
			}
			_, err = s.plan(cty.NullVal(s.typ), config)
			var refused refusal
			if errors.As(err, &refused) && !networkMessage.MatchString(err.Error()) {
				return refused, nil
			}
			return nil, err
		}}
		t, found, err := b.repair(base)
		if err != nil {
			break
		}
		if len(found) == 0 {
			return t
		}
	}
	return base
}

const noConfiguration = "the check finds no valid configuration"

// settleAll looks for settled states of the base and of each optional block.
func (s *subject) settleAll(base tree) {
	if s.sample = base; base == nil {
		s.sample, s.unsettled = (&filler{budget: 2000}).fill(s.shape, 0), noConfiguration
		return
	}
	base = s.plannable(base)
	s.sample = base
	s.calls, s.blocks, s.plans = otherCalls/s.scale, maxBlocks/s.scale, maxPlans/s.scale
	crashes := 0
	s.eachBlock(base, func(t tree, at location) {
		root := len(at.parent) == 0
		if s.unsettled != "" || crashes >= maxCrashes {
			return
		}
		config := s.shape.value(t)
		state, own, err := s.settle(config)
		if errors.Is(err, errCrashed) {
			crashes++
		}
		switch {
		case err != nil && root:
			s.unsettled = reasonFor(err, "plans")
		case own.action != "" && root:
			s.unsettled = "the provider changes the state that it planned itself: " + own.String()
		case err != nil || own.action != "":
		default:
			after := s.shape.tree(state)
			if at.reaches(after) {
				s.settled = append(s.settled, settled{at, t, after})
			}
		}
	})
}

var (
	networkMessage = regexp.MustCompile(`(?i)dial (?:tcp|udp)|no such host|connection refused|network is unreachable|lookup [\w.-]+|deadline ?exceeded|i/o timeout|no EC2 IMDS role|request canceled`)
	ibmSummary     = regexp.MustCompile(`(?s)^--- id: \S+\s+summary: (.+?)\s+severity: `)
	unconfigured   = regexp.MustCompile(`(?i)unconfigured|not configured|meta is nil`)
)

// reasonFor turns an error into a text that does not depend on the run.
func reasonFor(err error, action string) string {
	switch text := err.Error(); {
	case networkMessage.MatchString(text):
		return "the provider asks its API while it " + action
	case errors.Is(err, errCrashed):
		return "the provider crashes while it " + action
	case unconfigured.MatchString(text):
		return "the provider needs a connection while it " + action
	case errors.Is(err, errTooMany):
		return text
	default:
		if match := ibmSummary.FindStringSubmatch(text); match != nil {
			text = match[1] // The rest has a random number.
		}
		return "the provider refuses a value while it " + action + ": " + shorten(text)
	}
}

// comparePlans plans the files of Terraformer for each settled state, and for
// the same state with an empty value in each unset argument. A provider reads
// many unset arguments as such values.
func (s *subject) comparePlans(gen generator, add adder, stages Stages) error {
	s.calls, s.plans = otherCalls/s.scale, maxPlans/s.scale
	variants := maxVariants / s.scale
	if s.unsettled != "" {
		s.comparePlan(gen, settled{}, s.sample, "", add, stages)
		return nil
	}
	for i, c := range s.settled {
		if i != 0 {
			stages = nil
		}
		if s.comparePlan(gen, c, c.state, "", add, stages) {
			continue // Each empty value would show the same change.
		}
		values := c.at.in(c.state)
		for _, name := range slices.Sorted(maps.Keys(c.at.shape.attributes)) {
			attr := c.at.shape.attributes[name]
			if !configurable(attr) || attr.WriteOnly || attr.NestedType != nil || attr.Type == cty.NilType || attr.Type == cty.DynamicPseudoType ||
				c.at.in(c.config)[name] != nil || len(c.at.parent) == 0 && name == "id" {
				continue
			}
			if variants--; variants < 0 {
				return errTooMany
			}
			empty := zeroOf(attr)
			if typ := plainType(attr.Type); typ.IsCollectionType() {
				empty = emptyCollection(typ)
			}
			if value, ok := values[name].(cty.Value); ok && value.RawEquals(empty) {
				continue
			}
			state := c.state.clone()
			c.at.in(state)[name] = empty
			at := c.at
			at.name = name
			s.comparePlan(gen, c, state, at.plain(), add, nil)
		}
	}
	return nil
}

// comparePlan reports a change that a configuration without it could avoid. The
// result tells if the settled state itself changes.
func (s *subject) comparePlan(gen generator, c settled, state tree, empty string, add adder, stages Stages) bool {
	stop := func(stage, reason string) {
		if stages != nil {
			stages.stop(stage, reason)
		}
	}
	before := s.state(state)
	out, err := gen(before)
	if err != nil {
		if errors.Is(err, errSkipped) {
			stop(stageBuilt, "the service does not import the generated object")
		} else {
			stop(stageBuilt, "Terraformer cannot convert the generated object")
		}
		return false // Reported by the round trip, or skipped.
	}
	prior, problems, err := s.Plugin.Upgrade(s.kind, out.instance.SchemaVersion, out.instance.Attributes, s.typ)
	if err != nil || len(problems) != 0 {
		stop(stageRead, "the provider does not read the state")
		return false // Reported by the round trip.
	}
	if empty == "" { // A hook can clear a value on purpose, such as a secret.
		for _, d := range differences("", before, prior) {
			add("state-value", d.path, d.kind)
		}
	}
	if s.unsettled == noConfiguration {
		stop(stageValid, s.unsettled)
		return false
	}
	config, err := s.decode(out.config)
	if err != nil {
		stop(stageValid, "the configuration is not valid")
		return false
	}
	refused, err := s.validate(config)
	if err != nil || len(refused) != 0 {
		stop(stageValid, "the provider does not accept the configuration")
		if empty == "" && err == nil {
			add("invalid", strings.Join(refused[0].Path, "."), refused[0].Message)
		}
		return false
	}
	if s.unsettled != "" {
		stop(stagePlan, s.unsettled)
		return false
	}
	found, err := s.change(prior, followReferences(config, prior))
	text := found.String()
	switch {
	case errors.Is(err, errCrashed):
		text = "the provider crashes"
	case err != nil:
		text = "the provider refuses to plan"
	case text == "":
		return false
	}
	if err != nil {
		stop(stagePlan, reasonFor(err, "plans"))
	}
	stop(stageStable, text)
	if empty == "" {
		add("plan", "", text)
		return true
	}
	// The API might never return this value, so look for a way to keep it.
	name := empty[strings.LastIndexByte(empty, '.')+1:]
	for _, value := range []any{nil, c.at.in(state)[name]} {
		own := c.config.clone()
		if value != nil {
			c.at.in(own)[name] = value
		}
		config := s.shape.value(own)
		if refused, err := s.validate(config); err != nil || len(refused) != 0 {
			continue
		}
		if other, err := s.change(prior, config); err != nil || other.action != "" {
			continue
		}
		switch {
		case value != nil && slices.Contains(found.paths, empty):
			add("default", empty, text) // It belongs into argument_defaults.json.
		case len(found.paths) != 0: // Many arguments can cause the same change.
			add("plan", found.paths[0], "an empty "+name+": "+text)
		default:
			add("plan", empty, text)
		}
		break
	}
	return false
}

// followReferences gives a reference to another object the value that it has in
// the state. An import writes one only if both are equal.
func followReferences(config, state cty.Value) cty.Value {
	if config.IsWhollyKnown() {
		return config
	}
	next, err := cty.Transform(config, func(path cty.Path, value cty.Value) (cty.Value, error) {
		if value.IsKnown() {
			return value, nil
		}
		if before, err := path.Apply(state); err == nil && before.Type().Equals(value.Type()) {
			return before, nil
		}
		return value, nil
	})
	if err != nil {
		return config
	}
	return next
}

// plain is the path without indexes.
func (l location) plain() string { return indexes.ReplaceAllString(l.path(), "") }

// reaches tells if a tree has the block of a location.
func (l location) reaches(t tree) bool {
	for i := 0; i < len(l.parent); i++ {
		switch child := t[l.parent[i]].(type) {
		case tree:
			t = child
		case []tree:
			i++
			index, _ := strconv.Atoi(l.parent[i])
			if index >= len(child) {
				return false
			}
			t = child[index]
		case map[string]tree:
			i++
			if t = child[l.parent[i]]; t == nil {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// tree is the inverse of value.
func (s shape) tree(value cty.Value) tree {
	out := make(tree)
	fields := value.AsValueMap()
	for name, attr := range s.attributes {
		switch field := fields[name]; {
		case field.IsNull():
		case attr.NestedType == nil || !configurable(attr):
			out[name] = field
		default:
			out[name] = nested{shape: shape{attributes: attr.NestedType.Attributes}, nesting: attr.NestedType.Nesting}.tree(field)
		}
	}
	for name, block := range s.blocks {
		if field := fields[name]; !field.IsNull() {
			out[name] = nested{shape: shapeOf(&block.Block), nesting: block.Nesting}.tree(field)
		}
	}
	return out
}

func (n nested) tree(value cty.Value) any {
	switch n.nesting {
	case configschema.NestingList, configschema.NestingSet:
		items := make([]tree, 0, value.LengthInt())
		for _, item := range value.AsValueSlice() {
			items = append(items, n.shape.tree(item))
		}
		return items
	case configschema.NestingMap:
		items := make(map[string]tree)
		for key, item := range value.AsValueMap() {
			items[key] = n.shape.tree(item)
		}
		return items
	default:
		return n.shape.tree(value)
	}
}
