// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"go/ast"
	"slices"
	"strconv"
	"strings"
)

// EmptyRules reads the rules for empty values that a provider package gives to
// each type during discovery. A type is missing if the source does not name it.
// It is unclear if its rules depend on more than the source shows, or if two
// places give it different ones.
func EmptyRules(directory string, kinds []string) (rules map[string][]string, unclear []string, err error) {
	s, err := readSource(directory, kinds)
	if err != nil {
		return nil, nil, err
	}
	rules = make(map[string][]string)
	found := make(map[string]bool)
	record := func(kind string, list []string, known bool) {
		old, seen := rules[kind]
		if !known || seen && !slices.Equal(old, list) {
			found[kind] = true
		}
		rules[kind] = list
	}
	// The type of some resources is a variable. The functions around it usually
	// name the types that it can have, or else its file does.
	var variable []candidate
	for _, f := range s.functions() {
		s.resources(f, record, func(c candidate, named bool) {
			variable = append(variable, c)
			if !named {
				for kind := range s.names(f.file) {
					record(kind, c.rules, c.known)
				}
			}
		})
	}
	// Any other type of this package comes from one of them.
	for name := range s.bodies {
		for _, body := range s.bodies[name] {
			for kind := range s.names(body) {
				if _, seen := rules[kind]; !seen {
					for _, c := range variable {
						record(kind, c.rules, c.known)
					}
				}
			}
		}
	}
	for kind := range found {
		delete(rules, kind)
		unclear = append(unclear, kind)
	}
	slices.Sort(unclear)
	return rules, unclear, nil
}

// A function is a declaration with the arguments of one of its callers.
type function struct {
	name   string
	params []string
	body   *ast.BlockStmt
	file   *ast.File
}

// A candidate is one set of rules for a type that is a variable.
type candidate struct {
	rules []string
	known bool
}

func (s *source) functions() (all []function) {
	for name, declarations := range s.declarations {
		for _, d := range declarations {
			f := function{name: name, body: d.Body, file: s.files[d]}
			for _, field := range d.Type.Params.List {
				for _, param := range field.Names {
					f.params = append(f.params, param.Name)
				}
			}
			all = append(all, f)
		}
	}
	return all
}

type (
	recorder func(kind string, rules []string, known bool)
	// It tells if a function names the types.
	guesser func(c candidate, named bool)
)

// resources reports each resource that a function creates.
func (s *source) resources(f function, record recorder, guess guesser) {
	ast.Inspect(f.body, func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok {
			switch {
			case calls(call, "NewSimpleResource") && len(call.Args) == 5:
				s.resource(f, call.Args[2], call.Args[4], make(map[string]bool), record, guess)
			case calls(call, "NewResource") && len(call.Args) == 7:
				s.resource(f, call.Args[2], call.Args[5], make(map[string]bool), record, guess)
			}
		}
		return true
	})
}

// resource follows parameters to the callers of a function.
func (s *source) resource(f function, kind, rules ast.Expr, visited map[string]bool, record recorder, guess guesser) {
	kindAt, rulesAt := f.param(kind), f.param(rules)
	if kindAt < 0 && rulesAt < 0 {
		list, known := s.strings(rules)
		if text, ok := s.text(kind); ok {
			if s.kinds[text] {
				record(text, list, known)
			}
			return
		}
		guess(candidate{list, known}, s.nearby(f, visited, func(name string) { record(name, list, known) }))
		return
	}
	if visited[f.name] {
		return
	}
	visited[f.name] = true
	defer delete(visited, f.name)
	followed := false
	for _, caller := range s.functions() {
		ast.Inspect(caller.body, func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok && calls(call, f.name) && len(call.Args) == len(f.params) {
				kind, rules := kind, rules
				if kindAt >= 0 {
					kind = call.Args[kindAt]
				}
				if rulesAt >= 0 {
					rules = call.Args[rulesAt]
				}
				followed = true
				s.resource(caller, kind, rules, visited, record, guess)
			}
			return true
		})
	}
	if !followed {
		list, known := s.strings(rules)
		guess(candidate{list, known}, s.nearby(f, make(map[string]bool), func(name string) { record(name, list, known) }))
	}
}

func (f function) param(value ast.Expr) int {
	if id, ok := value.(*ast.Ident); ok {
		return slices.Index(f.params, id.Name)
	}
	return -1
}

// nearby lists the types that a function names, or else its callers.
func (s *source) nearby(f function, visited map[string]bool, visit func(string)) (found bool) {
	if named := s.names(f.body); len(named) != 0 {
		for name := range named {
			visit(name)
		}
		return true
	}
	if visited[f.name] {
		return false
	}
	visited[f.name] = true
	defer delete(visited, f.name)
	for _, caller := range s.functions() {
		if uses(caller.body, f.name) && s.nearby(caller, visited, visit) {
			found = true
		}
	}
	return found
}

func (s *source) text(value ast.Expr) (string, bool) {
	switch value := value.(type) {
	case *ast.BasicLit:
		text, err := strconv.Unquote(value.Value)
		return text, err == nil
	case *ast.Ident:
		if constant := s.values[value.Name]; constant != nil {
			return s.text(constant)
		}
	case *ast.ParenExpr:
		return s.text(value.X)
	}
	return "", false
}

// strings evaluates a list of constants.
func (s *source) strings(value ast.Expr) ([]string, bool) {
	switch value := value.(type) {
	case *ast.Ident:
		if value.Name == "nil" {
			return nil, true
		}
		if list := s.values[value.Name]; list != nil {
			return s.strings(list)
		}
	case *ast.CompositeLit:
		var list []string
		for _, element := range value.Elts {
			text, ok := s.text(element)
			if !ok {
				return nil, false
			}
			list = append(list, text)
		}
		return list, true
	case *ast.CallExpr:
		if calls(value, "Clone") && len(value.Args) == 1 {
			return s.strings(value.Args[0])
		}
		if calls(value, "append") && len(value.Args) != 0 && !value.Ellipsis.IsValid() {
			list, ok := s.strings(value.Args[0])
			for _, element := range value.Args[1:] {
				text, constant := s.text(element)
				list, ok = append(slices.Clip(list), text), ok && constant
			}
			return list, ok
		}
	}
	return nil, false
}

// prefixes lists the constants that the package puts in front of a type.
func prefixes(file *ast.File) (all []string) {
	ast.Inspect(file, func(node ast.Node) bool {
		if sum, ok := node.(*ast.BinaryExpr); ok {
			if first, ok := sum.X.(*ast.BasicLit); ok {
				if text, err := strconv.Unquote(first.Value); err == nil && strings.HasSuffix(text, "_") {
					all = append(all, text)
				}
			}
		}
		return true
	})
	return all
}
