// SPDX-License-Identifier: Apache-2.0

// Package listcheck reports SDK list calls whose response says that the list
// is incomplete while the caller never looks, and read errors that get lost.
// Such an import succeeds with resources missing.
//
// The check of errors follows each one through its function. It misses:
//   - a recognised refusal whose message comes from an unrelated helper, or
//     whose condition also accepts other failures
//   - an error kept in a field, an element or a channel that nothing reads
//   - another variable returned in place of the error while it is still nil,
//     unless both have the same name
//   - an error type that is not a pointer or an interface, or that is the only
//     result, and errors from iter.Pull
//   - a decoder in a variable that reads the body of a response
//   - messages of loggers other than those in the list
//   - what follows a jump to a label
//
// It reports two harmless shapes, which need an exemption: another call that
// answers instead of the failed one, and an error turned into a boolean before
// the code tests it.
package listcheck

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

const directive = "//listcheck:allow"

// Any one of these tells the caller that another page exists.
var continuations = names(
	"NextToken", "NextMarker", "NextPageToken", "NextContinuationToken", "NextLink", "NextPage", "NextCursor", "Next",
	"HasNextPage", "HasNext", "HasMorePages", "HasMore", "More", "IsTruncated", "Truncated", "ContinuationToken", "Marker",
	"HasMoreStreams", "NextRecordName", "GetNextPage", "TotalPages",
)

// A total larger than the response shows the same.
var totals = names("Total", "TotalCount", "TotalFilteredCount")

// isLoss names a field that reports missing items on any page. Following the
// pages does not bring them back.
func isLoss(field string) bool {
	return field == "MissingZones" || field == "Failures" ||
		strings.HasPrefix(field, "Unreachable") || strings.HasPrefix(field, "Unprocessed")
}

// SDKs nest the continuation in one of these: godo Links.Pages.Next.
var containers = names("Links", "Meta", "Metadata", "Page", "Pages", "Pagination", "Paging", "ResultInfo", "Cursors", "PageInfo")

// Pagers that fetch on demand and report whether anything is left.
var pagers = []string{"HasMorePages", "HasNextPage", "HasNext", "More"}

// A request for one page of a list takes one of these.
var positions = []string{"Page", "PageToken", "PageNumber", "PageSize", "PerPage", "Limit", "Cursor", "After", "Offset", "Marker", "NextToken", "ContinuationToken", "PaginationToken", "PageOffset", "PageLimit", "PageCursor"}

// A loop that counts its position with one of these can stop at a short page
// without reading the response.
var offsets = names("Page", "PageNumber", "PageOffset", "Offset", "WithPage", "WithPageNumber", "WithPageOffset", "WithOffset")

func names(list ...string) map[string]bool {
	set := make(map[string]bool, len(list))
	for _, name := range list {
		set[name] = true
	}
	return set
}

// Finding is an unread field, or an exemption that no longer applies.
type Finding struct {
	Position token.Position
	Message  string
}

func (f Finding) String() string { return f.Position.String() + ": " + f.Message }

// Check reports unread fields in the packages and exemptions without one.
func Check(fset *token.FileSet, packages []*Package) []Finding {
	functions, reading := map[*types.Func]function{}, map[*types.Func]bool{}
	checkers := make([]*checker, len(packages))
	for i, p := range packages {
		checkers[i] = &checker{Package: p, fset: fset, functions: functions, reading: reading, parents: map[ast.Node]ast.Node{}}
		checkers[i].index()
	}
	var findings []Finding
	for _, c := range checkers {
		for _, file := range c.Files {
			c.allowed = c.exemptions(file)
			for _, declaration := range file.Decls {
				c.declaration(declaration)
				c.errors(declaration)
			}
			for _, exemption := range c.allowed {
				if !exemption.used {
					c.report(exemption.position, "unused exemption for "+exemption.field+"; remove it")
				}
			}
		}
		findings = append(findings, c.findings...)
	}
	return findings
}

type checker struct {
	*Package
	fset      *token.FileSet
	functions map[*types.Func]function
	reading   map[*types.Func]bool // whether a call can fail because of a service
	parents   map[ast.Node]ast.Node
	allowed   []*exemption
	findings  []Finding
}

// function is a declaration in one of the checked packages.
type function struct {
	*ast.FuncDecl
	owner *checker
}

