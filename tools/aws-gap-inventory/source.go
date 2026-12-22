// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// maxCallDepth bounds how far same-package helpers are followed from a resource
// factory or CRUD function. The provider nests helpers at most this deep before
// reaching schema literals and state writes.
const maxCallDepth = 3

var importIgnoreRe = regexp.MustCompile(`@Testing\([^)]*importIgnore="([^"]+)"`)

// sourceResource holds what the provider source states about one managed
// resource type. Positions are "path:line" relative to the source root.
type sourceResource struct {
	declaredAt   string
	importerAt   string
	singletonAt  string
	deprecatedAt string
	readAt       string
	// readKnown is false when Read or the importer writes state through a
	// computed key or reflection, so a missing attribute proves nothing.
	readKnown bool
	readSets  map[string]bool
	// importIgnored maps attribute paths that the provider's own import
	// acceptance tests exclude from verification to the excluding position.
	importIgnored map[string]string
	// importVerifiedAt is an acceptance test step that imports the resource and
	// compares every attribute that importIgnored does not list.
	importVerifiedAt string
	// identityParts is the number of components the importer splits a
	// comma-separated ID into, or zero when it does not state one.
	identityParts int
}

type sourcePackage struct {
	root      string
	fileSet   *token.FileSet
	constants map[string]string
	names     map[string]string
	functions map[string][]*ast.FuncDecl
	structs   map[string]*ast.StructType
}

type registration struct {
	resource  string
	factory   string
	framework bool
	importer  bool
	singleton bool
	// identity lists the attributes the generated importer sets from the ID.
	identity []string
	// importID names the type that parses a multi-component ID.
	importID string
	position token.Pos
}

// scanProviderSource indexes the managed resources of a terraform-provider-aws
// checkout without executing or type-checking it.
func scanProviderSource(root string) (map[string]*sourceResource, error) {
	attributeNames, err := parseStringConstants(filepath.Join(root, "names", "attr_consts_gen.go"))
	if err != nil {
		return nil, err
	}
	registries, err := filepath.Glob(filepath.Join(root, "internal", "service", "*", "service_package_gen.go"))
	if err != nil {
		return nil, err
	}
	if len(registries) == 0 {
		return nil, fmt.Errorf("provider source %s has no service packages", root)
	}
	resources := map[string]*sourceResource{}
	for _, registry := range registries {
		if err := scanServicePackage(root, filepath.Dir(registry), attributeNames, resources); err != nil {
			return nil, err
		}
	}
	return resources, nil
}

func parseStringConstants(path string) (map[string]string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parse provider constants: %w", err)
	}
	constants := map[string]string{}
	collectStringConstants(file, constants)
	return constants, nil
}

func collectStringConstants(file *ast.File, constants map[string]string) {
	for _, declaration := range file.Decls {
		general, ok := declaration.(*ast.GenDecl)
		if !ok || general.Tok != token.CONST {
			continue
		}
		for _, spec := range general.Specs {
			value := spec.(*ast.ValueSpec)
			for i, name := range value.Names {
				if i < len(value.Values) {
					if literal, ok := stringLiteral(value.Values[i]); ok {
						constants[name.Name] = literal
					}
				}
			}
		}
	}
}

func scanServicePackage(root, dir string, attributeNames map[string]string, resources map[string]*sourceResource) error {
	pkg := &sourcePackage{
		root:      root,
		fileSet:   token.NewFileSet(),
		constants: map[string]string{},
		names:     attributeNames,
		functions: map[string][]*ast.FuncDecl{},
		structs:   map[string]*ast.StructType{},
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var tests []*ast.File
	var registry *ast.File
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		file, err := parser.ParseFile(pkg.fileSet, path, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return fmt.Errorf("parse provider source: %w", err)
		}
		if strings.HasSuffix(entry.Name(), "_test.go") {
			tests = append(tests, file)
			continue
		}
		if entry.Name() == "service_package_gen.go" {
			registry = file
		}
		pkg.index(file)
	}

	scanned := map[string]*sourceResource{}
	for _, registered := range pkg.registrations(registry) {
		resource := pkg.scanResource(registered)
		resources[registered.resource] = resource
		scanned[registered.resource] = resource
	}
	for _, file := range tests {
		pkg.scanImportTests(file, scanned)
	}
	return nil
}

