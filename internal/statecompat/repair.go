// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"encoding/base64"
	"encoding/binary"
	"maps"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/zclconf/go-cty/cty"
)

// A builder looks for the smallest configuration that a provider accepts. The
// schema leaves out most rules, so it learns them from the error messages.
type builder struct {
	shape    shape
	validate func(cty.Value) ([]Problem, error)
	fixed    string // argument that has to stay in the configuration
	last     bool   // start with the last problem
	learned  *learned
	needed   map[string]bool // arguments that a problem has asked for
	dropped  map[string]bool // needed ones that were removed again
	detour   *detour         // the first one for the current problem
	taken    map[string]bool // each detour is taken once
}

const (
	maxRepairs = 40
	maxText    = 2000
	maxHints   = 3 // messages that lead from one value to the next
)

// learned remembers which values solve a kind of problem, so that the next block
// with the same one needs fewer calls.
type learned struct {
	good map[string]cty.Value
	bad  map[string]bool
}

func newLearned() *learned { return &learned{make(map[string]cty.Value), make(map[string]bool)} }

var volatile = regexp.MustCompile(`[0-9]+|[a-z0-9]+(?:_[a-z0-9]+)+`)

// problemKind describes a problem without the names and values in it.
func problemKind(problem Problem, l location, value cty.Value) string {
	text := strings.ReplaceAll(problem.Message, l.name, "")
	if texts := textsOf(value); len(texts) != 0 && texts[0] != "" {
		text = whole(texts[0]).ReplaceAllString(text, "$1$2")
	}
	return l.name + " " + l.shape.attributes[l.name].Type.GoString() + " " + volatile.ReplaceAllString(text, "")
}

// quoting is a message about an old value with a new one instead.
func quoting(message string, old, value cty.Value) string {
	texts, more := textsOf(old), textsOf(value)
	for i := range min(len(texts), len(more)) {
		if texts[i] != "" {
			message = strings.ReplaceAll(message, texts[i], more[i])
		}
	}
	return message
}

// textsOf lists the texts in a value.
func textsOf(value any) (out []string) {
	if value, ok := value.(cty.Value); ok && value != cty.NilVal {
		_ = cty.Walk(value, func(_ cty.Path, item cty.Value) (bool, error) {
			if item.Type() == cty.String && item.IsKnown() && !item.IsNull() {
				out = append(out, item.AsString())
			}
			return true, nil
		})
	}
	return out
}

// repair changes a tree until the provider accepts it.
func (b *builder) repair(t tree) (tree, []Problem, error) {
	found, err := b.validate(b.shape.value(t))
	for range maxRepairs {
		if err != nil || len(found) == 0 {
			return t, found, err
		}
		next, remaining, fixErr := b.fixAny(t, found)
		if fixErr != nil || next == nil {
			return t, found, fixErr
		}
		t, found = next, remaining
	}
	return t, found, err
}

func (b *builder) fixAny(t tree, found []Problem) (tree, []Problem, error) {
	order := slices.Clone(found)
	if b.last {
		slices.Reverse(order)
	}
	if b.needed == nil {
		b.needed, b.dropped, b.taken = make(map[string]bool), make(map[string]bool), make(map[string]bool)
	}
	for _, problem := range order {
		targets := b.targets(t, problem)
		steps := []func(tree, []Problem, Problem, location) (tree, []Problem, error){b.set, b.remove}
		if exclusiveMessage.MatchString(problem.Message) {
			slices.Reverse(steps)
		}
		b.detour = nil
		for _, step := range steps {
			for _, target := range targets {
				if next, remaining, err := step(t, found, problem, target); err != nil || next != nil {
					return next, remaining, err
				}
			}
		}
		if next, remaining, err := b.setAll(t, found, problem, targets); err != nil || next != nil {
			return next, remaining, err
		}
		if b.detour != nil {
			if key := b.shape.value(b.detour.tree).GoString(); !b.taken[key] {
				b.taken[key] = true
				return b.detour.tree, b.detour.found, nil
			}
		}
	}
	return nil, nil, nil
}

