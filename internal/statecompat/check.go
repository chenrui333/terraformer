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
	// Discovery has what discovery adds to each type. The check does not run it.
	Discovery Discovery
	// ImportID returns the ID that an import gives to an object, if a hook
	// compares it with the attributes. It can be nil.
	ImportID func(kind string, attributes []byte) string
}

// Finding is a difference between Terraformer and a provider. Its path has no
// indexes.
type Finding struct {
	Check  string `json:"check"`
	Path   string `json:"path,omitempty"`
	Detail string `json:"detail"`
	Cause  string `json:"cause,omitempty"` // of an untested variant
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
	// Causes explains why the type is not planned. The first one belongs to the
	// reason in the stages.
	Causes []string `json:"causes,omitempty"`
	// Variants explains which blocks and empty values the stages do not prove.
	Variants []Finding `json:"variants,omitempty"`
	// Crashes lists each call that stopped the plugin. Another reason can hide
	// one in the stages.
	Crashes  []string `json:"crashes,omitempty"`
	blockers blockers
	// Assumed lists arguments that discovery writes itself. The check uses the
	// value of the state for them, which proves nothing about discovery.
	Assumed []string `json:"assumed,omitempty"`
	// Excluded lists the blocks and values with which a service leaves out the
	// object on purpose, for example because of a credential.
	Excluded []string `json:"excluded,omitempty"`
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
	budget int // calls for one part of the check
	calls  int // left for this type
	blocks int // left for this type
	plans  int // left for this type
	// settled has the states to plan, unless unsettled explains why there are none.
	settled   []settled
	unsettled string
	cause     string          // of unsettled
	assumed   map[string]bool // see Result.Assumed
	hidden    map[string]bool // values of discovery that only a hook reads
	learned   *learned
	computed  map[string]cty.Value // invented values that the provider accepts, or none
	variants  []variant
	discarded []discarded
	sample    tree // the state for the stages before a plan
	// crashed has an error for each method that stopped the plugin.
	crashed map[string]string
	where   string          // the variant that is being tested
	crashes map[string]bool // each method and variant that stopped the plugin
}

// A type can have thousands of combinations. Count calls instead of time, so
// that a slow machine tests the same ones. The time of a call grows with the
// schema, so the largest types get fewer of them.
const (
	baseCalls  = 600
	blockCalls = 300
	otherCalls = 20000
	otherWork  = 6_000_000 // calls times arguments, about 150 seconds
	maxBlocks  = 1000
)

func budget(size int, legacy bool) int {
	if !legacy {
		size *= 3 // The plugin framework takes longer for each argument.
	}
	return min(otherCalls, otherWork/max(size, 1))
}

func (s shape) size() int {
	n := len(s.attributes)
	for _, child := range s.kids {
		n += child.size()
	}
	return n
}

var errTooMany = errors.New("too many combinations")

type generator func(cty.Value) (output, error)

// Check compares a type in every way that its provider allows.
func (c *Checker) Check(kind string) Result {
	defer c.Plugin.forget()
	result := Result{Type: kind, Stages: make(Stages)}
	schema := c.Plugin.Schema()
	block := schema.ResourceTypes[kind].Block
	if block == nil {
		result.Findings = []Finding{{Check: "schema", Detail: "the provider does not have this type"}}
		result.Causes = []string{causeFinding}
		result.Stages.stop(stageSchema, "the provider does not have this type")
		return result
	}
	s := &subject{Checker: c, kind: kind, block: block, shape: shapeOf(block), typ: plainType(schema.ResourceType(block)), legacy: legacySDK(block), crashes: make(map[string]bool), assumed: make(map[string]bool), hidden: make(map[string]bool), learned: newLearned(), computed: make(map[string]cty.Value)}
	var shared Rules // What a service leaves out on purpose is no fault of the shared code.
	if rules := c.Discovery.Rules[kind]; len(rules) != 0 {
		shared.Empty = rules[0].Empty
	}
	plain := func(state cty.Value) (output, error) { return s.generate(state, shared, nil) }
	s.budget = budget(s.shape.size(), s.legacy)
	if c.Discovery.Unclear[kind] != "" {
		s.budget /= 6 // The type stays untested, but its schema can still show a fault.
	}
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
	if len(s.hidden) != 0 {
		result.blockAll("a hook reads what only discovery knows: "+strings.Join(slices.Sorted(maps.Keys(s.hidden)), ", "), causeDiscovery)
	}
	if c.Discovery.Unclear[kind] != "" {
		result.blockAll("discovery decides about some arguments, and it does not run here", causeDiscovery)
	}
	for _, method := range slices.Sorted(maps.Keys(s.crashed)) {
		result.Findings = append(result.Findings, Finding{Check: "crash", Path: method, Detail: shorten(s.crashed[method])})
	}
	result.Crashes = slices.Sorted(maps.Keys(s.crashes))
	if _, blocked := result.Stages[stagePlan]; blocked {
		result.Causes = result.blockers.list()
	}
	result.Replaces = s.replacements() // last, so that it cannot change the rest
	return result
}