func (p *sourcePackage) index(file *ast.File) {
	collectStringConstants(file, p.constants)
	for _, declaration := range file.Decls {
		switch declaration := declaration.(type) {
		case *ast.FuncDecl:
			key := declaration.Name.Name
			if receiver := receiverName(declaration); receiver != "" {
				p.functions["."+key] = append(p.functions["."+key], declaration)
				key = receiver + "." + key
			}
			p.functions[key] = append(p.functions[key], declaration)
		case *ast.GenDecl:
			for _, spec := range declaration.Specs {
				if spec, ok := spec.(*ast.TypeSpec); ok {
					if structure, ok := spec.Type.(*ast.StructType); ok {
						p.structs[spec.Name.Name] = structure
					}
				}
			}
		}
	}
}

func (p *sourcePackage) registrations(file *ast.File) []registration {
	var found []registration
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Name.Name != "FrameworkResources" && function.Name.Name != "SDKResources" {
			continue
		}
		ast.Inspect(function, func(node ast.Node) bool {
			literal, ok := node.(*ast.CompositeLit)
			if !ok {
				return true
			}
			registered := registration{framework: function.Name.Name == "FrameworkResources", position: literal.Pos()}
			for key, value := range literalFields(literal) {
				switch key {
				case "TypeName":
					registered.resource, _ = stringLiteral(value)
				case "Factory":
					if name, ok := value.(*ast.Ident); ok {
						registered.factory = name.Name
					}
				case "Import":
					registered.importer = true
					if wrapped, ok := value.(*ast.CompositeLit); ok {
						if parser, ok := literalFields(wrapped)["ImportID"].(*ast.CompositeLit); ok {
							if name, ok := parser.Type.(*ast.Ident); ok {
								registered.importID = name.Name
							}
						}
					}
				case "Identity":
					ast.Inspect(value, func(node ast.Node) bool {
						if selector, ok := node.(*ast.SelectorExpr); ok && strings.HasSuffix(selector.Sel.Name, "SingletonIdentity") {
							registered.singleton = true
						}
						if argument, ok := node.(ast.Expr); ok {
							if name, ok := p.stringValue(argument); ok {
								registered.identity = append(registered.identity, name)
							}
						}
						return true
					})
				}
			}
			if registered.resource == "" || registered.factory == "" {
				return true
			}
			found = append(found, registered)
			return false
		})
	}
	return found
}

func (p *sourcePackage) scanResource(registered registration) *sourceResource {
	resource := &sourceResource{
		declaredAt:    p.at(registered.position),
		readSets:      map[string]bool{},
		readKnown:     true,
		importIgnored: map[string]string{},
	}
	if registered.importer {
		resource.importerAt = resource.declaredAt
		for _, name := range registered.identity {
			resource.readSets[name] = true
		}
		if registered.importID != "" {
			for _, parse := range p.functions[registered.importID+".Parse"] {
				resource.identityParts = p.commaParts(parse)
			}
		}
	}
	if registered.singleton {
		resource.singletonAt = resource.declaredAt
	}
	factories := p.functions[registered.factory]
	if len(factories) == 0 {
		resource.readKnown = false
		return resource
	}
	resource.declaredAt = p.at(factories[0].Pos())
	if factories[0].Doc != nil {
		for _, comment := range factories[0].Doc.List {
			if match := importIgnoreRe.FindStringSubmatch(comment.Text); match != nil {
				for _, path := range strings.Split(match[1], ";") {
					resource.importIgnored[path] = p.at(comment.Pos())
				}
			}
		}
	}
	if registered.framework {
		p.scanFrameworkResource(factories[0], resource)
	} else {
		p.scanSDKResource(factories[0], resource)
	}
	return resource
}

