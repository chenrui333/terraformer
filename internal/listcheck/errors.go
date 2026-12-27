// SPDX-License-Identifier: Apache-2.0

package listcheck

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"regexp"
	"slices"
	"strings"
)

// swallowed is the name that an exemption uses for a dropped error.
const swallowed = "error"

// Conditions with one of these words accept only an object that does not exist.
var absence = regexp.MustCompile(`(?i)not_?found|not_?exist|no_?such|absent|missing|deleted|no_?pages|^(404|410|done|eof|gone|statusgone)$`)

// A helper that also accepts one of these hides more than an absent object.
var refusal = regexp.MustCompile(`(?i)denied|forbidden|unauthori[sz]ed|permission|unavailable|unsupported|not_?(enabled|supported|allowed|available)|disabled|^(401|403|405|429|50\d)$|internalservererror|methodnotallowed|toomany`)

// These packages parse, build or format local values.
var local = names("bytes", "crypto/tls", "crypto/x509", "encoding/base64", "errors", "fmt", "hash", "html/template", "io/fs", "net", "net/netip", "net/url", "os",
	"path", "path/filepath", "regexp", "strconv", "strings", "text/template", "time", "unicode/utf8",
	"golang.org/x/text/secure/precis", "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured")

// So do functions with one of these names. Trying another format after a
// failed one is not a lost read.
var conversion = regexp.MustCompile(`^(Parse|Marshal|Unmarshal|(Close|Decode)$)`)

// Packages whose functions print a message for the user.
var loggers = names("log", "log/slog", "github.com/hashicorp/go-hclog", "github.com/sirupsen/logrus", "go.uber.org/zap", "k8s.io/klog/v2")

// Methods of terraformutils.Service that put a skip in the import report.
// CountUnselected is not one of them: --strict-accept takes it, so it must not
// report a failed read.
var reporting = names("CountObjects", "CountSkipped", "CountUnread", "SkipResource")

// errors reports calls whose error can get lost on the way to the caller.
func (c *checker) errors(declaration ast.Decl) {
	if function, ok := declaration.(*ast.FuncDecl); ok {
		c.handler(function)
	}
	ast.Inspect(declaration, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.ExprStmt:
			if call, ok := ast.Unparen(node.X).(*ast.CallExpr); ok && c.failure(call) >= 0 {
				c.dropped(call)
			}
		case *ast.GoStmt:
			if c.failure(node.Call) >= 0 {
				c.dropped(node.Call)
			}
		case *ast.DeferStmt:
			if c.failure(node.Call) >= 0 {
				c.dropped(node.Call)
			}
		case *ast.RangeStmt:
			c.iteration(node)
		case *ast.AssignStmt:
			c.assignment(node, node.Lhs, node.Rhs)
		case *ast.ValueSpec:
			targets := make([]ast.Expr, len(node.Names))
			for i, name := range node.Names {
				targets[i] = name
			}
			c.assignment(node, targets, node.Values)
		}
		return true
	})
}

// handler checks a function that decides what the error of its caller means,
// because the caller counts as handing the error on.
func (c *checker) handler(function *ast.FuncDecl) {
	if function.Body == nil || function.Type.Results == nil ||
		!slices.ContainsFunc(function.Type.Results.List, func(result *ast.Field) bool { return isError(c.Info.TypeOf(result.Type)) }) {
		return
	}
	for _, parameter := range function.Type.Params.List {
		if len(parameter.Names) != 1 || !isError(c.Info.TypeOf(parameter.Type)) {
			continue
		}
		f := &flow{checker: c, err: c.Info.Defs[parameter.Names[0]]}
		if f.list(function.Body.List, nil, exits{after: func() bool { return true }})() {
			c.finding(function.Name, swallowed, c.lostMessage(function.Name.Name))
		}
	}
}