// setAll sets all unset arguments that a message names, if no single one solves
// the problem.
func (b *builder) setAll(t tree, found []Problem, problem Problem, targets []location) (tree, []Problem, error) {
	next, names := t.clone(), []string(nil)
	for _, l := range targets {
		attr := l.shape.attributes[l.name]
		if l.set || attr == nil || attr.NestedType != nil || attr.Type == cty.NilType {
			continue
		}
		if block := l.in(next); block != nil {
			block[l.name] = sample(attr, "example")
			names = append(names, l.plain())
		}
	}
	if len(names) == 0 || len(names) == 1 && !problem.planned {
		return nil, nil, nil
	}
	ok, remaining, err := b.try(next, found, problem, true, names...)
	if err != nil || !ok {
		return nil, nil, err
	}
	for _, name := range names {
		b.needed[name] = true
	}
	return next, remaining, nil
}

// A detour solves a problem, but it needs more arguments. For example, a kind
// asks for the block with its settings.
type detour struct {
	tree  tree
	found []Problem
}

const maxDetour = 3 // new problems

func (b *builder) consider(next tree, remaining, found []Problem, problem Problem) {
	hidden := problem.planned && slices.ContainsFunc(remaining, func(other Problem) bool { return !other.planned })
	if b.detour == nil && !hidden && !hasProblem(remaining, problem) && !samePath(remaining, problem) && len(remaining) <= len(found)+maxDetour {
		b.detour = &detour{next, remaining}
	}
}

// try tells if a change solves a problem without a new one in the same place.
//
// A provider plans only a valid configuration. An invalid one hides a problem of
// the plan and does not solve it, except if only the new arguments are invalid.
func (b *builder) try(next tree, found []Problem, problem Problem, added bool, names ...string) (bool, []Problem, error) {
	remaining, err := b.validate(b.shape.value(next))
	if err != nil {
		return false, nil, err
	}
	if problem.planned && slices.ContainsFunc(remaining, func(other Problem) bool {
		return !other.planned && !slices.ContainsFunc(names, func(name string) bool { return within(other, name) })
	}) {
		return false, remaining, nil
	}
	solved := !hasProblem(remaining, problem)
	return added && solved || len(remaining) < len(found) || len(remaining) == len(found) && solved && !samePath(remaining, problem), remaining, nil
}