func (p *sourcePackage) scanFrameworkResource(factory *ast.FuncDecl, resource *sourceResource) {
	// Framework models are written through reflection, so only the provider's
	// import tests can show which attributes Read does not recover.
	resource.readKnown = false
	ast.Inspect(factory, func(node ast.Node) bool {
		literal, ok := node.(*ast.CompositeLit)
		if !ok {
			return true
		}
		name, ok := literal.Type.(*ast.Ident)
		if !ok || p.structs[name.Name] == nil {
			return true
		}
		for _, method := range p.functions[name.Name+".ImportState"] {
			resource.importerAt = p.at(method.Pos())
		}
		for _, method := range p.functions[name.Name+".Read"] {
			resource.readAt = p.at(method.Pos())
		}
		for _, method := range p.functions[name.Name+".Schema"] {
			p.scanDeprecation(method, resource)
		}
		for _, method := range p.functions[name.Name+".Create"] {
			p.scanSingletonID(method, resource)
		}
		p.scanEmbeddedImporter(p.structs[name.Name], resource, 0)
		return true
	})
}

func (p *sourcePackage) scanEmbeddedImporter(structure *ast.StructType, resource *sourceResource, depth int) {
	for _, field := range structure.Fields.List {
		if len(field.Names) > 0 {
			continue
		}
		switch embedded := field.Type.(type) {
		case *ast.SelectorExpr:
			if strings.HasPrefix(embedded.Sel.Name, "WithImport") && resource.importerAt == "" {
				resource.importerAt = p.at(embedded.Pos())
			}
		case *ast.Ident:
			for _, method := range p.functions[embedded.Name+".ImportState"] {
				if resource.importerAt == "" {
					resource.importerAt = p.at(method.Pos())
				}
			}
			if nested := p.structs[embedded.Name]; nested != nil && depth < maxCallDepth {
				p.scanEmbeddedImporter(nested, resource, depth+1)
			}
		}
	}
}

func (p *sourcePackage) scanSDKResource(factory *ast.FuncDecl, resource *sourceResource) {
	var state []ast.Node
	p.walk(factory, func(node ast.Node) {
		literal, ok := node.(*ast.CompositeLit)
		if !ok || !isSelector(literal.Type, "schema", "Resource") {
			return
		}
		fields := literalFields(literal)
		// Nested blocks are schema.Resource literals too, but only a managed
		// resource declares how it is created.
		if fields["CreateWithoutTimeout"] == nil && fields["CreateContext"] == nil {
			return
		}
		if importer := fields["Importer"]; importer != nil {
			resource.importerAt = p.at(importer.Pos())
			state = append(state, importer)
		}
		for _, key := range []string{"ReadWithoutTimeout", "ReadContext"} {
			if read := fields[key]; read != nil {
				state = append(state, read)
				resource.readAt = p.at(read.Pos())
				if name, ok := read.(*ast.Ident); ok && len(p.functions[name.Name]) > 0 {
					resource.readAt = p.at(p.functions[name.Name][0].Pos())
				}
			}
		}
		for _, key := range []string{"CreateWithoutTimeout", "CreateContext"} {
			if create := fields[key]; create != nil {
				p.scanSingletonID(create, resource)
			}
		}
		if message := fields["DeprecationMessage"]; message != nil {
			resource.deprecatedAt = p.at(message.Pos())
		}
	})
	if len(state) == 0 {
		resource.readKnown = false
	}
	for _, node := range state {
		p.walk(node, func(node ast.Node) { p.recordStateWrite(node, resource) })
	}
}

func (p *sourcePackage) recordStateWrite(node ast.Node, resource *sourceResource) {
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return
	}
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "Set" || len(call.Args) != 2 {
		return
	}
	key, ok := p.stringValue(call.Args[0])
	if !ok {
		resource.readKnown = false
		return
	}
	if !p.echoesState(call.Args[1], key) {
		resource.readSets[key] = true
	}
}

// echoesState reports whether a value only copies prior state for the same key,
// which recovers nothing after an import.
func (p *sourcePackage) echoesState(value ast.Expr, key string) bool {
	if assertion, ok := value.(*ast.TypeAssertExpr); ok {
		value = assertion.X
	}
	call, ok := value.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return false
	}
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "Get" {
		return false
	}
	previous, ok := p.stringValue(call.Args[0])
	return ok && previous == key
}