type exemption struct {
	position token.Position
	line     int // of the only code that it covers
	field    string
	used     bool
}

func (c *checker) report(position token.Position, message string) {
	c.findings = append(c.findings, Finding{position, message})
}

func (c *checker) index() {
	for _, file := range c.Files {
		var stack []ast.Node
		ast.Inspect(file, func(node ast.Node) bool {
			if node == nil {
				stack = stack[:len(stack)-1]
				return true
			}
			if len(stack) > 0 {
				c.parents[node] = stack[len(stack)-1]
			}
			stack = append(stack, node)
			if declaration, ok := node.(*ast.FuncDecl); ok {
				if object, ok := c.Info.Defs[declaration.Name].(*types.Func); ok {
					c.functions[object] = function{declaration, c}
				}
			}
			return true
		})
	}
}

// exemptions lists the directives of a file. One beside code covers that line;
// one on its own line covers the next line of code.
func (c *checker) exemptions(file *ast.File) []*exemption {
	code := map[int]bool{}
	ast.Inspect(file, func(node ast.Node) bool {
		switch node.(type) {
		case nil, *ast.File:
			return true
		case *ast.CommentGroup:
			return false
		}
		code[c.fset.Position(node.Pos()).Line] = true
		code[c.fset.Position(node.End()).Line] = true
		return true
	})
	last := c.fset.Position(file.End()).Line
	var found []*exemption
	for _, group := range file.Comments {
		for _, comment := range group.List {
			text, ok := strings.CutPrefix(comment.Text, directive)
			if !ok {
				continue
			}
			text, _, _ = strings.Cut(text, " //")
			position := c.fset.Position(comment.Slash)
			field, reason, _ := strings.Cut(strings.TrimSpace(text), " ")
			if field == "" || strings.TrimSpace(reason) == "" {
				c.report(position, "write "+directive+" <field> <reason>")
				continue
			}
			line := position.Line
			for !code[line] && line < last {
				line++
			}
			found = append(found, &exemption{position: position, line: line, field: field})
		}
	}
	return found
}

func (c *checker) declaration(declaration ast.Decl) {
	ast.Inspect(declaration, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || c.Info.Types[call.Fun].IsType() {
			return true
		}
		signature, ok := c.Info.TypeOf(call.Fun).Underlying().(*types.Signature)
		if !ok {
			return true
		}
		c.results(call, signature, declaration)
		c.callbacks(call, declaration)
		return true
	})
}

// results checks what happens to every response that the call returns.
func (c *checker) results(call *ast.CallExpr, signature *types.Signature, scope ast.Node) {
	var responses []int
	transport := false
	for i := range signature.Results().Len() {
		response := signature.Results().At(i).Type()
		if types.Identical(response, types.Universe.Lookup("error").Type()) {
			continue
		}
		responses = append(responses, i)
		transport = transport || embedsHTTPResponse(response)
		for _, lost := range losses(response) {
			if !c.consumed(call, i, scope, names(lost)) {
				c.unread(call, lost)
			}
		}
	}
	// SDKs return their transport type from every method and reuse one model
	// for lists with and without pages. There, a continuation says nothing
	// unless the request can ask for a page.
	if (transport || len(responses) > 1) && !c.pageable(call, signature) || c.positioned(call) {
		return
	}
	missing := ""
	for _, i := range responses {
		response := signature.Results().At(i).Type()
		field := continuation(response, 3)
		if field == "" {
			continue
		}
		fields := readable(response)
		if c.consumed(call, i, scope, fields) || c.follows(c.callee(call), fields, nil) {
			return
		}
		if missing == "" {
			missing = field
		}
	}
	if missing == "" {
		return
	}
	if check := pagerCheck(receiver(c.Info, call)); check != "" {
		if c.asks(scope, ast.Unparen(call.Fun).(*ast.SelectorExpr).X, check) {
			return
		}
		missing = check
	}
	c.unread(call, missing)
}

// follows reports whether a function of this repository already reads every
// page, itself or through the function whose response it returns.
func (c *checker) follows(callee *types.Func, fields map[string]bool, visited []*types.Func) bool {
	own, ok := c.functions[callee]
	if !ok || slices.Contains(visited, callee) {
		return false
	}
	if looks(own.FuncDecl, fields) {
		return true
	}
	visited = append(visited, callee)
	found := false
	ast.Inspect(own.FuncDecl, func(node ast.Node) bool {
		if result, ok := node.(*ast.ReturnStmt); ok && len(result.Results) == 1 {
			if call, ok := ast.Unparen(result.Results[0]).(*ast.CallExpr); ok {
				found = found || c.follows(own.owner.callee(call), fields, visited)
			}
		}
		return !found
	})
	return found
}

