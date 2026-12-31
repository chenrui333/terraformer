// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"encoding/json"
	"errors"
	"go/ast"
	"go/token"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Rules is what discovery adds to a resource before the shared code converts
// its state.
type Rules struct {
	Empty  []string `json:"empty,omitempty"`  // AllowEmptyValues
	Ignore []string `json:"ignore,omitempty"` // IgnoreKeys
	// Fields has the arguments that discovery writes itself. The source shows
	// only constant values. The others are null here.
	Fields map[string]json.RawMessage `json:"fields,omitempty"`
}

// Discovery is what the source of a provider package shows about its types.
type Discovery struct {
	// Rules has each set of rules that discovery can give to a type.
	Rules map[string][]Rules `json:"rules"`
	// Unclear says why the source does not show the rules of a type.
	Unclear map[string]string `json:"unclear"`
}

const (
	maxConditions   = 3 // for one resource
	maxFields       = 4 // that depend on a condition
	maxAlternatives = 8
	maxDepth        = 8 // calls
)

// ReadDiscovery follows each resource from its constructor to its last change.
// It only reads the source. Where a condition decides, it lists both results, so
// it can name too many rules, but not too few.
func ReadDiscovery(directory string, kinds []string) (Discovery, error) {
	s, err := readSource(directory, kinds)
	if err != nil {
		return Discovery{}, err
	}
	r := &reader{source: s, rules: make(map[string][]Rules), unclear: make(map[string]string), seen: make(map[ast.Node]bool)}
	for name, arguments := range map[string]int{"NewSimpleResource": 5, "NewResource": 7} {
		for _, site := range s.calls[name] {
			if len(site.at.Args) == arguments {
				r.follow(&trace{create: site.at, frames: []frame{site}})
			}
		}
	}
	r.applyLoose()
	r.applyGuesses()
	for kind := range r.unclear {
		delete(r.rules, kind)
	}
	return Discovery{r.rules, r.unclear}, nil
}

type reader struct {
	*source
	rules   map[string][]Rules
	unclear map[string]string
	guesses []outcome         // of resources whose type is a variable
	seen    map[ast.Node]bool // changes that belong to a known resource
}

// A trace is one way of a resource through the package: from its constructor
// out to the last function that returns it.
type trace struct {
	create  *ast.CallExpr
	frames  []frame // from the inside to the outside
	changes []adjustment
}

// An adjustment is one assignment to a field of a resource.
type adjustment struct {
	node  *ast.AssignStmt
	field string
	key   ast.Expr // of an additional field
	value ast.Expr
	level int  // of the frame that has the statement
	env   *env // for a function that got the resource as an argument
	maybe bool
}

// An env evaluates parameters with the arguments of a call.
type env struct {
	fn   *function
	call *ast.CallExpr
	up   *env // where the arguments are evaluated
}

// environments builds the environment of each frame.
func (t *trace) environments() []*env {
	out := make([]*env, len(t.frames))
	for i := len(t.frames) - 1; i >= 0; i-- {
		out[i] = &env{fn: t.frames[i].fn}
		if i+1 < len(t.frames) {
			out[i].call, out[i].up = t.frames[i+1].at, out[i+1]
		}
	}
	return out
}

var (
	errCaller = errors.New("depends on the caller")
	errSource = errors.New("the source does not show the value")
)

// An outcome is a set of rules with the conditions that can change it.
type outcome struct {
	rules []Rules
	err   error
}

func (r *reader) follow(t *trace) {
	level := len(t.frames) - 1
	last := t.frames[level]
	name, scope, returned := r.holder(last)
	if name != "" {
		t.changes = append(slices.Clip(t.changes), r.changesOf(last.fn, name, scope, last.at, level, nil, 0)...)
	}
	envs := t.environments()
	kindArg, emptyArg := t.create.Args[2], t.create.Args[4]
	var fieldsArg ast.Expr
	if len(t.create.Args) == 7 {
		emptyArg, fieldsArg = t.create.Args[5], t.create.Args[6]
	}
	kinds, kindErr := r.texts(kindArg, envs[0], 0)
	result, resultErr := r.evaluate(t, envs, emptyArg, fieldsArg)
	if returned || errors.Is(kindErr, errCaller) || errors.Is(resultErr, errCaller) {
		followed := false
		if len(t.frames) < maxDepth {
			for _, caller := range r.calls[last.fn.name] {
				if r.reaches(caller.at, caller.fn, last.fn) && !slices.ContainsFunc(t.frames, func(f frame) bool { return f.fn == caller.fn }) {
					followed = true
					r.follow(&trace{create: t.create, frames: append(slices.Clip(t.frames), caller), changes: t.changes})
				}
			}
		}
		if followed {
			return
		}
	}
	found := outcome{result, resultErr}
	if kindErr == nil {
		for _, kind := range kinds {
			if r.kinds[kind] {
				r.record(kind, found)
			}
		}
		return
	}
	// The type is a variable. The functions around it usually name the types that
	// it can have, or else its file does.
	r.guesses = append(r.guesses, found)
	for _, f := range t.frames {
		if named := r.names(f.fn.body); len(named) != 0 {
			for kind := range named {
				r.record(kind, found)
			}
			return
		}
	}
	for kind := range r.names(t.frames[0].fn.file) {
		r.record(kind, found)
	}
}