func (p *sourcePackage) scanDeprecation(root ast.Node, resource *sourceResource) {
	ast.Inspect(root, func(node ast.Node) bool {
		literal, ok := node.(*ast.CompositeLit)
		if !ok || !isSelector(literal.Type, "schema", "Schema") {
			return true
		}
		if message := literalFields(literal)["DeprecationMessage"]; message != nil {
			resource.deprecatedAt = p.at(message.Pos())
		}
		return false
	})
}

// scanSingletonID records resources whose identity is only the account or
// region, which therefore exist whether or not anyone configured them.
func (p *sourcePackage) scanSingletonID(root ast.Node, resource *sourceResource) {
	record := func(value ast.Expr) {
		found := false
		ast.Inspect(value, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			if selector, ok := call.Fun.(*ast.SelectorExpr); ok && (selector.Sel.Name == "AccountID" || selector.Sel.Name == "Region") {
				found = true
				return false
			}
			// A longer identifier can embed the account; that is not a singleton.
			if name, ok := call.Fun.(*ast.Ident); ok && p.functions[name.Name] != nil {
				found = false
				return false
			}
			return true
		})
		if found && resource.singletonAt == "" {
			if call, ok := value.(*ast.CallExpr); ok {
				if selector, ok := call.Fun.(*ast.SelectorExpr); ok && selector.Sel.Name != "Sprintf" && selector.Sel.Name != "Join" {
					resource.singletonAt = p.at(value.Pos())
				}
			}
		}
	}
	visit := func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.CallExpr:
			if selector, ok := node.Fun.(*ast.SelectorExpr); ok && selector.Sel.Name == "SetId" && len(node.Args) == 1 {
				record(node.Args[0])
			}
		case *ast.AssignStmt:
			for i, target := range node.Lhs {
				if selector, ok := target.(*ast.SelectorExpr); ok && selector.Sel.Name == "ID" && i < len(node.Rhs) {
					record(node.Rhs[i])
				}
			}
		}
		return true
	}
	if name, ok := root.(*ast.Ident); ok {
		for _, function := range p.functions[name.Name] {
			ast.Inspect(function, visit)
		}
		return
	}
	ast.Inspect(root, visit)
}

// commaParts returns how many comma-separated components a Parse method cuts an
// ID into. It returns zero when loops or other splitting make the count unknown.
func (p *sourcePackage) commaParts(parse *ast.FuncDecl) int {
	// uncut holds the ID and the pieces of it that no call has cut yet, so
	// chained cuts add up while alternative cuts of one value count once.
	uncut := map[string]bool{}
	for _, parameter := range parse.Type.Params.List {
		for _, name := range parameter.Names {
			uncut[name.Name] = true
		}
	}
	cuts, known := 0, true
	ast.Inspect(parse, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.ForStmt, *ast.RangeStmt:
			known = false
		case *ast.CallExpr:
			if selector, ok := node.Fun.(*ast.SelectorExpr); ok && strings.HasPrefix(selector.Sel.Name, "Split") {
				known = false
			}
		case *ast.AssignStmt:
			if len(node.Rhs) != 1 {
				return true
			}
			call, ok := node.Rhs[0].(*ast.CallExpr)
			if !ok || !isSelector(call.Fun, "strings", "Cut") || len(call.Args) != 2 {
				return true
			}
			input, ok := call.Args[0].(*ast.Ident)
			if !ok || !uncut[input.Name] {
				return true
			}
			delete(uncut, input.Name)
			for _, target := range node.Lhs[:2] {
				if name, ok := target.(*ast.Ident); ok {
					uncut[name.Name] = true
				}
			}
			if p.isComma(call.Args[1]) {
				cuts++
			}
		}
		return true
	})
	if !known || cuts == 0 {
		return 0
	}
	return cuts + 1
}

func (p *sourcePackage) isComma(separator ast.Expr) bool {
	if name, ok := separator.(*ast.SelectorExpr); ok && name.Sel.Name == "ResourceIdSeparator" {
		return true
	}
	value, ok := p.stringValue(separator)
	return ok && value == ","
}