// looks reports whether the code reads one of the fields. Setting a token in a
// request does not count.
func looks(scope ast.Node, fields map[string]bool) bool {
	assigned := map[ast.Node]bool{}
	found := false
	ast.Inspect(scope, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			for _, target := range node.Lhs {
				assigned[target] = true
			}
		case *ast.SelectorExpr:
			found = found || fields[node.Sel.Name] && !assigned[node]
		}
		return !found
	})
	return found
}

// asks reports whether the code calls the method on the same pager variable.
func (c *checker) asks(scope ast.Node, pager ast.Expr, method string) bool {
	variable := c.path(pager)
	if variable == "" {
		return false
	}
	found := false
	ast.Inspect(scope, func(node ast.Node) bool {
		if selector, ok := node.(*ast.SelectorExpr); ok && selector.Sel.Name == method {
			found = found || c.path(selector.X) == variable
		}
		return !found
	})
	return found
}

// path identifies a variable or a field of one. Anything else, such as a call
// that creates a new pager, has no identity to compare.
func (c *checker) path(expression ast.Expr) string {
	switch expression := ast.Unparen(expression).(type) {
	case *ast.Ident:
		if object := c.Info.ObjectOf(expression); object != nil {
			return fmt.Sprintf("%s@%d", object.Name(), object.Pos())
		}
	case *ast.SelectorExpr:
		if parent := c.path(expression.X); parent != "" {
			return parent + "." + expression.Sel.Name
		}
	}
	return ""
}

// positioned reports whether the call repeats with a counted position. The
// position must belong to this call, not to a list of parents around it.
func (c *checker) positioned(call *ast.CallExpr) bool {
	var loop ast.Node
	for node := c.parents[call]; node != nil && loop == nil; node = c.parents[node] {
		if statement, ok := node.(*ast.ForStmt); ok {
			loop = statement
		}
	}
	if loop == nil {
		return false
	}
	if mentions(call, offsets) {
		return true
	}
	found := false
	ast.Inspect(call, func(node ast.Node) bool {
		if name, ok := node.(*ast.Ident); ok && !found {
			if variable, ok := c.Info.Uses[name].(*types.Var); ok && !variable.IsField() {
				found = c.counts(loop, variable)
			}
		}
		return !found
	})
	return found
}

// counts reports whether the loop puts a position into the variable.
func (c *checker) counts(loop ast.Node, variable *types.Var) bool {
	found := false
	field := func(target ast.Expr) {
		if selector, ok := target.(*ast.SelectorExpr); ok && offsets[selector.Sel.Name] {
			name, ok := selector.X.(*ast.Ident)
			found = found || ok && c.Info.Uses[name] == variable
		}
	}
	ast.Inspect(loop, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.IncDecStmt:
			field(node.X)
		case *ast.AssignStmt:
			for i, target := range node.Lhs {
				field(target)
				if name, ok := target.(*ast.Ident); ok && c.Info.ObjectOf(name) == variable && len(node.Rhs) == len(node.Lhs) {
					found = found || mentions(node.Rhs[i], offsets)
				}
			}
		}
		return !found
	})
	return found
}

// callbacks checks pages that an SDK hands to a function literal. The SDK
// follows the pages, but only the callback sees what they leave out.
func (c *checker) callbacks(call *ast.CallExpr, scope ast.Node) {
	for _, argument := range call.Args {
		literal, ok := argument.(*ast.FuncLit)
		if !ok {
			continue
		}
		for _, field := range literal.Type.Params.List {
			for _, lost := range losses(c.Info.TypeOf(field.Type)) {
				if len(field.Names) == 0 || !c.reads(scope, c.Info.Defs[field.Names[0]], names(lost), nil) {
					c.unread(literal, lost)
				}
			}
		}
	}
}

func (c *checker) unread(node ast.Node, field string) {
	c.finding(node, field, fmt.Sprintf("%s is never read, so the list can be incomplete; read it or add %q above the call", field, directive+" "+field+" <reason>"))
}

