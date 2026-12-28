// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"maps"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"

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
}

const (
	maxRepairs = 40
	maxText    = 2000
)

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
	for _, problem := range order {
		for _, target := range b.targets(t, problem) {
			for _, change := range b.changes(target, problem) {
				next := t.clone()
				if !change(next) {
					continue
				}
				remaining, err := b.validate(b.shape.value(next))
				if err != nil {
					return nil, nil, err
				}
				// A new block can have required arguments of its own.
				_, nested := target.shape.children()[target.name]
				added := nested && !target.set && !hasProblem(remaining, problem)
				if added || len(remaining) < len(found) || len(remaining) == len(found) && !hasProblem(remaining, problem) && !samePath(remaining, problem) {
					return next, remaining, nil
				}
			}
		}
	}
	return nil, nil, nil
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
	kids := s.children()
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

var fullPath = regexp.MustCompile(`"((?:[a-z][a-z0-9_]*\.[0-9]+\.)+[a-z][a-z0-9_]*)"`)

// named corrects the last name of a path. Nested checks of the old plugin SDK
// share memory, so a path can end in a neighbor of the argument that the message
// names, in random cases. The part that they share starts where Go last copied
// the path to double its capacity. Nothing in it is certain unless the message
// says it, too.
func (s shape) named(problem Problem, legacy bool) []string {
	path := problem.Path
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
		if child, ok := s.children()[step]; ok {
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
		words[word] = true
	}
	type scored struct {
		location
		score int
	}
	var all []scored
	for _, l := range b.shape.locations(t, nil) {
		score := 0
		switch own := l.path(); {
		case path != "" && (own == path || strings.HasPrefix(path, own+".") && !strings.Contains(path[len(own)+1:], "_")):
			score = 4
		case words[l.name] && path != "" && strings.HasPrefix(own, path+"."):
			score = 3
		case words[l.name] && (path == "" || strings.HasPrefix(own, strings.TrimSuffix(path, problem.Path[len(problem.Path)-1]))):
			score = 2
		case words[l.name]:
			score = 1
		}
		if score > 0 {
			all = append(all, scored{l, score})
		}
	}
	slices.SortStableFunc(all, func(a, b scored) int { return b.score - a.score })
	out := make([]location, 0, 6)
	for _, s := range all[:min(len(all), 6)] {
		out = append(out, s.location)
	}
	return out
}

// changes lists what could resolve a problem with an argument.
func (b *builder) changes(l location, problem Problem) []func(tree) bool {
	attr := l.shape.attributes[l.name]
	child, isNested := l.shape.children()[l.name]
	set := func(value any) func(tree) bool {
		return func(t tree) bool { l.in(t)[l.name] = value; return true }
	}
	var out []func(tree) bool
	if !l.set {
		if isNested {
			return append(out, set(child.minimal()))
		}
		out = append(out, set(sample(attr, "example")))
	}
	if match := itemMinimum.FindStringSubmatch(problem.Message); match != nil {
		n, _ := strconv.Atoi(match[1])
		if isNested {
			child.minItems = min(n, 5)
			out = append(out, set(child.minimal()))
		} else if attr.Type.IsListType() || attr.Type.IsSetType() {
			items := make([]cty.Value, min(max(n, 1), 5))
			for i := range items {
				items[i] = sampleType(plainType(attr.Type).ElementType(), "example-"+strconv.Itoa(i), int64(i+1))
			}
			if attr.Type.IsSetType() {
				out = append(out, set(cty.SetVal(items)))
			} else {
				out = append(out, set(cty.ListVal(items)))
			}
		}
	}
	if !isNested && attr != nil {
		for _, value := range candidates(attr.Type, problem.Message) {
			out = append(out, set(value))
		}
	}
	required := attr != nil && attr.Required || attr == nil && child.minItems > 0
	if l.set && !required && indexes.ReplaceAllString(l.path(), "") != b.fixed && !strings.HasPrefix(b.fixed, indexes.ReplaceAllString(l.path(), "")+".") {
		out = append(out, func(t tree) bool { delete(l.in(t), l.name); return true })
	}
	return out
}

// minimal is one block with only what the schema requires.
func (n nested) minimal() any {
	items := make([]tree, max(1, n.minItems))
	for i := range items {
		items[i] = n.shape.minimal()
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
			if policyName.MatchString(name) {
				text = `{"Statement":[],"Version":"2012-10-17"}`
			}
			out[name] = sample(attr, text)
		}
	}
	for name, child := range s.children() {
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
	quoted     = regexp.MustCompile("\"([^\"\n]{1,300})\"|'([^'\n]{1,300})'|`([^`\n]{1,300})`")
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
		"#ffffff", "*", "tcp", "1.0", "1.2.3", "ami-12345678", "0.5", "10%",
	}
)

// candidates reads the accepted values from a message, then guesses.
var (
	itemMinimum = regexp.MustCompile(`requires ([0-9]+) item minimum`)
	valueList   = regexp.MustCompile(`(?:types|values|options)(?: are)?: ([\w.-]+(?:, [\w.-]+)+)`)
	affix       = regexp.MustCompile(`must (start|end) with (?:extension name )?["']([^"']+)["']`)
	pattern     = regexp.MustCompile(`match regexp (\S+)`)
)

// matching returns a short text for a simplified expression.
func matching(re *syntax.Regexp) string {
	switch re.Op {
	case syntax.OpLiteral:
		return string(re.Rune)
	case syntax.OpCharClass:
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

func candidates(typ cty.Type, message string) []cty.Value {
	if typ == cty.NilType {
		typ = cty.DynamicPseudoType
	}
	typ = plainType(typ)
	var texts []string
	var ints []int64
	add := func(text string) {
		// A message quotes the last value, so derived ones could grow forever.
		if text = strings.TrimSpace(text); text != "" && len(text) <= maxText && !slices.Contains(texts, text) {
			texts = append(texts, text)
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
	if match := affix.FindStringSubmatch(message); match != nil {
		add(match[2] + "1")
		add("example" + match[2])
	}
	if match := pattern.FindStringSubmatch(message); match != nil {
		if re, err := syntax.Parse(match[1], syntax.Perl); err == nil {
			add(matching(re.Simplify()))
		}
	}
	if len(texts) > 40 {
		texts = texts[:40]
	}
	for _, match := range numbers.FindAllString(message, 12) {
		if number, err := strconv.ParseInt(match, 10, 64); err == nil {
			ints = append(ints, number, number+1)
		}
	}
	base := typ
	for base.IsCollectionType() {
		base = base.ElementType()
	}
	var out []cty.Value
	switch {
	case base == cty.Number:
		for _, number := range append(ints, 1, 5, 10, 60, 100, 300, 1024, 3600, 86400) {
			out = append(out, sampleType(typ, "", number))
		}
	case base == cty.String || base == cty.DynamicPseudoType:
		for _, text := range append(texts, plainTexts...) {
			out = append(out, sampleType(typ, text, 1))
		}
	case base == cty.Bool && typ == cty.Bool:
		out = append(out, cty.True, cty.False)
	default:
		for _, text := range append(texts, plainTexts...) {
			out = append(out, sampleType(typ, text, 1))
		}
	}
	return out
}