func (c *checker) assignment(node ast.Node, targets, values []ast.Expr) {
	for i, value := range values {
		call, ok := ast.Unparen(value).(*ast.CallExpr)
		if !ok {
			continue
		}
		index := c.failure(call)
		if index < 0 {
			continue
		}
		if len(values) > 1 {
			index = i
		}
		target, ok := targets[index].(*ast.Ident)
		if !ok {
			continue // A field or an element outlives this function.
		}
		if target.Name == "_" || c.lost(node, c.Info.ObjectOf(target)) {
			c.dropped(call)
		}
	}
}

// iteration checks an iterator that yields an error with every item.
func (c *checker) iteration(loop *ast.RangeStmt) {
	signature, ok := c.Info.TypeOf(loop.X).Underlying().(*types.Signature)
	if !ok || signature.Params().Len() != 1 {
		return
	}
	yield, ok := signature.Params().At(0).Type().Underlying().(*types.Signature)
	if !ok || yield.Params().Len() != 2 || !isError(yield.Params().At(1).Type()) {
		return
	}
	name, ok := loop.Value.(*ast.Ident)
	if loop.Value != nil && !ok {
		return // A field or an element outlives this function.
	}
	if name == nil || name.Name == "_" {
		c.dropped(loop.X)
		return
	}
	err := c.Info.ObjectOf(name)
	if function, kind := c.enclosing(loop, err); function != nil {
		f := &flow{checker: c, err: err, result: named(c, kind, err)}
		again := func() bool { return true }
		if f.list(loop.Body.List, nil, exits{after: again, continues: again, breaks: f.following(loop, function)})() {
			c.dropped(loop.X)
		}
	}
}

func (c *checker) dropped(read ast.Expr) {
	name := "this call"
	if call, ok := ast.Unparen(read).(*ast.CallExpr); ok {
		if callee := c.callee(call); callee != nil {
			name = callee.Name()
		}
	}
	c.finding(read, swallowed, c.lostMessage(name))
}

func (c *checker) lostMessage(name string) string {
	return fmt.Sprintf("%s of %s can get lost, so a failed read looks like a complete import; return it, report it or add %q above", swallowed, name, directive+" "+swallowed+" <reason>")
}

// failure returns the index of the error in the results of a read, or -1.
func (c *checker) failure(call *ast.CallExpr) int {
	if c.Info.Types[call.Fun].IsType() {
		return -1
	}
	signature, ok := c.Info.TypeOf(call.Fun).Underlying().(*types.Signature)
	if !ok {
		return -1
	}
	callee := c.callee(call)
	if callee != nil && !c.remote(callee) && !c.decodesResponse(call, callee) || c.discards(call) {
		return -1
	}
	results := signature.Results()
	for i := range results.Len() {
		// Many SDKs return a pointer to their own error type in the last place.
		if t := results.At(i).Type(); isError(t) || i == results.Len()-1 && i > 0 && concrete(t) {
			return i
		}
	}
	return -1
}

func concrete(t types.Type) bool {
	_, pointer := types.Unalias(t).(*types.Pointer)
	return (pointer || types.IsInterface(t)) && fails(t)
}

// decodesResponse finds a decoder that reads the body of a response while it
// decodes, so that its error can be a failed read.
func (c *checker) decodesResponse(call *ast.CallExpr, callee *types.Func) bool {
	if callee.Name() != "Decode" {
		return false
	}
	found := false
	ast.Inspect(call.Fun, func(node ast.Node) bool {
		selector, ok := node.(*ast.SelectorExpr)
		found = found || ok && selector.Sel.Name == "Body"
		return !found
	})
	return found
}

// discards reports whether a call only drains a body, as clients do before
// they reuse a connection.
func (c *checker) discards(call *ast.CallExpr) bool {
	if len(call.Args) == 0 {
		return false
	}
	selector, ok := ast.Unparen(call.Args[0]).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	target := c.Info.Uses[selector.Sel]
	return target != nil && target.Pkg() != nil && target.Pkg().Path() == "io" && target.Name() == "Discard"
}