// finding reports a call unless an exemption covers it.
func (c *checker) finding(node ast.Node, field, message string) {
	position := c.fset.Position(node.Pos())
	for _, allowed := range c.allowed {
		if allowed.field == field && allowed.line == position.Line {
			allowed.used = true
			return
		}
	}
	c.report(position, message)
}

func losses(response types.Type) []string {
	structure := structOf(response)
	if structure == nil {
		return nil
	}
	var found []string
	for field := range structure.Fields() {
		if field.Exported() && isLoss(field.Name()) {
			found = append(found, field.Name())
		}
	}
	return found
}

func embedsHTTPResponse(response types.Type) bool {
	structure := structOf(response)
	if structure == nil {
		return false
	}
	for field := range structure.Fields() {
		if field.Embedded() && types.TypeString(field.Type(), nil) == "*net/http.Response" {
			return true
		}
	}
	return false
}

// continuation names the field through which a response can announce another
// page, or else the field with the size of the whole list.
func continuation(response types.Type, depth int) string {
	structure := structOf(response)
	if structure == nil || depth == 0 {
		return ""
	}
	total := ""
	for field := range structure.Fields() {
		if !field.Exported() {
			continue
		}
		if continuations[field.Name()] {
			return field.Name()
		}
		if totals[field.Name()] {
			total = field.Name()
		}
		if field.Embedded() || containers[field.Name()] {
			nested := continuation(field.Type(), depth-1)
			switch {
			case totals[nested]:
				total = nested
			case nested != "" && field.Embedded():
				return nested
			case nested != "":
				return field.Name()
			}
		}
	}
	for _, name := range []string{"HasNextPage", "GetNextPage"} {
		if member(response, name) {
			return name
		}
	}
	return total
}

// readable lists the names that show the caller looked for another page.
func readable(response types.Type) map[string]bool {
	set := names("Iterator")
	for _, group := range []map[string]bool{continuations, totals} {
		for name := range group {
			set[name] = true
			set["Get"+name] = true
			set["Get"+name+"Ok"] = true
			set["Has"+name] = true
		}
	}
	for name := range containers {
		if structure := structOf(response); structure != nil {
			for field := range structure.Fields() {
				if field.Name() == name && (strings.HasPrefix(name, "Pag") || continuation(field.Type(), 2) != "") {
					set[name] = true
					set["Get"+name] = true
					set["Get"+name+"Ok"] = true
				}
			}
		}
	}
	return set
}

func (c *checker) pageable(call *ast.CallExpr, signature *types.Signature) bool {
	candidates := []types.Type{receiver(c.Info, call)}
	for parameter := range signature.Params().Variables() {
		candidate := parameter.Type()
		if options, ok := candidate.(*types.Slice); ok {
			candidate = options.Elem() // Optional parameters are often variadic.
		}
		candidates = append(candidates, candidate)
	}
	for _, candidate := range candidates {
		for _, name := range positions {
			if candidate != nil && member(candidate, name) {
				return true
			}
		}
	}
	return false
}

func pagerCheck(receiver types.Type) string {
	if receiver == nil {
		return ""
	}
	for _, name := range pagers {
		if object, _, _ := types.LookupFieldOrMethod(receiver, true, nil, name); object != nil {
			if _, ok := object.(*types.Func); ok {
				return name
			}
		}
	}
	return ""
}

// mentions reports whether the code names one of the fields or methods.
func mentions(scope ast.Node, fields map[string]bool) bool {
	found := false
	ast.Inspect(scope, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.SelectorExpr:
			found = found || fields[node.Sel.Name]
		case *ast.KeyValueExpr:
			key, ok := node.Key.(*ast.Ident)
			found = found || ok && fields[key.Name]
		}
		return !found
	})
	return found
}