// set looks for a value that solves a problem.
func (b *builder) set(t tree, found []Problem, problem Problem, l location) (tree, []Problem, error) {
	attr := l.shape.attributes[l.name]
	child, isNested := l.shape.kids[l.name]
	with := func(value any) tree {
		next := t.clone()
		l.in(next)[l.name] = value
		return next
	}
	if isNested {
		var value any
		if match := itemMinimum.FindStringSubmatch(problem.Message); match != nil {
			n, _ := strconv.Atoi(match[1])
			child.minItems = min(max(n, 1), 5)
			value = child.minimal()
		} else if !l.set {
			value = child.minimal()
		} else {
			return nil, nil, nil
		}
		// A new block can have required arguments of its own.
		next := with(value)
		ok, remaining, err := b.try(next, found, problem, !l.set, l.plain())
		if err != nil || !ok {
			return nil, nil, err
		}
		b.needed[l.plain()] = b.needed[l.plain()] || !l.set
		return next, remaining, nil
	}
	if attr == nil || attr.Type == cty.NilType {
		return nil, nil, nil
	}
	current, _ := l.in(t)[l.name].(cty.Value)
	kind := problemKind(problem, l, current)
	// Without its path, the message can mean another argument with this name.
	known := l.path() == strings.Join(problem.Path, ".")
	var values []cty.Value
	if b.learned != nil {
		if b.learned.bad[kind] && known && l.set {
			return nil, nil, nil
		}
		if good, ok := b.learned.good[kind]; ok {
			values = append(values, good)
		}
	}
	if !l.set {
		values = append(values, sample(attr, "example"))
	}
	size := 1 // A list keeps its length.
	if l.set && current.Type().IsCollectionType() && !current.Type().IsMapType() && current.LengthInt() > 1 {
		size = current.LengthInt()
	}
	if more := severalItems(attr.Type, problem.Message); more != nil {
		size = max(size, more[0].LengthInt())
		values = append(values, more...)
	}
	values = append(values, candidates(attr.Type, problem.Message, size)...)
	hints, seen := maxHints, map[string]bool{kind: true}
	for i := 0; i < len(values); i++ {
		if slices.ContainsFunc(values[:i], values[i].RawEquals) {
			continue
		}
		next := with(values[i])
		ok, remaining, err := b.try(next, found, problem, !l.set)
		if err != nil {
			return nil, nil, err
		}
		// Without a path, a message about the new value is the same problem.
		if ok && !slices.ContainsFunc(remaining, func(other Problem) bool {
			return len(problem.Path) == 0 && len(other.Path) == 0 && mentions(other.Message, values[i]) &&
				quoting(problem.Message, current, values[i]) == other.Message
		}) {
			if b.learned != nil {
				b.learned.good[kind] = values[i]
			}
			b.needed[l.plain()] = b.needed[l.plain()] || !l.set
			return next, remaining, nil
		}
		b.consider(next, remaining, found, problem)
		if l.set && !attr.Type.IsMapType() && !values[i].RawEquals(current) && hasProblem(remaining, problem) && mentions(problem.Message, current) {
			return nil, nil, nil // The message still has the old value, so it means another argument.
		}
		// The next message can say more about the value.
		for _, other := range remaining {
			about := slices.Equal(other.Path, problem.Path) || problem.planned && !other.planned && within(other, l.plain())
			if !about || other.String() == problem.String() || hints == 0 {
				continue
			}
			if text := problemKind(other, l, values[i]); !seen[text] {
				seen[text] = true
				hints--
				more := typed(attr.Type, hinted(other.Message), size)
				values = slices.Insert(values, i+1, more...)
			}
		}
	}
	if b.learned != nil && known {
		b.learned.bad[kind] = true
	}
	return nil, nil, nil
}

// remove leaves out an argument if nothing needs it.
func (b *builder) remove(t tree, found []Problem, problem Problem, l location) (tree, []Problem, error) {
	attr := l.shape.attributes[l.name]
	child, path := l.shape.kids[l.name], l.plain()
	required := attr != nil && attr.Required || attr == nil && child.minItems > 0
	if !l.set || required || path == b.fixed || strings.HasPrefix(b.fixed, path+".") {
		return nil, nil, nil
	}
	if b.needed[path] {
		// Two needed arguments can exclude each other. Try once without this one.
		if b.dropped[path] || !exclusiveMessage.MatchString(problem.Message) {
			return nil, nil, nil
		}
		b.dropped[path] = true
	}
	next := t.clone()
	delete(l.in(next), l.name)
	ok, remaining, err := b.try(next, found, problem, false)
	if err != nil || !ok {
		b.consider(next, remaining, found, problem)
		return nil, nil, err
	}
	return next, remaining, nil
}

// mentions tells if a message has one of the texts in a value.
func mentions(message string, value any) bool {
	return slices.ContainsFunc(textsOf(value), func(text string) bool {
		return text != "" && whole(text).MatchString(message)
	})
}

// within tells whether a problem is about an argument or a part of it. The path
// of a problem in a set can end at the set, and some problems have no path.
func within(problem Problem, name string) bool {
	if len(problem.Path) == 0 {
		return slices.Contains(wordPattern.FindAllString(problem.Message, -1), name[strings.LastIndex(name, ".")+1:])
	}
	plain := strings.Join(slices.DeleteFunc(slices.Clone(problem.Path), isIndex), ".") + "."
	return strings.HasPrefix(plain, name+".") || strings.HasPrefix(name+".", plain)
}

// whole finds a text that is not a part of a longer word.
func whole(text string) *regexp.Regexp {
	return regexp.MustCompile(`(^|[^\w-])` + regexp.QuoteMeta(text) + `($|[^\w-])`)
}