// remote reports whether a function can fail because of a service. A function
// of this repository can if anything that it calls can.
func (c *checker) remote(callee *types.Func) bool {
	if known, ok := c.reading[callee]; ok {
		return known
	}
	if conversion.MatchString(callee.Name()) || callee.Pkg() == nil || local[callee.Pkg().Path()] {
		return false
	}
	own, ok := c.functions[callee]
	if !ok || own.Body == nil {
		return true
	}
	c.reading[callee] = false // Recursion alone reads nothing.
	found := false
	ast.Inspect(own.Body, func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok && !found {
			found = own.owner.failure(call) >= 0
		}
		return !found
	})
	c.reading[callee] = found
	return found
}

func isError(t types.Type) bool {
	return t != nil && types.Identical(t, types.Universe.Lookup("error").Type())
}

// fails also accepts a concrete error, such as &NotFound{}.
func fails(t types.Type) bool {
	return t != nil && types.Implements(t, types.Universe.Lookup("error").Type().Underlying().(*types.Interface))
}

// flow follows one failed call. Every step assumes that the error is set.
type flow struct {
	*checker
	err        types.Object
	result     bool // A bare return hands the error to the caller.
	recognised bool // A condition on this path identified the failure.
}

// next continues after a statement and reports whether the error gets lost.
type next func() bool

type exits struct{ after, breaks, continues next }

func (c *checker) lost(assignment ast.Node, err types.Object) bool {
	function, kind := c.enclosing(assignment, err)
	if function == nil {
		return false
	}
	f := &flow{checker: c, err: err, result: named(c, kind, err)}
	return f.following(assignment, function)()
}

// enclosing returns the function whose code can still use the error, or nil
// for a package variable and for an error that is read outside of a closure.
func (c *checker) enclosing(node ast.Node, err types.Object) (ast.Node, *ast.FuncType) {
	for function := c.parents[node]; function != nil; function = c.parents[function] {
		switch function := function.(type) {
		case *ast.FuncDecl:
			if err.Pos() < function.Pos() || err.Pos() > function.End() {
				return nil, nil
			}
			return function, function.Type
		case *ast.FuncLit:
			if (err.Pos() < function.Pos() || err.Pos() > function.End()) && c.readAfter(function, err) {
				return nil, nil
			}
			return function, function.Type
		}
	}
	return nil, nil
}

// readAfter reports whether anything reads a variable after a closure, or
// before it in a loop around both.
func (c *checker) readAfter(closure *ast.FuncLit, variable types.Object) bool {
	from, scope := closure.End(), ast.Node(nil)
	for node := c.parents[closure]; node != nil; node = c.parents[node] {
		switch node := node.(type) {
		case *ast.ForStmt, *ast.RangeStmt:
			from = node.Pos()
		case *ast.FuncDecl:
			if named(c, node.Type, variable) {
				return true
			}
			scope = node.Body
		case *ast.FuncLit:
			if named(c, node.Type, variable) {
				return true
			}
		}
	}
	if scope == nil || variable.Pos() < scope.Pos() {
		return true // A package variable or a parameter.
	}
	return c.consults(scope, variable, func(name *ast.Ident) bool {
		return name.Pos() >= from && (name.Pos() < closure.Pos() || name.Pos() > closure.End())
	})
}

// consults reports whether the code reads a variable at an accepted place. An
// assignment to the variable, such as an append, does not read it.
func (c *checker) consults(scope ast.Node, variable types.Object, accept func(*ast.Ident) bool) bool {
	found := false
	ast.Inspect(scope, func(node ast.Node) bool {
		if assignment, ok := node.(*ast.AssignStmt); ok && slices.ContainsFunc(assignment.Lhs, func(target ast.Expr) bool {
			name, ok := target.(*ast.Ident)
			return ok && c.Info.ObjectOf(name) == variable
		}) {
			for _, value := range assignment.Rhs {
				// A closure among the values has its own statements.
				ast.Inspect(value, func(node ast.Node) bool {
					if literal, ok := node.(*ast.FuncLit); ok {
						found = found || c.consults(literal.Body, variable, accept)
						return false
					}
					return !found
				})
			}
			return false
		}
		name, ok := node.(*ast.Ident)
		found = found || ok && c.Info.Uses[name] == variable && accept(name)
		return !found
	})
	return found
}