func (r *reader) record(kind string, o outcome) {
	if o.err != nil {
		r.refuse(kind, o.err.Error())
		return
	}
	for _, rules := range o.rules {
		rules = rules.clone()
		delete(rules.Fields, "depends_on") // It has no effect on a plan.
		rules.Empty = slices.DeleteFunc(rules.Empty, func(pattern string) bool { return pattern == "" })
		r.rules[kind] = append(r.rules[kind], rules)
	}
	r.rules[kind] = distinct(r.rules[kind])
	if len(r.rules[kind]) > maxAlternatives {
		r.refuse(kind, "too many conditions")
	}
}

func (r *reader) refuse(kind, reason string) {
	if old, ok := r.unclear[kind]; !ok || reason < old { // The order of the files must not matter.
		r.unclear[kind] = reason
	}
}

func distinct(rules []Rules) []Rules {
	text := func(r Rules) string { raw, _ := json.Marshal(r); return string(raw) }
	slices.SortFunc(rules, func(a, b Rules) int { return strings.Compare(text(a), text(b)) })
	return slices.CompactFunc(rules, func(a, b Rules) bool { return text(a) == text(b) })
}

// applyGuesses handles the types of this provider that no resource names. Each
// one has to come from a resource whose type is a variable.
func (r *reader) applyGuesses() {
	named := make(map[string]bool)
	for _, body := range r.bodies {
		maps.Copy(named, r.names(body))
	}
	providers := make(map[string]bool)
	for kind := range named {
		provider, _, _ := strings.Cut(kind, "_")
		providers[provider] = true
	}
	for kind := range r.kinds {
		if provider, _, _ := strings.Cut(kind, "_"); !providers[provider] || r.rules[kind] != nil || r.unclear[kind] != "" {
			continue
		}
		for _, o := range r.guesses {
			r.record(kind, o)
		}
	}
}

// evaluate lists the rules after each combination of conditions.
func (r *reader) evaluate(t *trace, envs []*env, empty, fields ast.Expr) ([]Rules, error) {
	lists, err := r.lists(empty, envs[0], 0)
	if err != nil {
		return nil, err
	}
	always, sometimes, err := r.fields(fields, envs[0], 0, 0)
	if err != nil {
		return nil, err
	}
	if len(sometimes) > maxFields {
		return nil, errors.New("too many conditions")
	}
	var out []Rules
	for _, list := range lists {
		combinations := []Rules{Rules{Empty: list, Fields: always}.clone()}
		for _, key := range slices.Sorted(maps.Keys(sometimes)) { // Each condition can hold alone.
			for _, rules := range slices.Clone(combinations) {
				more := rules.clone()
				more.Fields[key] = sometimes[key]
				combinations = append(combinations, more)
			}
		}
		out = append(out, combinations...)
	}
	conditions := 0
	for _, c := range t.changes {
		in := c.env
		if in == nil {
			in = envs[c.level]
		} else {
			in = in.within(envs[c.level])
		}
		var next []Rules
		for _, rules := range out {
			changed, err := r.apply(rules, c, in)
			if err != nil {
				return nil, err
			}
			next = append(next, changed...)
		}
		if c.maybe {
			if conditions++; conditions > maxConditions {
				return nil, errors.New("too many conditions")
			}
			next = append(next, out...)
		}
		out = next
	}
	return out, nil
}

// within puts the outermost call of a chain into another environment.
func (in *env) within(outer *env) *env {
	if in == nil {
		return outer
	}
	return &env{fn: in.fn, call: in.call, up: in.up.within(outer)}
}

func (r Rules) clone() Rules {
	next := Rules{slices.Clone(r.Empty), slices.Clone(r.Ignore), maps.Clone(r.Fields)}
	if next.Fields == nil {
		next.Fields = make(map[string]json.RawMessage)
	}
	return next
}