func hasProblem(all []Problem, one Problem) bool {
	return slices.ContainsFunc(all, func(p Problem) bool { return p.String() == one.String() })
}

func samePath(all []Problem, one Problem) bool {
	return len(one.Path) != 0 && slices.ContainsFunc(all, func(p Problem) bool { return slices.Equal(p.Path, one.Path) })
}

// A location is an argument, and how to reach its block in a tree.
type location struct {
	parent []string // names and indexes
	shape  shape
	name   string
	set    bool
}

func (l location) path() string { return strings.Join(append(slices.Clip(l.parent), l.name), ".") }

func (l location) in(t tree) tree {
	for i := 0; i < len(l.parent); i++ {
		switch child := t[l.parent[i]].(type) {
		case tree:
			t = child
		case []tree:
			i++
			index, _ := strconv.Atoi(l.parent[i])
			t = child[index]
		case map[string]tree:
			i++
			t = child[l.parent[i]]
		}
	}
	return t
}

// locations lists every argument of the blocks that a tree has.
func (s shape) locations(t tree, parent []string) []location {
	var out []location
	for _, name := range slices.Sorted(maps.Keys(s.attributes)) {
		if configurable(s.attributes[name]) && (len(parent) != 0 || name != "id") {
			out = append(out, location{parent, s, name, t[name] != nil})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.blocks)) {
		if name != "timeouts" {
			out = append(out, location{parent, s, name, t[name] != nil})
		}
	}
	kids := s.kids
	for _, name := range slices.Sorted(maps.Keys(kids)) {
		here := append(slices.Clip(parent), name)
		switch child := t[name].(type) {
		case tree:
			out = append(out, kids[name].locations(child, here)...)
		case []tree:
			for i := range child {
				out = append(out, kids[name].locations(child[i], append(slices.Clip(here), strconv.Itoa(i)))...)
			}
		case map[string]tree:
			for key := range child {
				out = append(out, kids[name].locations(child[key], append(slices.Clip(here), key))...)
			}
		}
	}
	return out
}

var (
	wordPattern = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
	indexes     = regexp.MustCompile(`\.[0-9]+`)
)

var fullPath = regexp.MustCompile(`((?:[a-z][a-z0-9_]*\.[0-9]+\.)+[a-z][a-z0-9_]*)`)

// named corrects the last name of a path. Nested checks of the old plugin SDK
// share memory, so a path can end in a neighbor of the argument that the message
// names, in random cases. The part that they share starts where Go last copied
// the path to double its capacity. Nothing in it is certain unless the message
// says it, too.
func (s shape) named(problem Problem, legacy bool) []string {
	path := problem.Path
	if len(path) == 1 { // The answer lacks the place in a set, but the message can have it.
		if match := fullPath.FindStringSubmatch(problem.Message); match != nil && strings.HasPrefix(match[1], path[0]+".") {
			return strings.Split(match[1], ".")
		}
	}
	if len(path) < 2 {
		return path
	}
	copied := copiedSteps(path)
	shared := legacy && copied < len(path)
	if shared {
		if match := fullPath.FindStringSubmatch(problem.Message); match != nil {
			prefix := strings.Join(slices.DeleteFunc(slices.Clone(path[:copied]), isIndex), ".")
			if strings.HasPrefix(indexes.ReplaceAllString(match[1], ""), prefix+".") {
				return strings.Split(match[1], ".")
			}
		}
		if len(slices.DeleteFunc(slices.Clone(path[copied:]), isIndex)) > 1 {
			return path[:copied]
		}
	}
	last := len(path) - 1
	for _, step := range path[:last] {
		if child, ok := s.kids[step]; ok {
			s = child.shape
		}
	}
	words := wordPattern.FindAllString(problem.Message, -1)
	if !shared && slices.Contains(words, path[last]) {
		return path
	}
	var names []string
	for _, word := range words {
		if (s.attributes[word] != nil || s.blocks[word] != nil) && !slices.Contains(names, word) {
			names = append(names, word)
		}
	}
	if len(names) != 1 {
		if shared {
			return path[:copied]
		}
		return path
	}
	return append(slices.Clone(path[:last]), names[0])
}