func named(c *checker, function *ast.FuncType, err types.Object) bool {
	return function.Results != nil && slices.ContainsFunc(function.Results.List, func(field *ast.Field) bool {
		return slices.ContainsFunc(field.Names, func(name *ast.Ident) bool { return c.Info.Defs[name] == err })
	})
}

// following returns what runs after a node inside the function.
func (f *flow) following(node, function ast.Node) next {
	parent := f.parents[node]
	if parent == function {
		return func() bool { return !f.result }
	}
	switch parent := parent.(type) {
	case *ast.BlockStmt:
		return f.list(parent.List, node, f.around(parent, function))
	case *ast.CaseClause:
		return f.list(parent.Body, node, f.around(parent, function))
	case *ast.CommClause:
		return f.list(parent.Body, node, f.around(parent, function))
	case *ast.IfStmt:
		if parent.Init == node {
			return func() bool { return f.branch(parent, f.around(parent, function)) }
		}
	case *ast.SwitchStmt:
		if parent.Init == node {
			return func() bool { return f.choose(parent, f.around(parent, function)) }
		}
	case *ast.ForStmt:
		if parent.Body == node || parent.Post == node || parent.Init == node {
			return f.again(parent, f.following(parent, function))
		}
	case *ast.RangeStmt:
		if f.retries(parent.Body) {
			return f.following(parent, function)
		}
		// The next round replaces the error, or the last one falls through.
		return func() bool { return true }
	}
	return f.following(parent, function)
}

// around returns where the code inside a statement can continue.
func (f *flow) around(node, function ast.Node) exits {
	out := exits{after: f.following(node, function)}
	for parent := f.parents[node]; parent != nil && parent != function; parent = f.parents[parent] {
		var breaks, continues next
		switch parent := parent.(type) {
		case *ast.ForStmt:
			breaks = f.following(parent, function)
			continues = f.again(parent, breaks)
		case *ast.RangeStmt:
			breaks = f.following(parent, function)
			continues = func() bool { return true }
			if f.retries(parent.Body) {
				continues = breaks
			}
		case *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
			breaks = f.following(parent, function)
		}
		if out.breaks == nil {
			out.breaks = breaks
		}
		if continues != nil {
			out.continues = continues
			break
		}
	}
	return out
}

// again returns what happens when a loop starts its next round.
func (f *flow) again(loop *ast.ForStmt, after next) next {
	return func() bool {
		if loop.Cond == nil {
			return !f.retries(loop.Body) // It ends only without an error.
		}
		if f.retries(loop.Body) {
			return after()
		}
		if outcome := f.condition(loop.Cond); !outcome.yes {
			return after()
		}
		return true
	}
}

// retries reports whether a loop ends as soon as there is no error. Its next
// round then repeats the same read instead of moving on to another one.
func (f *flow) retries(body *ast.BlockStmt) bool {
	return slices.ContainsFunc(body.List, func(statement ast.Stmt) bool {
		test, ok := statement.(*ast.IfStmt)
		if !ok || len(test.Body.List) == 0 {
			return false
		}
		if equal, ok := ast.Unparen(test.Cond).(*ast.BinaryExpr); !ok || equal.Op != token.EQL || !f.condition(equal).onlyNo() {
			return false
		}
		switch last := test.Body.List[len(test.Body.List)-1].(type) {
		case *ast.ReturnStmt:
			return true
		case *ast.BranchStmt:
			return last.Tok == token.BREAK && last.Label == nil
		}
		return false
	})
}

// list runs the statements after one of them, or all of them for nil.
func (f *flow) list(statements []ast.Stmt, after ast.Node, out exits) next {
	if after != nil {
		index := slices.IndexFunc(statements, func(s ast.Stmt) bool { return ast.Node(s) == after })
		statements = statements[index+1:]
	}
	// Both ways through a condition end up here, so remember the result.
	known := map[bool]bool{}
	return func() bool {
		if len(statements) == 0 {
			return out.after()
		}
		recognised := f.recognised
		if lost, ok := known[recognised]; ok {
			return lost
		}
		inner := out
		inner.after = f.list(statements[1:], nil, out)
		lost := f.statement(statements[0], inner)
		known[recognised] = lost
		return lost
	}
}

