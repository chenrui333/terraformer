// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// source is one provider package. It has no type information.
type source struct {
	all     []*function         // in the order of the files
	bodies  []ast.Node          // of functions and package values
	values  map[string]ast.Expr // package constants and variables
	kinds   map[string]bool     // resource types
	calls   map[string][]frame  // by the name of the called function
	users   map[string][]*function
	byName  map[string][]*function
	methods map[string]map[string]bool // name -> types that have the method
	// literals has the values of each struct type, and sets the variables whose
	// field a statement changes later.
	literals map[string][]literal
	sets     map[string]map[string]bool

	prefixes []string // that the package puts in front of a type
}

type literal struct {
	fn    *function
	value ast.Expr
}

// A frame is a function with one call in it.
type frame struct {
	fn *function
	at *ast.CallExpr
}

// A function is a declaration, or a literal in a package value.
type function struct {
	name           string
	receiver, self string // type and name of the receiver
	params         []string
	variadic       bool
	results        *ast.FieldList
	body           *ast.BlockStmt
	file           *ast.File
}

func readSource(directory string, kinds []string) (*source, error) {
	names, err := filepath.Glob(filepath.Join(directory, "*.go"))
	if err != nil {
		return nil, err
	}
	s := &source{
		values: make(map[string]ast.Expr), kinds: make(map[string]bool), calls: make(map[string][]frame),
		users: make(map[string][]*function), byName: make(map[string][]*function), methods: make(map[string]map[string]bool),
		literals: make(map[string][]literal), sets: make(map[string]map[string]bool),
	}
	for _, kind := range kinds {
		s.kinds[kind] = true
	}
	files := token.NewFileSet()
	for _, name := range names { // Sorted, so that the result does not depend on the run.
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		data, err := os.ReadFile(filepath.Clean(name))
		if err != nil {
			return nil, err
		}
		file, err := parser.ParseFile(files, name, data, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		s.add(file)
	}
	for _, f := range s.all {
		s.byName[f.name] = append(s.byName[f.name], f)
		if f.receiver != "" {
			if s.methods[f.name] == nil {
				s.methods[f.name] = make(map[string]bool)
			}
			s.methods[f.name][f.receiver] = true
		}
		ast.Inspect(f.body, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.CallExpr:
				if name := calledName(node); name != "" {
					s.calls[name] = append(s.calls[name], frame{f, node})
				}
			case *ast.CompositeLit:
				if id, ok := node.Type.(*ast.Ident); ok {
					s.literals[id.Name] = append(s.literals[id.Name], literal{f, node})
				}
			case *ast.AssignStmt:
				for _, target := range node.Lhs {
					if field, ok := target.(*ast.SelectorExpr); ok {
						if s.sets[field.Sel.Name] == nil {
							s.sets[field.Sel.Name] = make(map[string]bool)
						}
						if id, ok := field.X.(*ast.Ident); ok {
							s.sets[field.Sel.Name][id.Name] = true
						}
					}
				}
			case *ast.Ident:
				if users := s.users[node.Name]; len(users) == 0 || users[len(users)-1] != f {
					s.users[node.Name] = append(users, f)
				}
			}
			return true
		})
	}
	return s, nil
}

func (s *source) add(file *ast.File) {
	s.prefixes = append(s.prefixes, prefixes(file)...)
	for _, declaration := range file.Decls {
		switch declaration := declaration.(type) {
		case *ast.FuncDecl:
			if declaration.Body == nil {
				continue
			}
			s.bodies = append(s.bodies, declaration.Body)
			f := newFunction(declaration.Name.Name, declaration.Type, declaration.Body, file)
			if declaration.Recv != nil && len(declaration.Recv.List) == 1 {
				receiver := declaration.Recv.List[0]
				typ := receiver.Type
				if star, ok := typ.(*ast.StarExpr); ok {
					typ = star.X
				}
				if index, ok := typ.(*ast.IndexExpr); ok {
					typ = index.X
				}
				if id, ok := typ.(*ast.Ident); ok {
					f.receiver = id.Name
				}
				if len(receiver.Names) == 1 {
					f.self = receiver.Names[0].Name
				}
			}
			s.all = append(s.all, f)
		case *ast.GenDecl:
			for _, spec := range declaration.Specs {
				spec, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, name := range spec.Names {
					if i >= len(spec.Values) {
						continue
					}
					s.values[name.Name] = spec.Values[i]
					s.bodies = append(s.bodies, spec.Values[i])
					ast.Inspect(spec.Values[i], func(node ast.Node) bool {
						if literal, ok := node.(*ast.FuncLit); ok {
							s.all = append(s.all, newFunction(name.Name, literal.Type, literal.Body, file))
							return false
						}
						return true
					})
				}
			}
		}
	}
}

func newFunction(name string, typ *ast.FuncType, body *ast.BlockStmt, file *ast.File) *function {
	f := &function{name: name, results: typ.Results, body: body, file: file}
	for _, field := range typ.Params.List {
		for _, param := range field.Names {
			f.params = append(f.params, param.Name)
		}
		_, f.variadic = field.Type.(*ast.Ellipsis)
	}
	return f
}

// assignments lists the statements that set a local variable.
func (f *function) assignments(name string) (out []*ast.AssignStmt) {
	ast.Inspect(f.body, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			if slices.ContainsFunc(node.Lhs, func(target ast.Expr) bool { return isIdent(target, name) }) {
				out = append(out, node)
			}
		case *ast.ValueSpec:
			if len(node.Values) != 0 && slices.ContainsFunc(node.Names, func(id *ast.Ident) bool { return id.Name == name }) {
				targets := make([]ast.Expr, len(node.Names))
				for i, id := range node.Names {
					targets[i] = id
				}
				out = append(out, &ast.AssignStmt{Lhs: targets, Rhs: node.Values})
			}
		}
		return true
	})
	return out
}