// walk visits a node and the same-package functions it references.
func (p *sourcePackage) walk(root ast.Node, visit func(ast.Node)) {
	seen := map[*ast.FuncDecl]bool{}
	var follow func(ast.Node, int)
	follow = func(node ast.Node, depth int) {
		ast.Inspect(node, func(node ast.Node) bool {
			if node == nil {
				return false
			}
			visit(node)
			if depth >= maxCallDepth {
				return true
			}
			var name string
			switch node := node.(type) {
			case *ast.Ident:
				name = node.Name
			case *ast.CallExpr:
				if selector, ok := node.Fun.(*ast.SelectorExpr); ok {
					name = "." + selector.Sel.Name
				}
			}
			for _, function := range p.functions[name] {
				if !seen[function] {
					seen[function] = true
					follow(function.Body, depth+1)
				}
			}
			return true
		})
	}
	follow(root, 0)
}

func (p *sourcePackage) scanImportTests(file *ast.File, resources map[string]*sourceResource) {
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		variables := map[string]string{}
		ast.Inspect(function.Body, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				for i, target := range node.Lhs {
					if name, ok := target.(*ast.Ident); ok && i < len(node.Rhs) {
						if value, ok := stringLiteral(node.Rhs[i]); ok {
							variables[name.Name] = value
						}
					}
				}
			case *ast.CompositeLit:
				fields := literalFields(node)
				if name, ok := fields["ImportStateVerify"].(*ast.Ident); !ok || name.Name != "true" {
					return true
				}
				address, ok := p.stringValue(fields["ResourceName"])
				if name, isName := fields["ResourceName"].(*ast.Ident); !ok && isName {
					address = variables[name.Name]
				}
				resourceType, _, _ := strings.Cut(address, ".")
				resource := resources[resourceType]
				if resource == nil {
					return true
				}
				if resource.importVerifiedAt == "" {
					resource.importVerifiedAt = p.at(node.Pos())
				}
				if ignored, ok := fields["ImportStateVerifyIgnore"].(*ast.CompositeLit); ok {
					for _, element := range ignored.Elts {
						if path, ok := p.stringValue(element); ok {
							resource.importIgnored[path] = p.at(element.Pos())
						}
					}
				}
			}
			return true
		})
	}
}

func (p *sourcePackage) stringValue(expression ast.Expr) (string, bool) {
	switch expression := expression.(type) {
	case *ast.Ident:
		value, ok := p.constants[expression.Name]
		return value, ok
	case *ast.SelectorExpr:
		if isSelector(expression, "names", expression.Sel.Name) {
			value, ok := p.names[expression.Sel.Name]
			return value, ok
		}
	}
	return stringLiteral(expression)
}

func (p *sourcePackage) at(position token.Pos) string {
	resolved := p.fileSet.Position(position)
	path, err := filepath.Rel(p.root, resolved.Filename)
	if err != nil {
		path = resolved.Filename
	}
	return fmt.Sprintf("%s:%d", filepath.ToSlash(path), resolved.Line)
}

func receiverName(function *ast.FuncDecl) string {
	if function.Recv == nil || len(function.Recv.List) == 0 {
		return ""
	}
	receiver := function.Recv.List[0].Type
	if pointer, ok := receiver.(*ast.StarExpr); ok {
		receiver = pointer.X
	}
	if name, ok := receiver.(*ast.Ident); ok {
		return name.Name
	}
	return ""
}

func literalFields(literal *ast.CompositeLit) map[string]ast.Expr {
	fields := map[string]ast.Expr{}
	for _, element := range literal.Elts {
		if pair, ok := element.(*ast.KeyValueExpr); ok {
			if name, ok := pair.Key.(*ast.Ident); ok {
				fields[name.Name] = pair.Value
			}
		}
	}
	return fields
}

func isSelector(expression ast.Expr, qualifier, name string) bool {
	selector, ok := expression.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != name {
		return false
	}
	identifier, ok := selector.X.(*ast.Ident)
	return ok && identifier.Name == qualifier
}

func stringLiteral(expression ast.Expr) (string, bool) {
	literal, ok := expression.(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		return "", false
	}
	value, err := unquote(literal.Value)
	return value, err == nil
}
