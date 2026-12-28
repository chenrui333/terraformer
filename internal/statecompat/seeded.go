// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Seeded finds the types whose configuration a provider package changes during
// discovery: it ignores arguments or adds some. It only reads the source, so it
// names too many types rather than too few.
func Seeded(directory string, kinds []string) ([]string, error) {
	s, err := readSource(directory, kinds)
	if err != nil {
		return nil, err
	}
	found := make(map[string]bool)
	var pending []string // functions that change a type named by a caller
	seen := make(map[string]bool)
	visit := func(name string, body ast.Node) {
		if named := s.names(body); len(named) != 0 {
			maps.Copy(found, named)
		} else if !seen[name] {
			seen[name] = true
			pending = append(pending, name)
		}
	}
	for name, bodies := range s.bodies {
		for _, body := range bodies {
			if s.changes(body) {
				visit(name, body)
			}
		}
	}
	for len(pending) != 0 {
		callee := pending[0]
		pending = pending[1:]
		for name, bodies := range s.bodies {
			for _, body := range bodies {
				if uses(body, callee) {
					visit(name, body)
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(found)), nil
}

func readSource(directory string, kinds []string) (*source, error) {
	packages, err := parser.ParseDir(token.NewFileSet(), directory, func(file fs.FileInfo) bool { //nolint:staticcheck // no types needed
		return !strings.HasSuffix(file.Name(), "_test.go")
	}, 0)
	if err != nil {
		return nil, err
	}
	s := &source{bodies: make(map[string][]ast.Node), values: make(map[string]ast.Expr), kinds: make(map[string]bool), declarations: make(map[string][]*ast.FuncDecl), files: make(map[*ast.FuncDecl]*ast.File)}
	for _, kind := range kinds {
		s.kinds[kind] = true
	}
	for _, files := range packages {
		for _, file := range files.Files {
			s.add(file)
		}
	}
	return s, nil
}

type source struct {
	bodies map[string][]ast.Node // of functions and package variables
	values map[string]ast.Expr   // package constants and variables
	kinds  map[string]bool

	declarations map[string][]*ast.FuncDecl
	files        map[*ast.FuncDecl]*ast.File
	prefixes     []string // that the package puts in front of a type
}

func (s *source) add(file *ast.File) {
	s.prefixes = append(s.prefixes, prefixes(file)...)
	for _, declaration := range file.Decls {
		switch declaration := declaration.(type) {
		case *ast.FuncDecl:
			if declaration.Body != nil {
				s.bodies[declaration.Name.Name] = append(s.bodies[declaration.Name.Name], declaration.Body)
				s.declarations[declaration.Name.Name] = append(s.declarations[declaration.Name.Name], declaration)
				s.files[declaration] = file
			}
		case *ast.GenDecl:
			for _, spec := range declaration.Specs {
				if spec, ok := spec.(*ast.ValueSpec); ok {
					for i, name := range spec.Names {
						if i < len(spec.Values) {
							s.values[name.Name] = spec.Values[i]
							s.bodies[name.Name] = append(s.bodies[name.Name], spec.Values[i])
						}
					}
				}
			}
		}
	}
}

var discoveryFields = map[string]bool{"IgnoreKeys": true, "AdditionalFields": true, "AllowEmptyValues": true}

// changes tells if a function sets what only discovery knows.
func (s *source) changes(body ast.Node) (found bool) {
	ast.Inspect(body, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			for _, target := range node.Lhs {
				if index, ok := target.(*ast.IndexExpr); ok {
					target = index.X
				}
				if field, ok := target.(*ast.SelectorExpr); ok && discoveryFields[field.Sel.Name] {
					found = true
				}
			}
		case *ast.KeyValueExpr:
			if key, ok := node.Key.(*ast.Ident); ok && discoveryFields[key.Name] && !s.empty(node.Value) {
				found = true
			}
		case *ast.CallExpr:
			if calls(node, "NewResource") && len(node.Args) == 7 && !s.empty(node.Args[6]) {
				found = true
			}
		}
		return !found
	})
	return found
}

func calls(call *ast.CallExpr, name string) bool {
	switch function := call.Fun.(type) {
	case *ast.SelectorExpr:
		return function.Sel.Name == name
	case *ast.Ident:
		return function.Name == name
	}
	return false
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

func uses(body ast.Node, name string) (found bool) {
	ast.Inspect(body, func(node ast.Node) bool {
		if id, ok := node.(*ast.Ident); ok && id.Name == name {
			found = true
		}
		return !found
	})
	return found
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