// blockAll records what the check cannot prove for any object of the type.
func (r *Result) blockAll(reason, cause string) {
	r.blockers.stop(r.Stages, stageBuilt, untested+reason, cause)
}

func (r *Result) untested(part, detail string) {
	r.Untested = append(r.Untested, Finding{Check: "untested", Path: part, Detail: shorten(detail)})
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
		result.blockAll("no hook of a service runs", causeUnknown)
		return
	}
	plain := make(map[string]bool)
	for _, f := range result.Findings {
		plain[f.key()] = true
	}
	alternatives := s.alternatives()
	var found []Finding
	final := Result{Stages: make(Stages)} // An import passes only what each service passes.
	for _, name := range owners {
		terraformutils.ConfigureService(services[name], name, false, s.Provider)
		services[name].SetArgs(map[string]any{"region": "us-east-1", "profile": ""})
		var results []Result
		var refusal, crash string
		imported := false
		for _, rules := range alternatives {
			run := &serviceRun{subject: s, service: services[name], rules: rules}
			var reached Result
			reached.Findings = s.compare(run.generate, base, nil, &reached)
			results = append(results, reached)
			imported = imported || run.imported != 0
			refusal, crash = cmp.Or(refusal, run.refusal), cmp.Or(crash, run.crash)
			if run.waiting {
				break // The hook still uses the service.
			}
		}
		reached := s.common(results)
		if !imported {
			// The findings of the shared code stay, but its successes prove nothing.
			result.untested("service", name+" imports none of the synthetic objects: "+refusal)
			reached.Findings = result.Findings
		}
		final.merge(reached)
		for _, f := range reached.Findings {
			if plain[f.key()] || !slices.Contains([]string{"value", "state-value"}, f.Check) {
				found = append(found, f)
			}
		}
		if crash != "" {
			found = append(found, Finding{Check: "hook", Path: name, Detail: shorten(crash)})
		}
	}
	slices.SortStableFunc(found, func(a, b Finding) int {
		return cmp.Or(strings.Compare(a.key(), b.key()), severity(b.Detail)-severity(a.Detail))
	})
	result.Findings = slices.CompactFunc(found, func(a, b Finding) bool { return a.key() == b.key() })
	result.Stages, result.Variants, result.Unkept, result.Excluded = final.Stages, final.Variants, final.Unkept, final.Excluded
	result.blockers = final.blockers
	result.Assumed = slices.Sorted(maps.Keys(s.assumed))
}

var anchored = regexp.MustCompile(`^\^([a-z0-9_]+)`)

// alternatives lists the rules that make a difference for this type. A function
// for several types can have some for arguments that this one lacks.
func (s *subject) alternatives() []Rules {
	var out []Rules
	for _, rules := range s.Discovery.Rules[s.kind] {
		rules = rules.clone()
		rules.Empty = slices.DeleteFunc(rules.Empty, func(pattern string) bool {
			name := anchored.FindStringSubmatch(pattern)
			if name == nil {
				return false
			}
			matches := func(other string) bool { return strings.HasPrefix(other, name[1]) }
			return !slices.ContainsFunc(slices.Collect(maps.Keys(s.shape.attributes)), matches) && !slices.ContainsFunc(slices.Collect(maps.Keys(s.shape.blocks)), matches)
		})
		out = append(out, rules)
	}
	if len(out) == 0 {
		return []Rules{{}}
	}
	return distinct(out)
}

// common merges the results for each set of rules. Discovery takes one of them
// for an object, and the check does not know which. So a stage passes only with
// all sets, and a fault counts only if no set avoids it.
func (s *subject) common(results []Result) Result {
	out := results[0]
	if len(results) == 1 {
		return out
	}
	const reason = untested + "discovery decides about some arguments, and it does not run here"
	stages := make(Stages)
	var first string
	for _, stage := range stageOrder {
		worst, cause, passes := "", "", false
		for _, r := range results {
			if passes = passes || r.Stages[stage] == ""; severity(r.Stages[stage]) > severity(worst) {
				worst, cause = r.Stages[stage], r.blockers.first
			}
		}
		if passes && severity(worst) > severity(reason) {
			worst, cause = reason, causeDiscovery
		}
		if stage == stagePlan {
			first = cause
		}
		if worst != "" {
			stages[stage] = worst
		}
	}
	var findings []Finding
	for _, f := range out.Findings {
		everywhere := !slices.ContainsFunc(results[1:], func(r Result) bool {
			return !slices.ContainsFunc(r.Findings, func(other Finding) bool { return other.key() == f.key() })
		})
		if everywhere {
			findings = append(findings, f)
		}
	}
	merged := Result{Stages: stages}
	for _, r := range results {
		r.Stages = nil
		merged.merge(r)
	}
	if merged.Findings = findings; first != "" {
		merged.blockers.note(first)
		merged.blockers.first = first
	}
	return merged
}