func isIndex(step string) bool { return strings.Trim(step, "0123456789") == "" }

// copiedSteps counts the steps of a path that its neighbors cannot overwrite. A
// block always has an index in the plugin, although the answer lacks that of a set.
func copiedSteps(path []string) int {
	at, position := make([]int, len(path)), 0
	for i, step := range path {
		if i > 0 && !isIndex(step) && !isIndex(path[i-1]) {
			position++
		}
		at[i] = position
		position++
	}
	copied := 1
	for copied < position {
		copied *= 2
	}
	for i, position := range at {
		if position > copied/2 {
			return i
		}
	}
	return len(path)
}

// targets orders the arguments that a problem can be about.
func (b *builder) targets(t tree, problem Problem) []location {
	path := strings.Join(problem.Path, ".")
	words := make(map[string]bool)
	for _, word := range wordPattern.FindAllString(problem.Message, -1) {
		words[word], words[strings.ToLower(word)] = true, true
	}
	type scored struct {
		location
		score int
	}
	var all []scored
	for _, l := range b.shape.locations(t, nil) {
		score, own := 0, l.path()
		switch {
		case path != "" && (own == path || strings.HasPrefix(path, own+".") && !strings.Contains(path[len(own)+1:], "_")):
			score = 4
		case words[l.name] && path != "" && strings.HasPrefix(own, path+"."):
			score = 3
		case words[l.name] && (path == "" || strings.HasPrefix(own, strings.TrimSuffix(path, problem.Path[len(problem.Path)-1]))):
			score = 2
		case words[l.name]:
			score = 1
		case path != "" && strings.HasPrefix(own, path+".") && slices.ContainsFunc(strings.Split(l.name, "_"), func(part string) bool { return words[part] }):
			score = 1 // "State must be one of" means state_value.
		}
		// Some messages name only the value. Every generated one is similar, so
		// prefer the arguments next to the path.
		if value, _ := l.in(t)[l.name].(cty.Value); score == 0 && l.set && !slices.Equal(textsOf(value), []string{"a"}) && mentions(problem.Message, value) {
			switch {
			case path == "":
				score = 1 // Rather an argument that the message names.
			case strings.HasPrefix(own, path+"."):
				score = 3
			case strings.HasPrefix(own, strings.Join(problem.Path[:len(problem.Path)-1], ".")):
				score = 2
			}
		}
		if score > 0 {
			all = append(all, scored{l, score})
		}
	}
	if len(all) == 0 && path == "" {
		// The message names nothing, so it can mean each text.
		for _, l := range b.shape.locations(t, nil) {
			if value, ok := l.in(t)[l.name].(cty.Value); ok && value.Type() == cty.String {
				all = append(all, scored{l, 1})
			}
		}
	}
	slices.SortStableFunc(all, func(a, b scored) int { return b.score - a.score })
	out := make([]location, 0, 6)
	for _, s := range all[:min(len(all), 6)] {
		out = append(out, s.location)
	}
	return out
}

// minimal is one block with only what the schema requires.
func (n nested) minimal() any {
	items := make([]tree, max(1, n.minItems))
	for i := range items {
		items[i] = n.shape.minimal()
		if i > 0 && n.nesting == configschema.NestingSet { // Equal items are one item.
			for name, value := range items[i] {
				if text, ok := value.(cty.Value); ok && text.Type() == cty.String && text.AsString() == "example" {
					items[i][name] = cty.StringVal("example-" + strconv.Itoa(i))
				}
			}
		}
	}
	return n.one(items...)
}

// Providers compare such a value as JSON, but do not say so for any other text.
var policyName = regexp.MustCompile(`(^|_)policy(_document)?$`)

func (s shape) minimal() tree {
	out := make(tree)
	for name, attr := range s.attributes {
		if attr.Required && attr.NestedType == nil {
			text := "example"
			if strings.HasPrefix(name, "parent") {
				text = "parent" // Not the object itself.
			}
			if policyName.MatchString(name) {
				text = `{"Statement":[],"Version":"2012-10-17"}`
			}
			out[name] = sample(attr, text)
		}
	}
	for name, child := range s.kids {
		if child.minItems > 0 {
			out[name] = child.minimal()
		}
	}
	return out
}

