// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/hashicorp/hcl/v2/hcldec"
	"github.com/zclconf/go-cty/cty"
)

// Checker checks the resource types of one provider.
type Checker struct {
	Plugin   *Plugin
	Provider string
	// Services returns new generators. Their hooks change what the shared code
	// writes after a refresh.
	Services func() map[string]terraformutils.ServiceGenerator
	// Owners names the services that import a type.
	Owners map[string][]string
	// AllowEmpty has the rules that discovery adds for empty values.
	AllowEmpty map[string][]string
	// Seeded has the types whose configuration depends on their discovery, which
	// this check does not run.
	Seeded map[string]bool
}

// Finding is a difference between Terraformer and a provider. Its path has no
// indexes.
type Finding struct {
	Check  string `json:"check"`
	Path   string `json:"path,omitempty"`
	Detail string `json:"detail"`
}

func (f Finding) key() string { return f.Check + " " + f.Path }

// Result is the outcome for one type.
type Result struct {
	Type     string    `json:"type"`
	Findings []Finding `json:"findings,omitempty"`
	// Untested explains which parts could not run. Each one needs a decision.
	Untested []Finding `json:"untested,omitempty"`
	// Stages has no entry for a stage that the type passes.
	Stages Stages `json:"stages"`
	// Variants explains which blocks and empty values the stages do not prove.
	Variants []Finding `json:"variants,omitempty"`
	// Crashes lists each call that stopped the plugin. Another reason can hide
	// one in the stages.
	Crashes []string `json:"crashes,omitempty"`
	// Unkept lists empty values that no configuration keeps.
	Unkept []string `json:"unkept,omitempty"`
	// Defaults lists arguments whose empty value a configuration has to have.
	Defaults []string `json:"defaults,omitempty"`
	// Exclusive lists arguments that the provider does not accept together.
	// Only its source tells if a read returns more than one of them.
	Exclusive []string `json:"exclusive,omitempty"`
	// Rejected lists optional arguments whose empty value the provider does not
	// accept. Terraformer has to leave them out.
	Rejected []string `json:"rejected,omitempty"`
	// Replaces has what the upgrade review needs. It is no finding.
	Replaces Replaces `json:"replaces"`
}

// subject is a type under test.
type subject struct {
	*Checker
	kind   string
	block  *configschema.Block
	spec   hcldec.Spec
	shape  shape
	typ    cty.Type
	legacy bool
	scale  int
	calls  int // left for this type
	blocks int // left for this type
	plans  int // left for this type
	// settled has the states to plan, unless unsettled explains why there are none.
	settled   []settled
	unsettled string
	variants  []variant
	discarded []discarded
	sample    tree // the state for the stages before a plan
	// crashed has an error for each method that stopped the plugin.
	crashed map[string]string
	where   string          // the variant that is being tested
	crashes map[string]bool // each method and variant that stopped the plugin
}

// A type can have thousands of combinations. Count calls instead of time, so
// that a slow machine tests the same ones. Each call for a large schema is
// slow, so such a type gets fewer of them.
const (
	baseCalls  = 600
	otherCalls = 3000
	maxBlocks  = 150
	largeType  = 2000 // arguments
)

func (s shape) size() int {
	n := len(s.attributes)
	for _, child := range s.children() {
		n += child.size()
	}
	return n
}

var errTooMany = errors.New("too many combinations")

type generator func(cty.Value) (output, error)