// merge adds what another service proves less.
func (r *Result) merge(other Result) {
	before := r.Stages[stagePlan]
	for stage, reason := range other.Stages {
		r.Stages.worsen(stage, reason)
	}
	r.blockers.merge(other.blockers, r.Stages[stagePlan] != before)
	r.Variants = append(r.Variants, other.Variants...)
	slices.SortStableFunc(r.Variants, func(a, b Finding) int { return strings.Compare(a.key(), b.key()) })
	r.Variants = slices.CompactFunc(r.Variants, func(a, b Finding) bool { return a.key() == b.key() })
	for list, more := range map[*[]string][]string{&r.Unkept: other.Unkept, &r.Excluded: other.Excluded} {
		*list = append(*list, more...)
		slices.Sort(*list)
		*list = slices.Compact(*list)
	}
}

// A serviceRun passes states through the hooks of one service.
type serviceRun struct {
	*subject
	service  terraformutils.ServiceGenerator
	rules    Rules
	imported int
	refusal  string // the last reason not to import an object
	crash    string
	waiting  bool
}

var hookTimeout = 20 * time.Second

func (r *serviceRun) generate(state cty.Value) (output, error) {
	if r.waiting {
		return output{}, skipped{cause: causeTimeout}
	}
	type answer struct {
		output
		err error
	}
	done := make(chan answer, 1)
	go func() {
		out, err := r.subject.generate(state, r.rules, r.service)
		done <- answer{out, err}
	}()
	select {
	case got := <-done:
		switch {
		case got.err == nil:
			r.imported++
		case errors.Is(got.err, errHookCrashed):
			r.crash = got.err.Error()
			return output{}, skipped{cause: causeHook} // Reported once.
		case errors.Is(got.err, errSkipped):
			r.refusal = got.err.Error()
		}
		return got.output, got.err
	case <-time.After(hookTimeout):
		r.waiting, r.refusal = true, "its hook does not answer"
		return output{}, skipped{cause: causeTimeout}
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
	if failureOf(err) == causeCrash {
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
	s.cause = causeUnknown
	// The first of several alternatives can be a dead end, so try the last, too.
	for _, last := range []bool{false, true} {
		s.calls = baseCalls
		b := &builder{shape: s.shape, validate: s.validate, last: last, learned: s.learned}
		t, found, err := b.repair(s.shape.minimal())
		switch {
		case err == nil && len(found) == 0:
			return t, ""
		case reason != "":
		case err != nil:
			reason, s.cause = err.Error(), s.causeOf(t, err)
		default:
			reason, s.cause = shorten(found[0].String()), s.causeOfProblem(t, found[0])
		}
	}
	return nil, reason
}

// compare returns findings and puts the stages into reached. Only the first call
// for a type has a result to explain what could not be tested.
func (s *subject) compare(gen generator, base tree, result, reached *Result) []Finding {
	s.calls, s.blocks = s.budget, maxBlocks
	s.at("", false)
	found := make(map[string]Finding)
	add := func(check, path, detail string) {
		f := Finding{Check: check, Path: path, Detail: shorten(detail)}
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
	reached.Stages, reached.Unkept, reached.Excluded = c.stages, c.unkept, c.excluded
	reached.blockers = c.blockers
	for path, f := range c.unproven {
		f.Check, f.Path, f.Detail = "variant", path, shorten(f.Detail)
		reached.Variants = append(reached.Variants, f)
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
	}, func(string, string, string) {})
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
func (s *subject) eachBlock(base tree, visit func(tree, location), skip func(path, reason, cause string)) {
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
		kids := current.shape.kids
		for _, name := range slices.Sorted(maps.Keys(kids)) {
			child := kids[name]
			at := location{parent: current.parent, shape: current.shape, name: name}
			// No import writes a block with a value that no API returns.
			if name == "timeouts" || child.needsWriteOnly() && at.in(current.tree)[name] == nil {
				continue
			}
			if s.blocks--; s.blocks < 0 {
				skip(at.plain(), errTooMany.Error(), causeLimit)
				continue
			}
			t := current.tree
			s.at(at.plain(), false)
			if at.in(t)[name] == nil {
				t = t.clone()
				at.in(t)[name] = child.minimal()
				b := &builder{shape: s.shape, validate: s.validate, fixed: at.plain(), learned: s.learned}
				left := s.calls
				s.calls = min(left, blockCalls) // One block must not use up the calls for the others.
				repaired, found, err := b.repair(t)
				s.calls += max(0, left-blockCalls)
				if err != nil {
					skip(at.plain(), reasonFor(err, "validates"), s.causeOf(repaired, err))
					continue
				}
				if len(found) != 0 {
					skip(at.plain(), noConfiguration+": "+found[0].String(), s.causeOfProblem(repaired, found[0]))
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
		case attr.NestedType != nil && configurable(attr):
			fields[name] = proposedItems(s.kids[name].shape, old[name], fields[name])
		}
	}
	for name := range s.blocks {
		fields[name] = proposedItems(s.kids[name].shape, old[name], fields[name])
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