func sample(attr *configschema.Attribute, text string) cty.Value {
	if attr.Type == cty.NilType {
		return cty.StringVal(text)
	}
	return sampleType(plainType(attr.Type), text, 1)
}

func sampleType(typ cty.Type, text string, number int64) cty.Value {
	switch {
	case typ == cty.String, typ == cty.DynamicPseudoType:
		return cty.StringVal(text)
	case typ == cty.Number:
		return cty.NumberIntVal(number)
	case typ == cty.Bool:
		return cty.True
	case typ.IsObjectType():
		fields := make(map[string]cty.Value)
		for name, fieldType := range typ.AttributeTypes() {
			fields[name] = sampleType(fieldType, text, number)
		}
		return cty.ObjectVal(fields)
	case typ.IsMapType():
		return cty.MapVal(map[string]cty.Value{"example": sampleType(typ.ElementType(), text, number)})
	case typ.IsSetType():
		return cty.SetVal([]cty.Value{sampleType(typ.ElementType(), text, number)})
	case typ.IsListType():
		return cty.ListVal([]cty.Value{sampleType(typ.ElementType(), text, number)})
	default:
		return cty.NullVal(typ)
	}
}

var (
	quoted     = regexp.MustCompile("\"([^\"\n]{0,300})\"|'([^'\n]{1,300})'|`([^`\n]{1,300})`")
	bracketed  = regexp.MustCompile(`\[([^\]\n]+)\]`)
	exampleID  = regexp.MustCompile(`(?m)(?:^|\s)>?\s*(/[^\s,"']+)`)
	numbers    = regexp.MustCompile(`-?[0-9]+`)
	plainTexts = []string{
		"1", "a", "example-1", "Example1", "EXAMPLE", "aaaaaaaaaaaaaaaaaaaa", "Aa1!aaaaaaaaaaaa", "123456789012", "12345678", "80", "true",
		"example.com", "example.com.", "www.example.com", "https://example.com", "https://example.com/path", "http://example.com", "user@example.com",
		"10.0.0.1", "10.0.0.0/16", "10.0.0.0/24", "10.0.0.1/32", "10.0.0.1-10.0.0.9", "2001:db8::1", "2001:db8::/56", "00:11:22:33:44:55",
		"/subscriptions/12345678-1234-1234-1234-123456789012/resourceGroups/example/providers/Microsoft.Storage/storageAccounts/example",
		"arn:aws:iam::123456789012:role/example", "arn:aws:s3:::example", "arn:aws:sns:us-east-1:123456789012:example", "us-east-1", "us-east-1a",
		"12345678-1234-1234-1234-123456789012", "0123456789abcdef0123456789abcdef", "2030-01-02T03:04:05Z", "2030-01-02", "2030-01-02T03:04:05", "03:04", "03:04:05",
		"{}", "[]", `{"a":"b"}`, `[{"a":"b"}]`, `{"Version":"2012-10-17","Statement":[]}`, "a: b", "ZXhhbXBsZQ==",
		"5m", "1h", "60s", "PT5M", "P1D", "1d", "UTC", "America/New_York", "rate(1 day)", "cron(0 0 * * ? *)", "0 0 * * *", "sun:01:00-sun:02:00", "01:00-02:00",
		"/", "/example", "/example/", "example/example", "example/example/example", "example:example", "projects/example/topics/example", "gs://example", "s3://example",
		"#ffffff", "*", "tcp", "1.0", "1.2.3", "ami-12345678", "0.5", "10%", "US", "en", "USD",
		"169.254.6.0/29", "169.254.6.0/30", "ingress", "IPv4", sshKey(),
		"TCP:80", "03:00", "https://example.vault.azure.net/keys/example/00000000000000000000000000000000",
	}
)