// Check compares a type in every way that its provider allows.
func (c *Checker) Check(kind string) Result {
	result := Result{Type: kind, Stages: make(Stages)}
	schema := c.Plugin.Schema()
	block := schema.ResourceTypes[kind].Block
	if block == nil {
		result.Findings = []Finding{{Check: "schema", Detail: "the provider does not have this type"}}
		result.Stages.stop(stageSchema, "the provider does not have this type")
		return result
	}
	s := &subject{Checker: c, kind: kind, block: block, shape: shapeOf(block), typ: plainType(schema.ResourceType(block)), legacy: legacySDK(block), crashes: make(map[string]bool)}
	plain := func(state cty.Value) (output, error) {
		return generate(c.Plugin.Wrapper(), c.Provider, kind, state, c.AllowEmpty[kind], nil)
	}
	s.scale = 1 + s.shape.size()/largeType
	base, reason := s.base()
	if reason != "" {
		result.untested("configuration", "no valid configuration: "+reason)
	}
	s.settleAll(base)
	for _, v := range s.variants {
		if v.required && !slices.Contains(result.Defaults, v.path) {
			result.Defaults = append(result.Defaults, v.path)
		}
	}
	slices.Sort(result.Defaults)
	result.Findings = s.compare(plain, base, &result, &result)
	s.calls = 1
	result.Exclusive = s.exclusive()
	if c.Services != nil {
		s.runServices(base, &result)
	}
	if c.Seeded[kind] {
		result.Stages.stop(stageBuilt, untested+"discovery decides about some arguments, and it does not run here")
	}
	for _, method := range slices.Sorted(maps.Keys(s.crashed)) {
		result.Findings = append(result.Findings, Finding{"crash", method, shorten(s.crashed[method])})
	}
	result.Crashes = slices.Sorted(maps.Keys(s.crashes))
	result.Replaces = s.replacements() // last, so that it cannot change the rest
	return result
}

func (r *Result) untested(part, detail string) {
	r.Untested = append(r.Untested, Finding{"untested", part, shorten(detail)})
}

// runServices repeats the comparison with the hooks of each service that owns
// the type, because this is what an import writes. A hook can correct a finding
// of the shared code. It can also leave out values on purpose, such as secrets,
// so a missing value counts only if the shared code loses it, too.
func (s *subject) runServices(base tree, result *Result) {
	services := s.Services()
	owners := slices.DeleteFunc(slices.Clone(s.Owners[s.kind]), func(name string) bool { return services[name] == nil })
	if len(owners) == 0 {
		result.untested("service", "the guide does not name a service that imports this type")
		result.Stages.stop(stageBuilt, untested+"no hook of a service runs")
		return
	}
	plain := make(map[string]bool)
	for _, f := range result.Findings {
		plain[f.key()] = true
	}
	var found []Finding
	final := Result{Stages: make(Stages)} // An import passes only what each service passes.
	for _, name := range owners {
		terraformutils.ConfigureService(services[name], name, false, s.Provider)
		services[name].SetArgs(map[string]any{"region": "us-east-1", "profile": ""})
		run := &serviceRun{subject: s, service: services[name]}
		var reached Result
		after := s.compare(run.generate, base, nil, &reached)
		if run.imported == 0 {
			// The findings of the shared code stay, but its successes prove nothing.
			result.untested("service", name+" imports none of the synthetic objects: "+run.refusal)
			after = result.Findings
		}
		final.merge(reached)
		for _, f := range after {
			if plain[f.key()] || !slices.Contains([]string{"value", "state-value"}, f.Check) {
				found = append(found, f)
			}
		}
		if run.crash != "" {
			found = append(found, Finding{"hook", name, shorten(run.crash)})
		}
	}
	slices.SortStableFunc(found, func(a, b Finding) int {
		return cmp.Or(strings.Compare(a.key(), b.key()), severity(b.Detail)-severity(a.Detail))
	})
	result.Findings = slices.CompactFunc(found, func(a, b Finding) bool { return a.key() == b.key() })
	result.Stages, result.Variants, result.Unkept = final.Stages, final.Variants, final.Unkept
}

// merge adds what another service proves less.
func (r *Result) merge(other Result) {
	for stage, reason := range other.Stages {
		r.Stages.worsen(stage, reason)
	}
	r.Variants = append(r.Variants, other.Variants...)
	slices.SortStableFunc(r.Variants, func(a, b Finding) int { return strings.Compare(a.key(), b.key()) })
	r.Variants = slices.CompactFunc(r.Variants, func(a, b Finding) bool { return a.key() == b.key() })
	r.Unkept = append(r.Unkept, other.Unkept...)
	slices.Sort(r.Unkept)
	r.Unkept = slices.Compact(r.Unkept)
}

// A serviceRun passes states through the hooks of one service.
type serviceRun struct {
	*subject
	service  terraformutils.ServiceGenerator
	imported int
	refusal  string // the last reason not to import an object
	crash    string
	waiting  bool
}