// apply lists what an adjustment can make of the rules.
func (r *reader) apply(rules Rules, c adjustment, in *env) ([]Rules, error) {
	if c.key != nil {
		key, err := r.text(c.key, in)
		if err != nil {
			return nil, err
		}
		next := rules.clone()
		next.Fields[key] = r.literal(c.value, in)
		return []Rules{next}, nil
	}
	if c.field == "AdditionalFields" {
		always, sometimes, err := r.fields(c.value, in, 0, 0)
		if err == nil && len(sometimes) != 0 {
			err = errSource
		}
		next := rules.clone()
		next.Fields = always
		return []Rules{next}, err
	}
	value, add := c.value, false
	if call, ok := value.(*ast.CallExpr); ok && calls(call, "append") && len(call.Args) != 0 {
		if first, ok := call.Args[0].(*ast.SelectorExpr); ok && first.Sel.Name == c.field {
			rest := *call
			rest.Args = append([]ast.Expr{ast.NewIdent("nil")}, call.Args[1:]...)
			value, add = &rest, true
		}
	}
	lists, err := r.lists(value, in, 0)
	if err != nil {
		return nil, err
	}
	var out []Rules
	for _, list := range lists {
		next := rules.clone()
		target := &next.Ignore
		if c.field == "AllowEmptyValues" {
			target = &next.Empty
		}
		if !add {
			*target = nil
		}
		*target = append(*target, list...)
		out = append(out, next)
	}
	return out, nil
}

// holder finds the variable that gets the resource of a call, and the part of the
// function where it exists. It also tells if the function returns it.
func (r *reader) holder(f frame) (name string, scope ast.Node, returned bool) {
	index := r.position(f)
	ast.Inspect(f.fn.body, func(node ast.Node) bool {
		if node == nil || !contains(node, f.at) {
			return false
		}
		switch node := node.(type) {
		case *ast.BlockStmt, *ast.CaseClause, *ast.CommClause:
			scope = node
		case *ast.IfStmt:
			if node.Init != nil && contains(node.Init, f.at) {
				scope = node
			}
		case *ast.AssignStmt:
			if len(node.Rhs) == 1 && node.Rhs[0] == f.at && index < len(node.Lhs) {
				if id, ok := node.Lhs[index].(*ast.Ident); ok && id.Name != "_" {
					name = id.Name
				}
				if node.Tok != token.DEFINE {
					scope = f.fn.body
				}
			}
		}
		return true
	})
	for _, statement := range f.fn.returns() {
		if slices.ContainsFunc(statement.Results, func(value ast.Expr) bool { return value == f.at || name != "" && isIdent(value, name) }) {
			returned = true
		}
	}
	return name, scope, returned
}

// position is the place of the resource in the results of the called function.
func (r *reader) position(f frame) int {
	for _, callee := range r.called(f.at) {
		if r.reaches(f.at, f.fn, callee) && callee.results != nil {
			at := 0
			for _, field := range callee.results.List {
				if isResource(field.Type) {
					return at
				}
				at += max(1, len(field.Names))
			}
		}
	}
	return 0
}

func isResource(typ ast.Expr) bool {
	if star, ok := typ.(*ast.StarExpr); ok {
		typ = star.X
	}
	selector, ok := typ.(*ast.SelectorExpr)
	return ok && selector.Sel.Name == "Resource"
}

func contains(outer, inner ast.Node) bool {
	return outer.Pos() <= inner.Pos() && inner.End() <= outer.End()
}

// changesOf lists the assignments to the fields of a resource after a call that
// returns it. With a nil call, the resource is a parameter.
func (r *reader) changesOf(f *function, name string, scope ast.Node, after *ast.CallExpr, level int, inner *env, depth int) []adjustment {
	var start []ast.Node
	if after != nil {
		start = branches(f.body, after)
	}
	var out []adjustment
	var left bool // a statement before can return the resource
	guarded := f.guarded(after)
	conditional := func(node ast.Node) bool {
		path := slices.DeleteFunc(branches(f.body, node), func(branch ast.Node) bool { return guarded[branch] })
		return left || len(path) > len(start) || !slices.Equal(path, start[:len(path)])
	}
	ast.Inspect(scope, func(node ast.Node) bool {
		if node == nil || after != nil && node.Pos() < after.End() {
			return node != nil
		}
		switch node := node.(type) {
		case *ast.ReturnStmt:
			if slices.ContainsFunc(node.Results, func(value ast.Expr) bool { return isIdent(value, name) }) {
				left = true
			}
		case *ast.AssignStmt:
			for i, target := range node.Lhs {
				if len(node.Rhs) != len(node.Lhs) {
					break
				}
				c := adjustment{node: node, value: node.Rhs[i], level: level, env: inner}
				if index, ok := target.(*ast.IndexExpr); ok {
					target, c.key = index.X, index.Index
				}
				if field, ok := target.(*ast.SelectorExpr); ok && discoveryFields[field.Sel.Name] && isIdent(field.X, name) {
					c.field, c.maybe = field.Sel.Name, conditional(node)
					r.seen[node] = true
					out = append(out, c)
				}
			}
		case *ast.CallExpr:
			for i, arg := range node.Args {
				if address, ok := arg.(*ast.UnaryExpr); ok && address.Op == token.AND {
					arg = address.X
				}
				if !isIdent(arg, name) || depth > maxDepth {
					continue
				}
				for _, callee := range r.called(node) {
					if i < len(callee.params) && r.reaches(node, f, callee) && r.changes(callee.body) {
						for _, c := range r.changesOf(callee, callee.params[i], callee.body, nil, level, &env{fn: callee, call: node, up: inner}, depth+1) {
							c.maybe = c.maybe || conditional(node)
							out = append(out, c)
						}
					}
				}
			}
		}
		return true
	})
	return out
}

