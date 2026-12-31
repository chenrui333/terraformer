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

// A variant is a settled state, or one with an empty value in an unset argument.
// Providers read many unset arguments as such values.
type variant struct {
	path  string // of the block or the empty argument
	empty bool
	state tree
	// kept tells if any configuration keeps an empty value. There are only two:
	// with and without the argument.
	kept     verdict
	required bool // only the one with the argument does
}

type verdict int

const (
	unknown verdict = iota // The plugin crashed, asked its API or ran out of calls.
	refused                // The provider does not accept it.
	no                     // It plans a change.
	yes
)

const (
	maxPlans    = 3000
	maxVariants = 400
	maxWork     = 20000 // calls to compare all variants with one generator
	maxCrashes  = 3
	stageSchema = "schema"
	stageBuilt  = "built"
	stageRead   = "decoded"
	stageValid  = "valid"
	stagePlan   = "planned"
	stageStable = "unchanged"
	// untested starts each reason that does not blame Terraformer.
	untested = "untested: "
)

var stageOrder = []string{stageSchema, stageBuilt, stageRead, stageValid, stagePlan, stageStable}

// Stages gives the reason for each stage that a type does not pass. All variants
// count, and the worst one decides.
type Stages map[string]string

// stop records a reason for a stage and for all stages after it.
func (s Stages) stop(stage, reason string) {
	for _, name := range stageOrder[slices.Index(stageOrder, stage):] {
		s.worsen(name, reason)
	}
}

func (s Stages) worsen(stage, reason string) {
	if severity(reason) > severity(s[stage]) {
		s[stage] = reason
	}
}