func (f *flow) statement(statement ast.Stmt, out exits) bool {
	if _, ok := statement.(*ast.ExprStmt); ok && f.recognised && f.reports(statement, nil) || f.records(statement, nil) {
		return false
	}
	if f.exits(statement) {
		return false
	}
	switch statement := statement.(type) {
	case *ast.LabeledStmt:
		return f.statement(statement.Stmt, out)
	case *ast.BlockStmt:
		return f.list(statement.List, nil, out)()
	case *ast.IfStmt:
		if statement.Init != nil {
			if f.keeps(statement.Init) {
				return false
			}
			if f.replaces(statement.Init) {
				return true
			}
		}
		return f.branch(statement, out)
	case *ast.SwitchStmt:
		if statement.Init != nil && f.keeps(statement.Init) {
			return false
		}
		return f.choose(statement, out)
	case *ast.ReturnStmt:
		if len(statement.Results) == 0 {
			return !f.result
		}
		// Another error in place of this one still fails the import.
		return !f.keeps(statement) && !slices.ContainsFunc(statement.Results, func(result ast.Expr) bool {
			return !f.Info.Types[result].IsNil() && fails(f.Info.TypeOf(result)) && !f.shadows(result)
		})
	case *ast.BranchStmt:
		switch {
		case statement.Label != nil:
			return !f.mentioned(statement)
		case statement.Tok == token.BREAK && out.breaks != nil:
			return out.breaks()
		case statement.Tok == token.CONTINUE && out.continues != nil:
			return out.continues()
		}
		return false
	case *ast.TypeSwitchStmt:
		if f.inspects(statement) {
			return f.chooseType(statement, out)
		}
		return !f.uses(statement) && out.after()
	case *ast.ForStmt, *ast.RangeStmt, *ast.SelectStmt, *ast.DeferStmt, *ast.GoStmt:
		return !f.uses(statement) && out.after()
	}
	if f.keeps(statement) {
		return false
	}
	if f.replaces(statement) {
		return true
	}
	return out.after()
}