// consumed follows result i of the call to a variable, helper or caller.
func (c *checker) consumed(call *ast.CallExpr, i int, scope ast.Node, fields map[string]bool) bool {
	var child ast.Node = call
	parent := c.parents[call]
	for {
		if _, ok := parent.(*ast.ParenExpr); !ok {
			break
		}
		child, parent = parent, c.parents[parent]
	}
	switch parent := parent.(type) {
	case *ast.ExprStmt:
		return false
	case *ast.SelectorExpr:
		return fields[parent.Sel.Name]
	case *ast.AssignStmt:
		if len(parent.Rhs) != 1 {
			i = slices.IndexFunc(parent.Rhs, func(e ast.Expr) bool { return ast.Node(e) == child })
		}
		return c.assigned(parent.Lhs[i], scope, fields)
	case *ast.ValueSpec:
		if len(parent.Values) != 1 {
			i = slices.IndexFunc(parent.Values, func(e ast.Expr) bool { return ast.Node(e) == child })
		}
		return c.assigned(parent.Names[i], scope, fields)
	case *ast.CallExpr:
		if len(parent.Args) != 1 {
			i = 0
		}
		return c.passed(parent, child, i, fields, nil)
	}
	return true
}

func (c *checker) assigned(target ast.Expr, scope ast.Node, fields map[string]bool) bool {
	name, ok := target.(*ast.Ident)
	if !ok {
		return true
	}
	if name.Name == "_" {
		return false
	}
	return c.reads(scope, c.Info.ObjectOf(name), fields, nil)
}

// passed reports whether a function that receives the value reads it. Only
// functions of this repository can be followed; others get the benefit of doubt.
func (c *checker) passed(call *ast.CallExpr, argument ast.Node, offset int, fields map[string]bool, visited []types.Object) bool {
	own, ok := c.functions[c.callee(call)]
	index := slices.IndexFunc(call.Args, func(e ast.Expr) bool { return ast.Node(e) == argument })
	if !ok || index < 0 {
		return true
	}
	index += offset
	for _, field := range own.Type.Params.List {
		for _, name := range field.Names {
			if index == 0 {
				return own.owner.reads(own.FuncDecl, own.owner.Info.Defs[name], fields, visited)
			}
			index--
		}
	}
	return true
}

// reads reports whether scope looks at one of the fields of a variable, or
// lets the variable go where the check cannot follow it.
func (c *checker) reads(scope ast.Node, variable types.Object, fields map[string]bool, visited []types.Object) bool {
	if variable == nil || slices.Contains(visited, variable) {
		return false
	}
	visited = append(visited, variable)
	found := false
	ast.Inspect(scope, func(node ast.Node) bool {
		name, ok := node.(*ast.Ident)
		if found || !ok || c.Info.Uses[name] != variable {
			return !found
		}
		var child ast.Node = name
		parent := c.parents[name]
		for {
			switch parent.(type) {
			case *ast.ParenExpr, *ast.StarExpr:
				child, parent = parent, c.parents[parent]
				continue
			}
			break
		}
		switch parent := parent.(type) {
		case *ast.SelectorExpr:
			found = fields[parent.Sel.Name]
		case *ast.CallExpr:
			found = c.passed(parent, child, 0, fields, visited)
		case *ast.AssignStmt:
			found = slices.ContainsFunc(parent.Rhs, func(e ast.Expr) bool { return ast.Node(e) == child })
		case *ast.ReturnStmt, *ast.CompositeLit, *ast.KeyValueExpr, *ast.UnaryExpr, *ast.SendStmt:
			found = true
		}
		return !found
	})
	return found
}

func (c *checker) callee(call *ast.CallExpr) *types.Func {
	expression := ast.Unparen(call.Fun)
	switch index := expression.(type) {
	case *ast.IndexExpr:
		expression = index.X
	case *ast.IndexListExpr:
		expression = index.X
	}
	var name *ast.Ident
	switch expression := expression.(type) {
	case *ast.Ident:
		name = expression
	case *ast.SelectorExpr:
		name = expression.Sel
	default:
		return nil
	}
	callee, _ := c.Info.Uses[name].(*types.Func)
	if callee != nil {
		callee = callee.Origin()
	}
	return callee
}

func receiver(info *types.Info, call *ast.CallExpr) types.Type {
	if selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
		if selection := info.Selections[selector]; selection != nil {
			return selection.Recv()
		}
	}
	return nil
}

// member reports whether a struct has an exported field or method by name.
func member(t types.Type, name string) bool {
	if structOf(t) == nil {
		return false
	}
	object, _, _ := types.LookupFieldOrMethod(t, true, nil, name)
	return object != nil
}

func structOf(t types.Type) *types.Struct {
	if t == nil {
		return nil
	}
	if pointer, ok := t.Underlying().(*types.Pointer); ok {
		t = pointer.Elem()
	}
	structure, _ := t.Underlying().(*types.Struct)
	return structure
}