// declares tells if a name belongs to a local variable without a visible value.
func (f *function) declares(name string) (found bool) {
	fields := func(list *ast.FieldList) {
		if list != nil {
			for _, field := range list.List {
				found = found || slices.ContainsFunc(field.Names, func(id *ast.Ident) bool { return id.Name == name })
			}
		}
	}
	fields(f.results)
	ast.Inspect(f.body, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.FuncLit:
			fields(node.Type.Params)
			fields(node.Type.Results)
		case *ast.RangeStmt:
			found = found || node.Key != nil && isIdent(node.Key, name) || node.Value != nil && isIdent(node.Value, name)
		case *ast.ValueSpec:
			found = found || slices.ContainsFunc(node.Names, func(id *ast.Ident) bool { return id.Name == name })
		}
		return true
	})
	return found
}

// zero tells if "var x T" declares a name without a value.
func (f *function) zero(name string) (found bool) {
	ast.Inspect(f.body, func(node ast.Node) bool {
		if spec, ok := node.(*ast.ValueSpec); ok && len(spec.Values) == 0 && slices.ContainsFunc(spec.Names, func(id *ast.Ident) bool { return id.Name == name }) {
			found = true
		}
		return !found
	})
	return found
}

// rangeOver returns the map that a loop reads, if the index is its key.
func (f *function) rangeOver(index *ast.IndexExpr) (over ast.Expr) {
	id, ok := index.Index.(*ast.Ident)
	if !ok {
		return nil
	}
	ast.Inspect(f.body, func(node ast.Node) bool {
		if loop, ok := node.(*ast.RangeStmt); ok && contains(loop.Body, index) && loop.Key != nil && isIdent(loop.Key, id.Name) {
			over = loop.X
		}
		return true
	})
	return over
}

// returns lists the return statements of a function without those of literals.
func (f *function) returns() (out []*ast.ReturnStmt) {
	ast.Inspect(f.body, func(node ast.Node) bool {
		if statement, ok := node.(*ast.ReturnStmt); ok {
			out = append(out, statement)
		}
		_, literal := node.(*ast.FuncLit)
		return !literal
	})
	return out
}

// indexed lists the assignments to the keys of a map.
func (f *function) indexed(name string) (out []*ast.IndexExpr) {
	ast.Inspect(f.body, func(node ast.Node) bool {
		if assign, ok := node.(*ast.AssignStmt); ok {
			for _, target := range assign.Lhs {
				if index, ok := target.(*ast.IndexExpr); ok && isIdent(index.X, name) {
					out = append(out, index)
				}
			}
		}
		return true
	})
	return out
}

func (f *function) indexes(name string) bool { return len(f.indexed(name)) != 0 }

func calledName(call *ast.CallExpr) string {
	switch function := call.Fun.(type) {
	case *ast.SelectorExpr:
		return function.Sel.Name
	case *ast.Ident:
		return function.Name
	}
	return ""
}

func calls(call *ast.CallExpr, name string) bool { return calledName(call) == name }

func (s *source) called(call *ast.CallExpr) []*function { return s.byName[calledName(call)] }

var discoveryFields = map[string]bool{"IgnoreKeys": true, "AdditionalFields": true, "AllowEmptyValues": true}

// changes tells if a function sets what only discovery knows.
func (s *source) changes(body ast.Node) (found bool) {
	ast.Inspect(body, func(node ast.Node) bool {
		if assign, ok := node.(*ast.AssignStmt); ok {
			for _, target := range assign.Lhs {
				if index, ok := target.(*ast.IndexExpr); ok {
					target = index.X
				}
				if field, ok := target.(*ast.SelectorExpr); ok && discoveryFields[field.Sel.Name] {
					found = true
				}
			}
		}
		return !found
	})
	return found
}

func (s *source) empty(value ast.Expr) bool {
	switch value := value.(type) {
	case *ast.CompositeLit:
		return len(value.Elts) == 0
	case *ast.Ident:
		return value.Name == "nil" || s.values[value.Name] != nil && s.empty(s.values[value.Name])
	}
	return false
}

// names lists the types that a function mentions, also through constants and
// variables of its package.
func (s *source) names(body ast.Node) map[string]bool {
	found, visited := make(map[string]bool), make(map[string]bool)
	var walk func(ast.Node)
	walk = func(node ast.Node) {
		ast.Inspect(node, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.BasicLit:
				text, err := strconv.Unquote(node.Value)
				if err != nil {
					return true
				}
				for _, prefix := range append([]string{""}, s.prefixes...) {
					if s.kinds[prefix+text] {
						found[prefix+text] = true
					}
				}
			case *ast.Ident:
				if value := s.values[node.Name]; value != nil && !visited[node.Name] {
					visited[node.Name] = true
					walk(value)
				}
			}
			return true
		})
	}
	walk(body)
	return found
}

// prefixes lists the constants that the package puts in front of a type.
func prefixes(file *ast.File) (all []string) {
	ast.Inspect(file, func(node ast.Node) bool {
		if sum, ok := node.(*ast.BinaryExpr); ok {
			if first, ok := sum.X.(*ast.BasicLit); ok {
				if text, err := strconv.Unquote(first.Value); err == nil && strings.HasSuffix(text, "_") && !slices.Contains(all, text) {
					all = append(all, text)
				}
			}
		}
		return true
	})
	return all
}