// exits reports whether a statement ends the program.
func (f *flow) exits(statement ast.Stmt) bool {
	expression, ok := statement.(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := expression.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	callee := f.callee(call)
	return callee != nil && callee.Pkg() != nil && callee.Pkg().Path() == "os" && callee.Name() == "Exit"
}

// shadows reports whether the error hides the returned variable, which then
// stays nil.
func (f *flow) shadows(result ast.Expr) bool {
	name, ok := ast.Unparen(result).(*ast.Ident)
	return ok && name.Name == f.err.Name() && f.Info.Uses[name] != f.err && f.Info.Uses[name].Pos() < f.err.Pos()
}

// inspects reports whether a type switch is about the error.
func (f *flow) inspects(statement *ast.TypeSwitchStmt) bool {
	var assertion ast.Expr
	switch assign := statement.Assign.(type) {
	case *ast.ExprStmt:
		assertion = assign.X
	case *ast.AssignStmt:
		assertion = assign.Rhs[0]
	}
	of, ok := ast.Unparen(assertion).(*ast.TypeAssertExpr)
	if !ok {
		return false
	}
	name, ok := ast.Unparen(of.X).(*ast.Ident)
	return ok && f.Info.Uses[name] == f.err
}

func (f *flow) chooseType(statement *ast.TypeSwitchStmt, out exits) bool {
	out.breaks = out.after
	fallback := false
	for _, clause := range statement.Body.List {
		clause := clause.(*ast.CaseClause)
		outcome := verdict{yes: true}
		for i, expression := range clause.List {
			missing, refused := f.words(expression, nil)
			this := verdict{yes: !f.Info.Types[expression].IsNil(), yesAbsent: missing && !refused, recognised: true}
			if i == 0 {
				outcome = this
			} else {
				outcome = either(outcome, this)
			}
		}
		fallback = fallback || clause.List == nil
		if !outcome.yes || outcome.yesAbsent {
			continue
		}
		// The clause can name the error again.
		if renamed := f.Info.Implicits[clause]; renamed != nil && slices.ContainsFunc(clause.Body, func(s ast.Stmt) bool { return f.hands(s, renamed, nil) }) {
			continue
		}
		restore := f.recognise(outcome)
		lost := f.list(clause.Body, nil, out)()
		restore()
		if lost {
			return true
		}
	}
	return !fallback && out.after()
}

// mentioned reports whether the code after a jump to a label uses the error.
func (f *flow) mentioned(jump ast.Stmt) bool {
	for node := f.parents[jump]; node != nil; node = f.parents[node] {
		if label, ok := node.(*ast.LabeledStmt); ok && label.Label.Name == jump.(*ast.BranchStmt).Label.Name {
			found := false
			ast.Inspect(f.parents[label], func(node ast.Node) bool {
				name, ok := node.(*ast.Ident)
				found = found || ok && name.Pos() > label.End() && f.Info.Uses[name] == f.err
				return !found
			})
			return found
		}
	}
	return false
}

func (f *flow) branch(statement *ast.IfStmt, out exits) bool {
	if f.keeps(statement.Cond) || f.records(statement.Cond, nil) {
		return false
	}
	outcome := f.condition(statement.Cond)
	defer f.recognise(outcome)()
	if outcome.yes && !outcome.yesAbsent && f.list(statement.Body.List, nil, out)() {
		return true
	}
	if !outcome.no || outcome.noAbsent {
		return false
	}
	if statement.Else != nil {
		return f.statement(statement.Else, out)
	}
	return out.after()
}

// recognise returns a function that restores the previous state.
func (f *flow) recognise(outcome verdict) func() {
	before := f.recognised
	f.recognised = before || outcome.recognised
	return func() { f.recognised = before }
}

func (f *flow) choose(statement *ast.SwitchStmt, out exits) bool {
	out.breaks = out.after
	var fallback *ast.CaseClause
	for _, clause := range statement.Body.List {
		clause := clause.(*ast.CaseClause)
		if clause.List == nil {
			fallback = clause
			continue
		}
		outcome := verdict{no: true}
		for i, expression := range clause.List {
			if f.keeps(expression) {
				return false
			}
			this := f.leaf(expression)
			if statement.Tag == nil {
				this = f.condition(expression)
			}
			if i == 0 {
				outcome = this
			} else {
				outcome = either(outcome, this)
			}
		}
		defer f.recognise(outcome)()
		if outcome.yes && !outcome.yesAbsent && f.list(clause.Body, nil, out)() {
			return true
		}
		if !outcome.no || outcome.noAbsent {
			return false
		}
	}
	if fallback != nil {
		return f.list(fallback.Body, nil, out)()
	}
	return out.after()
}

// verdict says how a condition can end while the error is set, and whether
// that end means that the object does not exist. It is recognised if it tests
// more than whether there is an error.
type verdict struct{ yes, no, yesAbsent, noAbsent, recognised bool }

func (v verdict) not() verdict {
	return verdict{v.no, v.yes, v.noAbsent, v.yesAbsent, v.recognised}
}

// onlyNo reports whether the condition is false whenever the error is set.
func (v verdict) onlyNo() bool { return v.no && !v.yes }

func either(a, b verdict) verdict {
	return verdict{
		yes:       a.yes || b.yes,
		no:        a.no && b.no,
		yesAbsent: (!a.yes || a.yesAbsent) && (!b.yes || b.yesAbsent),
		noAbsent:  a.noAbsent || b.noAbsent,

		recognised: a.recognised || b.recognised,
	}
}

func (f *flow) condition(expression ast.Expr) verdict {
	switch expression := ast.Unparen(expression).(type) {
	case *ast.UnaryExpr:
		if expression.Op == token.NOT {
			return f.condition(expression.X).not()
		}
	case *ast.BinaryExpr:
		switch expression.Op {
		case token.LOR:
			return either(f.condition(expression.X), f.condition(expression.Y))
		case token.LAND:
			return either(f.condition(expression.X).not(), f.condition(expression.Y).not()).not()
		case token.EQL, token.NEQ:
			equal := f.leaf(expression)
			for _, side := range [][2]ast.Expr{{expression.X, expression.Y}, {expression.Y, expression.X}} {
				name, ok := ast.Unparen(side[0]).(*ast.Ident)
				if !ok || !f.Info.Types[side[1]].IsNil() {
					continue
				}
				if f.Info.Uses[name] == f.err {
					equal = verdict{no: true}
				} else if isError(f.Info.TypeOf(name)) {
					// Otherwise an earlier error is set already.
					equal = verdict{yes: true, no: true, noAbsent: true}
				}
			}
			if expression.Op == token.NEQ {
				return equal.not()
			}
			return equal
		}
	}
	return f.leaf(expression)
}

// leaf judges a condition by the kind of failure that it names. A missing
// object is the only one that leaves nothing out, unless the condition itself
// reports the refusal.
func (f *flow) leaf(expression ast.Expr) verdict {
	missing, refused := f.words(expression, nil)
	return verdict{yes: true, no: true, yesAbsent: missing && !refused || refused && f.reports(expression, nil), recognised: missing || refused || f.uses(expression)}
}

// prints reports whether a function writes a message for the user.
func prints(callee *types.Func) bool {
	path := callee.Pkg().Path()
	return loggers[path] || path == "fmt" && (strings.HasPrefix(callee.Name(), "Print") || strings.HasPrefix(callee.Name(), "Fprint"))
}

// reports reports whether the code tells the user about a skipped read.
func (c *checker) reports(scope ast.Node, visited []*types.Func) bool {
	found := false
	ast.Inspect(scope, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || found {
			return !found
		}
		callee := c.callee(call)
		if callee == nil || callee.Pkg() == nil {
			return true
		}
		own, ok := c.functions[callee]
		found = prints(callee) || reporting[callee.Name()] ||
			ok && own.Body != nil && !slices.Contains(visited, callee) && own.owner.reports(own.Body, append(visited, callee))
		return !found
	})
	return found
}