// guarded lists the branches where a call has returned a resource, such as the
// body of "if r, ok := build(); ok". The others have none to change.
func (f *function) guarded(call *ast.CallExpr) map[ast.Node]bool {
	found := make(map[ast.Node]bool)
	if call == nil {
		return found
	}
	var results []ast.Expr
	ast.Inspect(f.body, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			if len(node.Rhs) == 1 && node.Rhs[0] == call {
				results = node.Lhs
			}
		case *ast.IfStmt:
			if node.Init != nil && contains(node.Init, call) {
				found[node.Body] = true
			}
			if condition, ok := node.Cond.(*ast.Ident); ok && slices.ContainsFunc(results, func(result ast.Expr) bool { return isIdent(result, condition.Name) }) {
				found[node.Body] = true
			}
		}
		return true
	})
	return found
}

func isIdent(value ast.Expr, name string) bool {
	if star, ok := value.(*ast.StarExpr); ok {
		value = star.X
	}
	id, ok := value.(*ast.Ident)
	return ok && id.Name == name
}

// branches lists the conditional parts of a function around a node. A condition
// that has the node itself, such as "if r, ok := build(); ok", does not count.
func branches(body, node ast.Node) (out []ast.Node) {
	ast.Inspect(body, func(outer ast.Node) bool {
		if outer == nil || !contains(outer, node) {
			return false
		}
		switch outer := outer.(type) {
		case *ast.IfStmt:
			if outer.Init != nil && contains(outer.Init, node) || contains(outer.Cond, node) {
				return true
			}
			if contains(outer.Body, node) {
				out = append(out, outer.Body)
			} else if outer.Else != nil && contains(outer.Else, node) {
				out = append(out, outer.Else)
			}
		case *ast.CaseClause, *ast.CommClause, *ast.FuncLit, *ast.ForStmt, *ast.RangeStmt:
			out = append(out, outer)
		}
		return true
	})
	return out
}

// reaches tells if a call can be one of this function.
func (r *reader) reaches(call *ast.CallExpr, from, to *function) bool {
	switch callee := call.Fun.(type) {
	case *ast.Ident:
		return to.receiver == "" && callee.Name == to.name
	case *ast.SelectorExpr:
		if to.receiver == "" || callee.Sel.Name != to.name {
			return false
		}
		if from.self != "" && isIdent(callee.X, from.self) && r.methods[to.name][from.receiver] {
			return from.receiver == to.receiver
		}
		return true
	}
	return false
}

// text evaluates a text that has only one value.
func (r *reader) text(value ast.Expr, in *env) (string, error) {
	texts, err := r.texts(value, in, 0)
	if err == nil && len(texts) != 1 {
		err = errSource
	}
	if err != nil {
		return "", err
	}
	return texts[0], nil
}

// texts lists the constants that a text can be.
func (r *reader) texts(value ast.Expr, in *env, depth int) ([]string, error) {
	switch value := value.(type) {
	case *ast.BasicLit:
		text, err := strconv.Unquote(value.Value)
		if err != nil {
			return nil, errSource
		}
		return []string{text}, nil
	case *ast.ParenExpr:
		return r.texts(value.X, in, depth)
	case *ast.BinaryExpr:
		left, err := r.texts(value.X, in, depth)
		right, other := r.texts(value.Y, in, depth)
		if err = cmpErr(err, other); err != nil {
			return nil, err
		}
		var out []string
		for _, a := range left {
			for _, b := range right {
				out = append(out, a+b)
			}
		}
		return out, nil
	case *ast.CallExpr:
		if calls(value, "Sprintf") && len(value.Args) != 0 {
			return r.format(value, in, depth)
		}
	case *ast.Ident, *ast.SelectorExpr:
		return each(r, value, in, depth, func(value ast.Expr, in *env, depth int) ([]string, error) {
			if value == nil {
				return []string{""}, nil
			}
			return r.texts(value, in, depth)
		})
	}
	return nil, errSource
}