var (
	itemMinimum = regexp.MustCompile(`(?i)(?:requires|at least|minimum(?: of)?|not less than) ([0-9]+) (?:\w+ )?(?:item|element|block|entr|value)`)
	valueList   = regexp.MustCompile(`(?:types|values|options)(?: are)?: ([\w.-]+(?:, [\w.-]+)+)`)
	choices     = regexp.MustCompile(`(?i)(?:one of|either|(?:valid|allowed|supported|accepted|possible|available)(?: \w+)?(?: are| is)?|must be)(?: the following)?(?: \w+)?:?\s+([^.;\n]+)`)
	affix       = regexp.MustCompile(`(?:must |should )?(start|begin|end)s? with (?:extension name |a |an |the )?(?:prefix |suffix )?["'` + "`" + `]([^"'` + "`" + `]+)["'` + "`" + `]`)
	pattern     = regexp.MustCompile(`(?i)(?:match(?:es)?|satisfy|comply with|pattern|regexp?)(?: the| a)?(?: regexp?| regular expression| pattern)?(?: pattern)?:?\s+["'` + "`" + `/]?(\^?[^\s"'` + "`" + `]*[\[\\^$(][^\s"'` + "`" + `]*)`)
	lengths     = regexp.MustCompile(`(?i)length|characters|long`)
	layout      = regexp.MustCompile(`\S*2006\S*`)
	capitals    = regexp.MustCompile(`\b[A-Z][A-Z0-9_]{2,}\b`)
)

// sshKey builds a public key that belongs to nobody.
func sshKey() string {
	field := func(value string) string {
		return string(binary.BigEndian.AppendUint32(nil, uint32(len(value)))) + value //nolint:gosec // short
	}
	key := field("ssh-rsa") + field("\x01\x00\x01") + field("\x00"+strings.Repeat("\xc5", 256))
	return "ssh-rsa " + base64.StdEncoding.EncodeToString([]byte(key)) + " example"
}

// matching returns a short text for a simplified expression.
func matching(re *syntax.Regexp) string {
	switch re.Op {
	case syntax.OpLiteral:
		return string(re.Rune)
	case syntax.OpCharClass:
		for _, want := range "a1A" { // Rather a letter than a sign.
			for i := 0; i+1 < len(re.Rune); i += 2 {
				if re.Rune[i] <= want && want <= re.Rune[i+1] {
					return string(want)
				}
			}
		}
		if len(re.Rune) == 0 {
			return ""
		}
		return string(re.Rune[0])
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return "a"
	case syntax.OpAlternate, syntax.OpPlus, syntax.OpCapture:
		return matching(re.Sub[0])
	case syntax.OpConcat:
		var text strings.Builder
		for _, sub := range re.Sub {
			text.WriteString(matching(sub))
		}
		return text.String()
	}
	return ""
}

// severalItems builds a list with as many items as a message asks for.
func severalItems(typ cty.Type, message string) []cty.Value {
	match := itemMinimum.FindStringSubmatch(message)
	if typ = plainType(typ); match == nil || !typ.IsListType() && !typ.IsSetType() {
		return nil
	}
	n, _ := strconv.Atoi(match[1])
	items := make([]cty.Value, min(max(n, 1), 5))
	for i := range items {
		items[i] = sampleType(typ.ElementType(), "example-"+strconv.Itoa(i), int64(i+1))
	}
	if typ.IsSetType() {
		return []cty.Value{cty.SetVal(items)}
	}
	return []cty.Value{cty.ListVal(items)}
}

// A hint is what a message says about the accepted values.
type hint struct {
	texts   []string
	numbers []int64
}