func severity(reason string) int {
	switch {
	case reason == "":
		return 0
	case strings.HasPrefix(reason, untested):
		return 1
	case strings.HasPrefix(reason, "replace ") || strings.Contains(reason, ": replace "):
		return 3
	default:
		return 2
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
	state = planned.settled(chosen)
	if own, err = s.change(state, config); err != nil || own.action != "" {
		return state, own, err
	}
	for _, name := range slices.Sorted(maps.Keys(unknown)) {
		values := []cty.Value{invented(unknown[name])}
		for i := 0; i < len(values); i++ {
			chosen[name] = values[i]
			next := planned.settled(chosen)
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

// settled replaces the values that only an API knows with chosen ones or null.
func (planned Planned) settled(chosen map[string]cty.Value) cty.Value {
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
	if isRefusal(err) {
		return err.Error(), nil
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

// settleAll looks for settled states of the base and of each optional block, and
// remembers why it could not test the others.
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
		path := strings.TrimSuffix(at.plain(), ".")
		s.at(path, false)
		if s.unsettled != "" {
			return
		}
		if crashes >= maxCrashes {
			s.discard(path, stagePlan, "not tested after several crashes")
			return
		}
		state, own, err := s.settle(s.shape.value(t))
		if errors.Is(err, errCrashed) {
			crashes++
		}
		var reason string
		var after tree
		switch {
		case err != nil:
			reason = reasonFor(err, "plans")
		case own.action != "":
			reason = "the provider changes the state that it planned itself: " + own.String()
		default:
			if after = s.shape.tree(state); !at.reaches(after) {
				reason = "the provider does not keep the block"
			}
		}
		switch {
		case reason == "":
			s.settled = append(s.settled, settled{at, t, after})
		case path == "":
			s.unsettled = reason
		default:
			s.discard(path, stagePlan, reason)
		}
	}, func(path, reason string) { s.discard(path, stageValid, reason) })
	s.findVariants()
}

// A discarded variant proves nothing about its type.
type discarded struct{ path, stage, reason string }

func (s *subject) discard(path, stage, reason string) {
	s.discarded = append(s.discarded, discarded{path, stage, reason})
}

// findVariants asks which configurations keep each empty value. It does not
// involve Terraformer, so it also checks argument_defaults.json.
func (s *subject) findVariants() {
	s.calls, s.plans = otherCalls/s.scale, maxPlans/s.scale
	count := maxVariants / s.scale
	for _, c := range s.settled {
		s.variants = append(s.variants, variant{path: strings.TrimSuffix(c.at.plain(), "."), state: c.state})
		values := c.at.in(c.state)
		for _, name := range slices.Sorted(maps.Keys(c.at.shape.attributes)) {
			attr := c.at.shape.attributes[name]
			if !configurable(attr) || attr.WriteOnly || attr.NestedType != nil || attr.Type == cty.NilType || attr.Type == cty.DynamicPseudoType ||
				c.at.in(c.config)[name] != nil || len(c.at.parent) == 0 && name == "id" {
				continue
			}
			empty := zeroOf(attr)
			if typ := plainType(attr.Type); typ.IsCollectionType() {
				empty = emptyCollection(typ)
			}
			if value, ok := values[name].(cty.Value); ok && value.RawEquals(empty) {
				continue
			}
			at := c.at
			at.name = name
			if count--; count < 0 {
				s.discard(at.plain(), stagePlan, errTooMany.Error())
				continue
			}
			state := c.state.clone()
			c.at.in(state)[name] = empty
			with := c.config.clone()
			c.at.in(with)[name] = empty
			before := s.state(state)
			s.at(at.plain(), true)
			omitted, paths := s.keeps(before, s.shape.value(c.config))
			written, _ := s.keeps(before, s.shape.value(with))
			v := variant{path: at.plain(), empty: true, state: state, kept: max(omitted, written)}
			if v.kept != yes && (omitted == unknown || written == unknown) {
				v.kept = unknown
			}
			// An import writes each zero and false anyway.
			dropped := attr.Type != cty.Bool && attr.Type != cty.Number
			v.required = dropped && s.legacy && !attr.Required && omitted == no && written == yes && slices.Contains(paths, v.path)
			s.variants = append(s.variants, v)
		}
	}
}

// keeps tells if the provider accepts a configuration and plans no change.
func (s *subject) keeps(prior, config cty.Value) (verdict, []string) {
	problems, err := s.validate(config)
	if err != nil {
		return unknown, nil
	}
	if len(problems) != 0 {
		return refused, nil
	}
	found, err := s.change(prior, config)
	switch {
	case isRefusal(err):
		return refused, nil
	case err != nil:
		return unknown, nil
	case found.action != "":
		return no, found.paths
	}
	return yes, nil
}

// isRefusal tells a decision of the provider from a missing API or a crash.
func isRefusal(err error) bool {
	var refused refusal
	return errors.As(err, &refused) && !networkMessage.MatchString(err.Error()) && !unconfigured.MatchString(err.Error())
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

// comparison collects what one generator does with all variants.
type comparison struct {
	add      adder
	stages   Stages
	unproven map[string]string // path of a variant -> reason
	unkept   []string          // empty values that no configuration keeps
	first    string            // what is wrong without any optional block
	last     string            // what is wrong without an empty value
}

func newComparison(add adder) *comparison {
	return &comparison{add: add, stages: make(Stages), unproven: make(map[string]string)}
}

func label(path string, empty bool) string {
	switch {
	case path == "":
		return ""
	case empty:
		return "with an empty " + path + ": "
	default:
		return "with " + path + ": "
	}
}

func (c *comparison) untested(path, text, stage, reason string) {
	c.unproven[path] = reason
	c.stages.stop(stage, untested+text+reason)
}

// comparePlans plans the files of Terraformer for each variant.
func (s *subject) comparePlans(gen generator, c *comparison) {
	s.calls, s.plans = otherCalls/s.scale, maxPlans/s.scale
	for _, d := range s.discarded {
		c.untested(d.path, label(d.path, false), d.stage, d.reason)
	}
	if s.unsettled != "" {
		s.comparePlan(gen, variant{state: s.sample}, c)
		return
	}
	limit := s.Plugin.work.Load() + int64(maxWork/s.scale)
	for _, v := range s.variants {
		if s.Plugin.work.Load() > limit {
			c.untested(v.path, label(v.path, v.empty), stageBuilt, errTooMany.Error())
			continue
		}
		s.comparePlan(gen, v, c)
	}
}

func (s *subject) comparePlan(gen generator, v variant, c *comparison) {
	text := label(v.path, v.empty)
	s.at(v.path, v.empty)
	unproven := func(stage, reason string) { c.untested(v.path, text, stage, reason) }
	// fail records a fault of Terraformer.
	fail := func(stage, reason, check, path string) {
		c.stages.stop(stage, text+reason)
		known := c.first // Each block and each empty value would show the same.
		if v.empty {
			known = c.last
		} else {
			c.last = reason
		}
		if v.path == "" {
			c.first = reason
		} else if reason == known {
			return
		}
		c.add(check, path, text+reason)
	}
	// reject does so if the provider accepts any configuration for the value.
	reject := func(stage, reason, check, path string) {
		switch {
		case v.empty && v.kept == unknown:
			unproven(stage, "no other configuration could be tested")
		case v.empty && v.kept == refused:
			unproven(stage, "the provider accepts no configuration")
		default:
			fail(stage, reason, check, path)
		}
	}
	// drift does so if another configuration has no change.
	drift := func(reason, check, path string) {
		if v.empty && (v.kept == no || v.kept == refused) {
			c.unkept = append(c.unkept, v.path)
			return
		}
		reject(stageStable, reason, check, path)
	}
	if !v.empty {
		c.last = ""
	}
	before := s.state(v.state)
	out, err := gen(before)
	if errors.Is(err, errSkipped) {
		unproven(stageBuilt, "the service does not import the generated object")
		return
	}
	if err != nil {
		fail(stageBuilt, "Terraformer cannot convert the object", "output", v.path)
		return
	}
	prior, problems, err := s.Plugin.Upgrade(s.kind, out.instance.SchemaVersion, out.instance.Attributes, s.typ)
	if errors.Is(err, errCrashed) {
		_ = s.crash("upgrade", err)
		unproven(stageRead, reasonFor(err, "reads the state"))
		return
	}
	if err != nil || len(problems) != 0 {
		fail(stageRead, "the provider does not read the state", "state", v.path)
		return
	}
	if !v.empty { // A hook can clear a value on purpose, such as a secret.
		for _, d := range differences("", before, prior) {
			c.add("state-value", d.path, d.kind)
		}
	}
	if s.unsettled == noConfiguration {
		unproven(stageValid, s.unsettled)
		return
	}
	config, err := s.decode(out.config)
	if err != nil {
		fail(stageValid, "the configuration is not valid", "invalid", v.path)
		return
	}
	problems, err = s.validate(config)
	if err != nil {
		unproven(stageValid, reasonFor(err, "validates"))
		return
	}
	if len(problems) != 0 {
		path := v.path
		if !v.empty && len(problems[0].Path) != 0 {
			path = strings.Join(problems[0].Path, ".")
		}
		reject(stageValid, "the provider does not accept the configuration: "+messageOf(problems[0]), "invalid", path)
		return
	}
	if s.unsettled != "" {
		unproven(stagePlan, s.unsettled)
		return
	}
	if !config.IsWhollyKnown() {
		unproven(stagePlan, "the configuration refers to another object")
		return
	}
	found, err := s.change(prior, config)
	switch {
	case isRefusal(err):
		reject(stagePlan, "the provider refuses to plan", "plan", v.path)
	case errors.Is(err, errCrashed) && v.kept == yes && v.empty:
		fail(stagePlan, "the provider crashes", "plan", v.path)
	case err != nil:
		unproven(stagePlan, reasonFor(err, "plans"))
	case found.action == "":
	case !v.empty:
		drift(found.String(), "plan", v.path)
	case v.required:
		drift(found.String(), "default", v.path) // It belongs into argument_defaults.json.
	default: // Many arguments can cause the same change.
		drift(found.String(), "plan", append(found.paths, v.path)[0])
	}
}

func messageOf(p Problem) string {
	message, _, _ := strings.Cut(p.Message, ": ")
	return message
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