// format evaluates Sprintf with texts.
func (r *reader) format(call *ast.CallExpr, in *env, depth int) ([]string, error) {
	out, err := r.texts(call.Args[0], in, depth)
	for _, arg := range call.Args[1:] {
		texts, other := r.texts(arg, in, depth)
		if err = cmpErr(err, other); err != nil {
			return nil, err
		}
		var next []string
		for _, format := range out {
			for _, text := range texts {
				next = append(next, strings.Replace(format, "%s", text, 1))
			}
		}
		out = next
	}
	if slices.ContainsFunc(out, func(text string) bool { return strings.Contains(text, "%") }) {
		return nil, errSource
	}
	return out, err
}

// each evaluates all values that a name can have.
func each[T any](r *reader, name ast.Expr, in *env, depth int, evaluate func(ast.Expr, *env, int) ([]T, error)) ([]T, error) {
	if depth > maxDepth {
		return nil, errSource
	}
	values, err := r.resolve(name, in)
	if err != nil {
		return nil, err
	}
	var out []T
	for _, v := range values {
		some, err := evaluate(v.value, v.in, depth+1)
		if err != nil {
			return nil, err
		}
		out = append(out, some...)
	}
	if len(out) > maxAlternatives {
		return nil, errSource
	}
	return out, nil
}

func cmpErr(errs ...error) error {
	for _, target := range []error{errSource, errCaller} {
		for _, err := range errs {
			if errors.Is(err, target) {
				return target
			}
		}
	}
	return nil
}

// A setting is one value that a name can have. It is nil for the zero value.
type setting struct {
	value ast.Expr
	in    *env
}

// resolve finds the values of a name: an argument, a local variable, a package
// value, or a field of a struct.
func (r *reader) resolve(name ast.Expr, in *env) ([]setting, error) {
	if selector, ok := name.(*ast.SelectorExpr); ok {
		return r.resolveField(selector, in)
	}
	id := name.(*ast.Ident)
	if in != nil {
		if set := in.fn.assignments(id.Name); len(set) != 0 || slices.Contains(in.fn.params, id.Name) || in.fn.declares(id.Name) {
			return in.reaching(id, set)
		}
	}
	if value := r.values[id.Name]; value != nil {
		return []setting{{value, nil}}, nil
	}
	return nil, errSource
}

// argument returns what a call passes for a parameter.
func (in *env) argument(index int) (setting, error) {
	switch {
	case in.call == nil:
		return setting{}, errCaller
	case in.fn.variadic && index == len(in.fn.params)-1 && !in.call.Ellipsis.IsValid():
		return setting{&ast.CompositeLit{Elts: in.call.Args[min(index, len(in.call.Args)):]}, in.up}, nil
	case index >= len(in.call.Args):
		return setting{}, errSource // One call for all arguments.
	}
	return setting{in.call.Args[index], in.up}, nil
}

// reaching lists the assignments that a use of a variable can see: the last one
// that always runs, and the later ones that depend on a condition.
func (in *env) reaching(id *ast.Ident, set []*ast.AssignStmt) ([]setting, error) {
	f := in.fn
	if !id.Pos().IsValid() {
		return nil, errSource
	}
	here := branches(f.body, id)
	out := []setting{{nil, in}} // var x string
	defined := f.zero(id.Name)
	var missing error // of an argument that no assignment replaces
	if index := slices.Index(f.params, id.Name); index >= 0 {
		var first setting
		first, missing = in.argument(index)
		out, defined = []setting{first}, true
	}
	for _, assign := range set {
		if assign.Lhs[0].Pos() > id.Pos() {
			for _, branch := range here { // The next turn of a loop sees it.
				switch branch.(type) {
				case *ast.ForStmt, *ast.RangeStmt:
					if contains(branch, assign.Lhs[0]) && !defined {
						return nil, errSource
					}
				}
			}
			continue
		}
		if assign.Rhs[len(assign.Rhs)-1].End() > id.Pos() && assign.Tok == token.DEFINE {
			return nil, errSource // Another variable with the same name.
		}
		if assign.Rhs[len(assign.Rhs)-1].End() > id.Pos() {
			continue // x = append(x, "a")
		}
		value := setting{nil, in}
		for i, target := range assign.Lhs {
			if isIdent(target, id.Name) && len(assign.Lhs) == len(assign.Rhs) {
				value.value = assign.Rhs[i]
			}
		}
		if value.value == nil {
			return nil, errSource
		}
		path := branches(f.body, assign.Lhs[0])
		if len(path) <= len(here) && slices.Equal(path, here[:len(path)]) {
			out, missing, defined = nil, nil, true // Nothing before it is left.
		} else if assign.Tok == token.DEFINE {
			continue // It exists only in that branch.
		}
		out = append(out, value)
	}
	if !defined {
		return nil, errSource // A parameter of a literal, or the variable of a loop.
	}
	return out, missing
}