func hinted(message string) hint {
	var h hint
	add := func(text string) {
		// A message quotes the last value, so derived ones could grow forever.
		if text = strings.TrimSpace(text); text != "" && len(text) <= maxText && len(h.texts) < 40 && !slices.Contains(h.texts, text) {
			h.texts = append(h.texts, text)
		}
	}
	for _, match := range pattern.FindAllStringSubmatch(message, 2) {
		expression := strings.TrimRight(match[1], ",.")
		if re, err := syntax.Parse(expression, syntax.Perl); err == nil {
			add(matching(re.Simplify()))
		}
	}
	for _, match := range bracketed.FindAllStringSubmatch(message, -1) {
		for _, text := range strings.FieldsFunc(match[1], func(r rune) bool { return r == ' ' || r == ',' }) {
			add(strings.Trim(text, "\"'`"))
		}
	}
	for _, match := range quoted.FindAllStringSubmatch(message, -1) {
		add(match[1] + match[2] + match[3])
	}
	for _, match := range exampleID.FindAllStringSubmatch(message, -1) {
		add(match[1])
	}
	for _, match := range valueList.FindAllStringSubmatch(message, -1) {
		for _, text := range strings.Split(match[1], ",") {
			add(text)
		}
	}
	for _, match := range affix.FindAllStringSubmatch(message, 3) {
		if match[1] == "end" {
			add("example" + match[2])
		} else {
			add(match[2] + "1")
			add(match[2] + "example")
		}
	}
	for _, text := range layout.FindAllString(message, 2) {
		add(time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC).Format(strings.Trim(text, "\"'`(),.")))
	}
	for _, match := range numbers.FindAllString(message, 12) {
		if number, err := strconv.ParseInt(match, 10, 64); err == nil {
			h.numbers = append(h.numbers, number, number+1)
		}
	}
	if lengths.MatchString(message) {
		for _, number := range h.numbers {
			if number > 1 && number <= maxText {
				add(strings.Repeat("a", int(number)))
				add(strings.Repeat("0", int(number)))
			}
		}
	}
	for _, match := range choices.FindAllStringSubmatch(message, 3) {
		for _, text := range strings.FieldsFunc(match[1], func(r rune) bool { return strings.ContainsRune(" ,|/()[]", r) }) {
			if text = strings.Trim(text, "\"'`:"); text != "or" && text != "and" {
				add(text)
			}
		}
	}
	for _, text := range capitals.FindAllString(message, -1) {
		add(text)
	}
	for _, number := range h.numbers {
		add(strconv.FormatInt(number, 10))
	}
	return h
}

// typed turns texts and numbers into values of a type.
func typed(typ cty.Type, h hint, size int) []cty.Value {
	typ = plainType(typ)
	base := typ
	for base.IsCollectionType() {
		base = base.ElementType()
	}
	var out []cty.Value
	switch {
	case base == cty.Number:
		for _, number := range h.numbers {
			out = append(out, sampleItems(typ, "", number, size))
		}
	case typ == cty.Bool:
		out = append(out, cty.True, cty.False)
	default:
		for _, text := range h.texts {
			out = append(out, sampleItems(typ, text, 1, size))
		}
	}
	return out
}

// sampleItems builds different items for a longer list.
func sampleItems(typ cty.Type, text string, number int64, size int) cty.Value {
	if size < 2 {
		return sampleType(typ, text, number)
	}
	items := make([]cty.Value, size)
	for i := range items {
		suffix := ""
		if i > 0 {
			suffix = strconv.Itoa(i)
		}
		items[i] = sampleType(typ.ElementType(), text+suffix, number+int64(i))
	}
	if typ.IsSetType() {
		return cty.SetVal(items)
	}
	return cty.ListVal(items)
}

// candidates reads the accepted values from a message, then guesses.
func candidates(typ cty.Type, message string, size int) []cty.Value {
	if typ == cty.NilType {
		typ = cty.DynamicPseudoType
	}
	h := hinted(message)
	out := typed(typ, h, size)
	if typ.IsMapType() && typ.ElementType() == cty.String {
		for _, key := range []string{"en", "a", "1"} { // The key can be what is wrong.
			out = append(out, cty.MapVal(map[string]cty.Value{key: cty.StringVal("example")}))
		}
	}
	if plainType(typ) != cty.Bool {
		out = append(out, typed(typ, hint{plainTexts, []int64{1, 5, 10, 60, 100, 300, 1024, 3600, 86400}}, size)...)
	}
	return out
}