// words looks for the two kinds of condition in an expression and in the
// helpers of this repository that it calls.
func (c *checker) words(scope ast.Node, visited []*types.Func) (missing, refused bool) {
	ast.Inspect(scope, func(node ast.Node) bool {
		text := ""
		switch node := node.(type) {
		case *ast.CallExpr:
			callee := c.callee(node)
			if own, ok := c.functions[callee]; ok && !slices.Contains(visited, callee) {
				m, r := own.owner.words(own.Body, append(visited, callee))
				missing, refused = missing || m, refused || r
			}
		case *ast.Ident:
			text = node.Name
		case *ast.BasicLit:
			text = strings.Trim(node.Value, "`\"")
		}
		missing = missing || absence.MatchString(text)
		refused = refused || refusal.MatchString(text)
		return true
	})
	return missing, refused
}

// records reports whether the code marks an inventory as incomplete, which
// every reader of that inventory has to respect.
func (c *checker) records(node ast.Node, visited []*types.Func) bool {
	switch node.(type) {
	case *ast.AssignStmt, *ast.ExprStmt, ast.Expr, *ast.BlockStmt:
	default:
		return false
	}
	found := false
	ast.Inspect(node, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			found = found || slices.ContainsFunc(node.Rhs, func(value ast.Expr) bool {
				selector, ok := value.(*ast.SelectorExpr)
				if !ok || selector.Sel.Name != "Incomplete" {
					return false
				}
				constant, ok := c.Info.Uses[selector.Sel].(*types.Const)
				return ok && strings.HasSuffix(constant.Pkg().Path(), "/internal/inventory")
			})
		case *ast.CallExpr:
			callee := c.callee(node)
			if own, ok := c.functions[callee]; ok && own.Body != nil && !slices.Contains(visited, callee) {
				found = found || own.owner.records(own.Body, append(visited, callee))
			}
		}
		return !found
	})
	return found
}