func (r *serviceRun) generate(state cty.Value) (output, error) {
	if r.waiting {
		return output{}, errSkipped
	}
	type answer struct {
		output
		err error
	}
	done := make(chan answer, 1)
	go func() {
		out, err := generate(r.Plugin.Wrapper(), r.Provider, r.kind, state, r.AllowEmpty[r.kind], r.service)
		done <- answer{out, err}
	}()
	select {
	case got := <-done:
		switch {
		case got.err == nil:
			r.imported++
		case errors.Is(got.err, errHookCrashed):
			r.crash = got.err.Error()
			return output{}, errSkipped // Reported once.
		case errors.Is(got.err, errSkipped):
			r.refusal = got.err.Error()
		}
		return got.output, got.err
	case <-time.After(20 * time.Second):
		r.waiting, r.refusal = true, "its hook waits for an API"
		return output{}, errSkipped
	}
}

// legacySDK tells the old plugin SDK, which adds an ID that a configuration
// could set, from the plugin framework.
func legacySDK(block *configschema.Block) bool {
	id := block.Attributes["id"]
	return id != nil && id.Optional && id.Computed
}

func (s *subject) state(t tree) cty.Value {
	t = t.clone()
	if id := s.block.Attributes["id"]; id != nil && id.Type == cty.String {
		t["id"] = cty.StringVal("example")
	}
	return s.shape.value(t)
}

func (s *subject) validate(config cty.Value) ([]Problem, error) {
	if s.calls--; s.calls < 0 {
		return nil, errTooMany
	}
	found, err := s.Plugin.Validate(s.kind, config, s.typ)
	if errors.Is(err, errCrashed) && s.Plugin.restart() == nil {
		found, err = s.Plugin.Validate(s.kind, config, s.typ) // The last plan can crash the plugin later.
	}
	if err != nil {
		return nil, s.crash("validate", err)
	}
	for i := range found {
		found[i].Path = s.shape.named(found[i], s.legacy)
	}
	slices.SortStableFunc(found, func(a, b Problem) int { return strings.Compare(a.String(), b.String()) })
	return found, nil
}

// crash starts the plugin again if it stopped. A later part must not hide it.
func (s *subject) crash(method string, err error) error {
	if errors.Is(err, errCrashed) && !networkMessage.MatchString(err.Error()) {
		s.crashes[strings.TrimSpace(method+" "+s.where)] = true
	}
	if errors.Is(err, errCrashed) && method != "plan" { // The stages explain that one.
		if s.crashed == nil {
			s.crashed = make(map[string]string)
		}
		s.crashed[method] = err.Error()
	}
	return errors.Join(err, s.Plugin.restart())
}

func (s *subject) at(path string, empty bool) { s.where = strings.TrimSuffix(label(path, empty), ": ") }

// base finds a configuration that the provider accepts.
func (s *subject) base() (tree, string) {
	var reason string
	// The first of several alternatives can be a dead end, so try the last, too.
	for _, last := range []bool{false, true} {
		s.calls = baseCalls
		b := &builder{shape: s.shape, validate: s.validate, last: last}
		t, found, err := b.repair(s.shape.minimal())
		switch {
		case err == nil && len(found) == 0:
			return t, ""
		case reason != "":
		case err != nil:
			reason = err.Error()
		default:
			reason = shorten(found[0].String())
		}
	}
	return nil, reason
}

// compare returns findings and puts the stages into reached. Only the first call
// for a type has a result to explain what could not be tested.
func (s *subject) compare(gen generator, base tree, result, reached *Result) []Finding {
	s.calls, s.blocks = otherCalls/s.scale, maxBlocks/s.scale
	s.at("", false)
	found := make(map[string]Finding)
	add := func(check, path, detail string) {
		f := Finding{check, path, shorten(detail)}
		if old, ok := found[f.key()]; !ok || severity(f.Detail) > severity(old.Detail) {
			found[f.key()] = f
		}
	}
	s.roundTrip(gen, add)
	if base != nil {
		if found, _ := s.verdict(gen, s.state(base)); len(found) != 0 {
			add("invalid", strings.Join(found[0].Path, "."), found[0].Message)
		} else {
			s.emptyValues(gen, base, add, result)
		}
	}
	if (s.calls < 0 || s.blocks < 0) && result != nil {
		result.untested("combinations", "some nested blocks: "+errTooMany.Error())
	}
	c := newComparison(add)
	s.comparePlans(gen, c)
	reached.Stages, reached.Unkept = c.stages, c.unkept
	for path, reason := range c.unproven {
		reached.Variants = append(reached.Variants, Finding{"variant", path, shorten(reason)})
	}
	slices.SortFunc(reached.Variants, func(a, b Finding) int { return strings.Compare(a.key(), b.key()) })
	return slices.SortedFunc(maps.Values(found), func(a, b Finding) int { return strings.Compare(a.key(), b.key()) })
}