// resolveField looks into the literals of a struct.
func (r *reader) resolveField(selector *ast.SelectorExpr, in *env) ([]setting, error) {
	id, ok := selector.X.(*ast.Ident)
	if !ok || in == nil {
		return nil, errSource
	}
	var literals []setting
	if id.Name == in.fn.self && in.fn.self != "" {
		for _, literal := range r.literals[in.fn.receiver] {
			literals = append(literals, setting{literal.value, &env{fn: literal.fn}})
		}
	} else {
		found, err := r.resolve(id, in)
		if err != nil {
			return nil, err
		}
		literals = found
	}
	var out []setting
	for _, l := range literals {
		value := l.value
		if address, ok := value.(*ast.UnaryExpr); ok {
			value = address.X
		}
		literal, ok := value.(*ast.CompositeLit)
		if !ok {
			return nil, errSource
		}
		field := setting{nil, l.in}
		for _, element := range literal.Elts {
			pair, ok := element.(*ast.KeyValueExpr)
			if !ok {
				return nil, errSource
			}
			if isIdent(pair.Key, selector.Sel.Name) {
				field.value = pair.Value
			}
		}
		out = append(out, field)
	}
	if users := r.sets[selector.Sel.Name]; len(out) == 0 || users[id.Name] || id.Name == in.fn.self && len(users) != 0 {
		return nil, errSource
	}
	return out, nil
}

// lists evaluates each list of constant texts that a value can be.
func (r *reader) lists(value ast.Expr, in *env, depth int) ([][]string, error) {
	switch value := value.(type) {
	case nil:
		return [][]string{nil}, nil
	case *ast.Ident, *ast.SelectorExpr:
		if isIdent(value, "nil") {
			return [][]string{nil}, nil
		}
		return each(r, value, in, depth, r.lists)
	case *ast.CompositeLit:
		out := [][]string{nil}
		for _, element := range value.Elts {
			texts, err := r.texts(element, in, depth)
			if err != nil {
				return nil, err
			}
			var more [][]string
			for _, text := range texts {
				more = append(more, []string{text})
			}
			if out = product(out, more); len(out) > maxAlternatives {
				return nil, errSource
			}
		}
		return out, nil
	case *ast.CallExpr:
		if calls(value, "Clone") && len(value.Args) == 1 {
			return r.lists(value.Args[0], in, depth)
		}
		if calls(value, "append") && len(value.Args) != 0 {
			first, err := r.lists(value.Args[0], in, depth)
			var rest ast.Expr = &ast.CompositeLit{Elts: value.Args[1:]}
			if value.Ellipsis.IsValid() {
				rest = value.Args[len(value.Args)-1]
			}
			more, other := r.lists(rest, in, depth)
			return product(first, more), cmpErr(err, other)
		}
		// A function that only returns a list.
		if callee := r.callee(value, in); callee != nil && len(callee.body.List) == 1 && depth < maxDepth {
			if statement, ok := callee.body.List[0].(*ast.ReturnStmt); ok && len(statement.Results) == 1 {
				return r.lists(statement.Results[0], &env{fn: callee, call: value, up: in}, depth+1)
			}
		}
	}
	return nil, errSource
}

func product(left, right [][]string) (out [][]string) {
	for _, a := range left {
		for _, b := range right {
			out = append(out, append(slices.Clip(a), b...))
		}
	}
	return out
}

// callee finds the only function of the package that a call can mean.
func (r *reader) callee(call *ast.CallExpr, in *env) *function {
	from := &function{}
	if in != nil {
		from = in.fn
	}
	var found *function
	for _, f := range r.called(call) {
		if r.reaches(call, from, f) {
			if found != nil {
				return nil
			}
			found = f
		}
	}
	return found
}

type fieldMap = map[string]json.RawMessage