func (f *flow) uses(scope ast.Node) bool {
	found := false
	ast.Inspect(scope, func(node ast.Node) bool {
		name, ok := node.(*ast.Ident)
		found = found || ok && f.Info.Uses[name] == f.err
		return !found
	})
	return found
}

// replaces reports whether the statement assigns another value to the error.
func (f *flow) replaces(statement ast.Stmt) bool {
	assignment, ok := statement.(*ast.AssignStmt)
	return ok && slices.ContainsFunc(assignment.Lhs, func(target ast.Expr) bool {
		name, ok := target.(*ast.Ident)
		return ok && f.Info.ObjectOf(name) == f.err
	})
}

// keeps reports whether the code hands the error on. Testing or logging it
// does not count.
func (f *flow) keeps(scope ast.Node) bool { return f.hands(scope, f.err, nil) }

func (c *checker) hands(scope ast.Node, err types.Object, visited []types.Object) bool {
	found := false
	ast.Inspect(scope, func(node ast.Node) bool {
		if name, ok := node.(*ast.Ident); ok && c.Info.Uses[name] == err {
			found = found || c.handed(name, scope, visited)
		}
		return !found
	})
	return found
}

func (c *checker) handed(use, scope ast.Node, visited []types.Object) bool {
	child := use
	for child != scope {
		parent := c.parents[child]
		switch parent := parent.(type) {
		case *ast.BinaryExpr:
			if parent.Op == token.EQL || parent.Op == token.NEQ {
				return false
			}
		case *ast.AssignStmt:
			if slices.ContainsFunc(parent.Lhs, func(e ast.Expr) bool { return ast.Node(e) == child }) {
				return false
			}
			return slices.ContainsFunc(parent.Lhs, func(e ast.Expr) bool {
				name, ok := e.(*ast.Ident)
				return !ok || name.Name != "_" && c.read(name)
			})
		case *ast.CallExpr:
			if ast.Node(parent.Fun) == child {
				break // A method of the error, such as Error.
			}
			callee := c.callee(parent)
			if callee != nil && callee.Pkg() != nil {
				path := callee.Pkg().Path()
				if prints(callee) && !strings.HasPrefix(callee.Name(), "Fatal") && !strings.HasPrefix(callee.Name(), "Panic") ||
					path == "errors" && strings.HasPrefix(callee.Name(), "As") || path == "google.golang.org/grpc/status" {
					return false
				}
			}
			if own, ok := c.functions[callee]; ok && !slices.Contains(visited, types.Object(callee)) {
				if !own.parameterKept(parent, child, append(visited, callee)) {
					return false
				}
			} else if basic, ok := types.Unalias(c.Info.TypeOf(parent)).(*types.Basic); ok && basic.Info()&types.IsBoolean != 0 {
				return false
			}
		}
		if parent == nil {
			break
		}
		child = parent
	}
	return true
}

// read reports whether anything reads the variable that now holds the error.
func (c *checker) read(target *ast.Ident) bool {
	variable := c.Info.ObjectOf(target)
	for node := c.parents[target]; node != nil; node = c.parents[node] {
		var kind *ast.FuncType
		var body *ast.BlockStmt
		switch node := node.(type) {
		case *ast.FuncDecl:
			kind, body = node.Type, node.Body
		case *ast.FuncLit:
			kind, body = node.Type, node.Body
		default:
			continue
		}
		if variable.Pos() >= body.Pos() && variable.Pos() <= body.End() {
			return c.consults(body, variable, func(*ast.Ident) bool { return true })
		}
		if named(c, kind, variable) {
			return true
		}
	}
	return true // A parameter or a package variable.
}

// parameterKept follows the error into a function of this repository.
func (own function) parameterKept(call *ast.CallExpr, argument ast.Node, visited []types.Object) bool {
	index := slices.IndexFunc(call.Args, func(e ast.Expr) bool { return ast.Node(e) == argument })
	if index < 0 || own.Body == nil {
		return true
	}
	for _, field := range own.Type.Params.List {
		for _, name := range field.Names {
			if index == 0 {
				return own.owner.hands(own.Body, own.owner.Info.Defs[name], visited)
			}
			index--
		}
	}
	return true
}