type adder func(check, path, detail string)

// roundTrip compares the configuration and the state with the value they hold.
func (s *subject) roundTrip(gen generator, add adder) {
	s.Plugin.lenient.Store(true)
	defer s.Plugin.lenient.Store(false)
	fillers := []*filler{{}, {suffix: " ${name} %{if}\n<<\""}, {empty: true}, {sparse: true}}
	if s.typ.HasDynamicTypes() {
		for _, dynamic := range []cty.Value{
			cty.True, cty.NumberIntVal(3), cty.TupleVal([]cty.Value{cty.StringVal("a"), cty.NumberIntVal(1)}),
			cty.ObjectVal(map[string]cty.Value{"a": cty.StringVal("b"), "c": cty.False}),
		} {
			fillers = append(fillers, &filler{dynamic: dynamic})
		}
	}
	for _, f := range fillers {
		f.budget = 2000
		state := s.state(f.fill(s.shape, 0))
		out, err := gen(state)
		if errors.Is(err, errSkipped) {
			continue
		}
		if err != nil {
			add("output", "", err.Error())
			continue
		}
		s.readState(out, state, add)
		config, err := s.decode(out.config)
		if err != nil {
			add("config", messagePath(err.Error()), err.Error())
			continue
		}
		want, got := s.shape.desired(state, s.legacy), s.shape.desired(config, s.legacy)
		for _, d := range differences("", want, got) {
			if d.path != "id" { // Terraformer never writes it.
				add("value", d.path, d.kind)
			}
		}
	}
}

func (s *subject) readState(out output, state cty.Value, add adder) {
	if out.instance.Attributes == nil {
		add("state", "", "the state has no typed attributes")
		return
	}
	value, found, err := s.Plugin.Upgrade(s.kind, out.instance.SchemaVersion, out.instance.Attributes, s.typ)
	switch {
	case errors.Is(err, errCrashed):
		_ = s.crash("upgrade", err)
	case err != nil:
		add("state", "", err.Error())
	case len(found) != 0:
		add("state", strings.Join(found[0].Path, "."), found[0].Message)
	default:
		for _, d := range differences("", state, value) {
			add("state-value", d.path, d.kind)
		}
		if err := checkSensitivePaths(out.instance, value); err != nil {
			add("state", "", err.Error())
		}
	}
}

// verdict validates what gen writes for a state.
func (s *subject) verdict(gen generator, state cty.Value) ([]Problem, cty.Value) {
	out, err := gen(state)
	if err != nil {
		return nil, cty.NilVal // Reported by the round trip, or skipped.
	}
	config, err := s.decode(out.config)
	if err != nil {
		return []Problem{{Message: err.Error()}}, cty.NilVal
	}
	found, err := s.validate(config)
	if err != nil {
		return nil, cty.NilVal
	}
	return found, config
}

// emptyValues gives each argument an empty value in turn. A provider reads many
// unset arguments as such values. Terraformer has to write those that the
// provider accepts, and to leave out the others.
func (s *subject) emptyValues(gen generator, base tree, add adder, result *Result) {
	s.eachBlock(base, func(t tree, at location) {
		single := false
		for _, name := range slices.Sorted(maps.Keys(at.shape.attributes)) {
			attr := at.shape.attributes[name]
			set := at.in(t)[name] != nil
			if !configurable(attr) || set && !attr.Required || attr.NestedType != nil && (set || !canBeEmpty(attr.NestedType)) || attr.Type == cty.DynamicPseudoType || attr.WriteOnly || len(at.parent) == 0 && name == "id" {
				continue
			}
			next := t.clone()
			if attr.NestedType != nil {
				at.in(next)[name] = tree{}
			} else {
				at.in(next)[name] = zeroOf(attr)
			}
			l := at
			l.name = name
			path := indexes.ReplaceAllString(l.path(), "")
			state := s.state(next)
			refused, err := s.validate(s.shape.desired(state, false))
			if err != nil || attr.Required && len(refused) != 0 {
				continue
			}
			if len(refused) != 0 && result != nil && !slices.Contains(result.Rejected, path) {
				result.Rejected = append(result.Rejected, path)
			}
			found, config := s.verdict(gen, state)
			switch {
			case len(found) != 0:
				single = true
				add("zero", path, found[0].Message)
			case config == cty.NilVal || len(refused) != 0:
			default:
				for _, d := range differences("", s.shape.desired(state, s.legacy), s.shape.desired(config, s.legacy)) {
					if d.path != "id" {
						add("value", d.path, d.kind)
					}
				}
			}
		}
		s.emptyFields(gen, t, at, add)
		if single || !s.legacy {
			return
		}
		all := t.clone()
		for name, attr := range at.shape.attributes {
			if at.in(t)[name] == nil && attr.Optional && attr.NestedType == nil && !attr.WriteOnly && attr.Type.IsPrimitiveType() && (len(at.parent) != 0 || name != "id") {
				at.in(all)[name] = zeroOf(attr)
			}
		}
		if found, _ := s.verdict(gen, s.state(all)); len(found) != 0 {
			add("zero", indexes.ReplaceAllString(strings.Join(at.parent, "."), ""), "unset arguments together: "+found[0].String())
		}
	}, func(string, string) {})
	if result != nil {
		slices.Sort(result.Rejected)
	}
}