// fields evaluates a map of arguments. The second map has those that depend on a
// condition.
func (r *reader) fields(value ast.Expr, in *env, result, depth int) (always, sometimes fieldMap, err error) {
	if depth > maxDepth {
		return nil, nil, errSource
	}
	switch value := value.(type) {
	case nil:
		return fieldMap{}, nil, nil
	case *ast.CompositeLit:
		always = make(fieldMap)
		for _, element := range value.Elts {
			pair, ok := element.(*ast.KeyValueExpr)
			if !ok {
				return nil, nil, errSource
			}
			key, err := r.text(pair.Key, in)
			if err != nil {
				return nil, nil, err
			}
			always[key] = r.literal(pair.Value, in)
		}
		return always, nil, nil
	case *ast.Ident:
		if value.Name == "nil" {
			return fieldMap{}, nil, nil
		}
		if in != nil && !slices.Contains(in.fn.params, value.Name) {
			if set := in.fn.assignments(value.Name); len(set) != 0 || in.fn.declares(value.Name) {
				return r.localFields(value.Name, set, in, depth)
			}
		}
		found, err := r.resolve(value, in)
		if err == nil && in != nil && in.fn.indexes(value.Name) {
			err = errSource
		}
		if err != nil {
			return nil, nil, err
		}
		for i, v := range found {
			some, more, err := r.fields(v.value, v.in, 0, depth+1)
			if err != nil {
				return nil, nil, err
			}
			if i == 0 {
				always, sometimes = some, more
			} else {
				always, sometimes = either(always, sometimes, some, more)
			}
		}
		return always, sometimes, nil
	case *ast.CallExpr:
		if calls(value, "make") {
			return fieldMap{}, nil, nil
		}
		callee := r.callee(value, in)
		if callee == nil {
			return nil, nil, errSource
		}
		inner := &env{fn: callee, call: value, up: in}
		first := true
		for _, statement := range callee.returns() {
			if result >= len(statement.Results) {
				return nil, nil, errSource // One call for all results, or named ones.
			}
			some, more, err := r.fields(statement.Results[result], inner, 0, depth+1)
			if err != nil {
				return nil, nil, err
			}
			if first {
				always, sometimes, first = some, more, false
				continue
			}
			always, sometimes = either(always, sometimes, some, more)
		}
		if first {
			return nil, nil, errSource
		}
		return always, sometimes, nil
	}
	return nil, nil, errSource
}

// either merges the arguments of two branches.
func either(always, sometimes, other, more fieldMap) (both, one fieldMap) {
	both, one = make(fieldMap), make(fieldMap)
	for _, set := range []fieldMap{sometimes, more, always, other} {
		for key, value := range set {
			if old, ok := one[key]; ok && string(old) != string(value) {
				value = json.RawMessage("null")
			}
			one[key] = value
		}
	}
	for key := range always {
		if _, ok := other[key]; ok {
			both[key] = one[key]
			delete(one, key)
		}
	}
	return both, one
}

// localFields follows the changes of a variable that has a map.
func (r *reader) localFields(name string, set []*ast.AssignStmt, in *env, depth int) (always, sometimes fieldMap, err error) {
	always, sometimes = make(fieldMap), make(fieldMap)
	for _, assign := range set {
		value, result := assign.Rhs[0], 0
		for i, target := range assign.Lhs {
			if isIdent(target, name) {
				if result = i; len(assign.Rhs) == len(assign.Lhs) {
					value, result = assign.Rhs[i], 0
				}
			}
		}
		some, more, err := r.fields(value, in, result, depth+1)
		if err != nil {
			return nil, nil, err
		}
		if len(branches(in.fn.body, assign)) == 0 {
			always, sometimes = some, maps.Clone(more)
		} else {
			always, sometimes = either(always, sometimes, some, more)
		}
		if sometimes == nil {
			sometimes = make(fieldMap)
		}
	}
	start := []ast.Node(nil)
	if len(set) != 0 {
		start = branches(in.fn.body, set[0])
	}
	ast.Inspect(in.fn.body, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			for i, target := range node.Lhs {
				index, ok := target.(*ast.IndexExpr)
				if !ok || !isIdent(index.X, name) {
					continue
				}
				if copied := in.fn.rangeOver(index); copied != nil { // It copies another map.
					some, more, failure := r.fields(copied, in, 0, depth+1)
					err = cmpErr(err, failure)
					for _, set := range []fieldMap{some, more} {
						for key := range set {
							sometimes[key] = json.RawMessage("null")
						}
					}
					continue
				}
				key, failure := r.text(index.Index, in)
				if failure != nil || len(node.Rhs) != len(node.Lhs) {
					err = cmpErr(err, failure, errSource)
					continue
				}
				if slices.Equal(branches(in.fn.body, node), start) {
					always[key] = r.literal(node.Rhs[i], in)
					delete(sometimes, key)
				} else if _, ok := always[key]; ok {
					always[key] = json.RawMessage("null")
				} else {
					sometimes[key] = r.literal(node.Rhs[i], in)
				}
			}
		case *ast.CallExpr:
			for i, arg := range node.Args {
				if !isIdent(arg, name) {
					continue
				}
				if calls(node, "delete") || calls(node, "Copy") {
					err = errSource
				}
				for _, callee := range r.called(node) { // It could add more.
					if i < len(callee.params) && r.reaches(node, in.fn, callee) {
						for _, index := range callee.indexed(callee.params[i]) {
							key, failure := r.text(index.Index, &env{fn: callee, call: node, up: in})
							err = cmpErr(err, failure)
							sometimes[key] = json.RawMessage("null")
						}
					}
				}
			}
		}
		return true
	})
	return always, sometimes, err
}

// literal returns a constant as JSON, and null for any other value.
func (r *reader) literal(value ast.Expr, in *env) json.RawMessage {
	unknown := json.RawMessage("null")
	switch value := value.(type) {
	case *ast.BasicLit:
		if number, err := strconv.ParseInt(value.Value, 0, 64); err == nil && value.Kind == token.INT {
			return json.RawMessage(strconv.FormatInt(number, 10))
		}
	case *ast.Ident:
		if value.Name == "true" || value.Name == "false" {
			return json.RawMessage(value.Name)
		}
	}
	text, err := r.text(value, in)
	if err != nil || strings.Contains(text, "${") { // A reference to another object.
		return unknown
	}
	raw, err := json.Marshal(text)
	if err != nil {
		return unknown
	}
	return raw
}

// applyLoose handles changes of resources that no trace has reached, for example
// in a loop over all of them. They can concern each type that the function names.
func (r *reader) applyLoose() {
	hooks := r.hooks()
	for _, f := range r.all {
		if hooks[f] {
			continue // The check runs them.
		}
		ast.Inspect(f.body, func(node ast.Node) bool {
			assign, ok := node.(*ast.AssignStmt)
			if !ok || r.seen[assign] {
				return true
			}
			for i, target := range assign.Lhs {
				c := adjustment{node: assign}
				if index, ok := target.(*ast.IndexExpr); ok {
					target, c.key = index.X, index.Index
				}
				field, ok := target.(*ast.SelectorExpr)
				if !ok || !discoveryFields[field.Sel.Name] {
					continue
				}
				c.field = field.Sel.Name
				if len(assign.Rhs) == len(assign.Lhs) {
					c.value = assign.Rhs[i]
				}
				for kind := range r.around(f) {
					r.loose(kind, c, &env{fn: f})
				}
			}
			return true
		})
		// A resource can also come from a literal.
		ast.Inspect(f.body, func(node ast.Node) bool {
			if pair, ok := node.(*ast.KeyValueExpr); ok {
				if key, ok := pair.Key.(*ast.Ident); ok && discoveryFields[key.Name] && !r.empty(pair.Value) {
					for kind := range r.around(f) {
						r.refuse(kind, "a literal has the rules")
					}
				}
			}
			return true
		})
	}
}

func (r *reader) loose(kind string, c adjustment, in *env) {
	if r.unclear[kind] != "" {
		return
	}
	for _, rules := range slices.Clone(r.rules[kind]) {
		changed, err := r.apply(rules, c, in)
		if err != nil || c.value == nil {
			r.refuse(kind, "a later change depends on other values")
			return
		}
		r.record(kind, outcome{rules: changed})
	}
}

// around lists the types that a function names, or else its callers.
func (r *reader) around(f *function) map[string]bool {
	found, visited := make(map[string]bool), make(map[*function]bool)
	var visit func(*function)
	visit = func(f *function) {
		if visited[f] {
			return
		}
		visited[f] = true
		if named := r.names(f.body); len(named) != 0 {
			maps.Copy(found, named)
			return
		}
		for _, caller := range r.users[f.name] {
			visit(caller)
		}
	}
	visit(f)
	return found
}

// hooks lists the functions that only run after the conversion.
func (r *reader) hooks() map[*function]bool {
	late := make(map[*function]bool)
	for changed := true; changed; {
		changed = false
		for _, f := range r.all {
			if late[f] {
				continue
			}
			is := strings.HasPrefix(f.name, "PostConvertHook")
			if !is && f.name != "InitResources" {
				callers := r.users[f.name]
				is = len(callers) != 0 && !slices.ContainsFunc(callers, func(caller *function) bool { return caller != f && !late[caller] })
			}
			if is {
				late[f], changed = true, true
			}
		}
	}
	return late
}