// emptyFields does the same for objects that are values of an argument. The
// check cannot find valid objects, so it compares an empty field with an unset one.
func (s *subject) emptyFields(gen generator, t tree, at location, add adder) {
	for _, name := range slices.Sorted(maps.Keys(at.shape.attributes)) {
		attr := at.shape.attributes[name]
		if !configurable(attr) || attr.NestedType != nil || attr.WriteOnly || attr.Type == cty.NilType {
			continue
		}
		typ := plainType(attr.Type)
		if !typ.IsListType() && !typ.IsSetType() || !typ.ElementType().IsObjectType() {
			continue
		}
		fields := typ.ElementType().AttributeTypes()
		with := func(field string, value cty.Value) cty.Value {
			object := make(map[string]cty.Value, len(fields))
			for other, fieldType := range fields {
				object[other] = sampleType(fieldType, "example", 1)
			}
			object[field] = value
			next := t.clone()
			if items := []cty.Value{cty.ObjectVal(object)}; typ.IsSetType() {
				at.in(next)[name] = cty.SetVal(items)
			} else {
				at.in(next)[name] = cty.ListVal(items)
			}
			return s.state(next)
		}
		for _, field := range slices.Sorted(maps.Keys(fields)) {
			unset, err := s.validate(s.shape.desired(with(field, cty.NullVal(fields[field])), false))
			if err != nil {
				return
			}
			empty := (&filler{empty: true}).value(fields[field])
			if found, _ := s.verdict(gen, with(field, empty)); len(found) > len(unset) {
				l := at
				l.name = name
				add("zero", indexes.ReplaceAllString(l.path(), "")+"."+field, found[0].Message)
			}
		}
	}
}

// eachBlock adds each optional block to the base and visits the configurations
// that the provider accepts, starting with the base itself. It reports each block
// that it could not visit.
func (s *subject) eachBlock(base tree, visit func(tree, location), skip func(path, reason string)) {
	visit(base, location{shape: s.shape})
	type entry struct {
		tree   tree
		parent []string
		shape  shape
	}
	queue := []entry{{base, nil, s.shape}}
	for len(queue) != 0 {
		current := queue[0]
		queue = queue[1:]
		kids := current.shape.children()
		for _, name := range slices.Sorted(maps.Keys(kids)) {
			child := kids[name]
			if name == "timeouts" {
				continue
			}
			at := location{parent: current.parent, shape: current.shape, name: name}
			if s.blocks--; s.blocks < 0 {
				skip(at.plain(), errTooMany.Error())
				continue
			}
			t := current.tree
			s.at(at.plain(), false)
			if at.in(t)[name] == nil {
				t = t.clone()
				at.in(t)[name] = child.minimal()
				b := &builder{shape: s.shape, validate: s.validate, fixed: indexes.ReplaceAllString(at.path(), "")}
				repaired, found, err := b.repair(t)
				if err != nil {
					skip(at.plain(), reasonFor(err, "validates"))
					continue
				}
				if len(found) != 0 {
					skip(at.plain(), noConfiguration)
					continue
				}
				t = repaired
			}
			parent := append(slices.Clip(current.parent), name)
			switch value := at.in(t)[name].(type) {
			case []tree:
				if len(value) == 0 {
					continue
				}
				parent = append(parent, "0")
			case map[string]tree:
				parent = append(parent, "example")
			case nil:
				continue
			}
			visit(t, location{parent: parent, shape: child.shape})
			queue = append(queue, entry{t, parent, child.shape})
		}
	}
}

// canBeEmpty tells if an API can return the object without any value.
func canBeEmpty(object *configschema.Object) bool {
	if object.Nesting != configschema.NestingSingle {
		return false
	}
	for _, attr := range object.Attributes {
		if attr.Required {
			return false
		}
	}
	return true
}

func zeroOf(attr *configschema.Attribute) cty.Value {
	return (&filler{empty: true}).value(plainType(attr.Type))
}

// proposed merges computed values of the prior state into a configuration,
// like Terraform does before it asks for a plan.
func (s shape) proposed(prior, config cty.Value) cty.Value {
	if prior.IsNull() || config.IsNull() {
		return config
	}
	old, fields := prior.AsValueMap(), config.AsValueMap()
	for name, attr := range s.attributes {
		switch {
		case attr.Computed && fields[name].IsNull():
			fields[name] = old[name]
		case attr.NestedType != nil:
			fields[name] = proposedItems(shape{attributes: attr.NestedType.Attributes}, old[name], fields[name])
		}
	}
	for name, block := range s.blocks {
		fields[name] = proposedItems(shapeOf(&block.Block), old[name], fields[name])
	}
	return cty.ObjectVal(fields)
}

func proposedItems(s shape, prior, config cty.Value) cty.Value {
	if prior.IsNull() || config.IsNull() {
		return config
	}
	if config.Type().IsObjectType() && !isObjectMap(config, s) {
		return s.proposed(prior, config)
	}
	if config.Type().IsMapType() || config.Type().IsObjectType() {
		old := prior.AsValueMap()
		items := config.AsValueMap()
		for key := range items {
			if before, ok := old[key]; ok {
				items[key] = s.proposed(before, items[key])
			}
		}
		if len(items) == 0 || config.Type().IsObjectType() {
			return config
		}
		return cty.MapVal(items)
	}
	left := prior.AsValueSlice()
	i := -1
	return rebuild(config, func(item cty.Value) cty.Value {
		i++
		if !config.Type().IsSetType() {
			if i < len(left) {
				return s.proposed(left[i], item)
			}
			return item
		}
		for _, before := range left {
			if s.desired(before, false).RawEquals(s.desired(item, false)) {
				return before
			}
		}
		return item
	})
}

var exclusiveMessage = regexp.MustCompile(`(?i)conflict|only one of|cannot be (?:specified|set|configured|used)|mutually exclusive|invalid attribute combination|exactly one`)

// exclusive sets every argument at once and collects the complaints.
func (s *subject) exclusive() []string {
	f := &filler{budget: 2000}
	found, err := s.validate(s.shape.desired(s.state(f.fill(s.shape, 0)), false))
	if err != nil {
		return nil
	}
	var out []string
	for _, problem := range found {
		if exclusiveMessage.MatchString(problem.Message) {
			problem.Path = slices.DeleteFunc(problem.Path, isIndex)
			if len(problem.Path) == 1 {
				if attr := s.block.Attributes[problem.Path[0]]; attr != nil && attr.Computed {
					problem.Path[0] += " (computed)"
				}
			}
			out = append(out, shorten(problem.String()))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

var messageName = regexp.MustCompile(`"([a-z][a-z0-9_]*)"`)

// messagePath lists all arguments that a message names, so that a new one needs
// a decision of its own.
func messagePath(message string) string {
	var names []string
	for _, match := range messageName.FindAllStringSubmatch(message, -1) {
		names = append(names, match[1])
	}
	slices.Sort(names)
	return strings.Join(slices.Compact(names), ",")
}

func shorten(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > 300 {
		text = strings.ToValidUTF8(text[:300], "") + "..."
	}
	return text
}

// String describes a result on one line for each finding.
func (r Result) String() string {
	var b strings.Builder
	for _, f := range r.Findings {
		fmt.Fprintf(&b, "%s: %s %s: %s\n", r.Type, f.Check, f.Path, f.Detail)
	}
	return b.String()
}
