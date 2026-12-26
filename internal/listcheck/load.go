// SPDX-License-Identifier: Apache-2.0

package listcheck

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
)

// Package is one type-checked package that matched the requested patterns.
type Package struct {
	Files []*ast.File
	Types *types.Package
	Info  *types.Info
}

type listedPackage struct {
	ImportPath string
	Dir        string
	GoFiles    []string
	Imports    []string
	ImportMap  map[string]string
	DepOnly    bool

	types *types.Package
	done  chan struct{}
}

// Load type-checks the matching packages from source. Dependencies are read
// from the module cache without their function bodies, so nothing is compiled
// and a cold build cache costs nothing.
func Load(dir string, patterns ...string) (*token.FileSet, []*Package, error) {
	args := append([]string{"list", "-deps", "-json=ImportPath,Dir,GoFiles,Imports,ImportMap,DepOnly", "--"}, patterns...)
	command := exec.Command("go", args...) // #nosec G204 -- patterns come from this repository's CI and tests.
	command.Dir = dir
	command.Env = append(os.Environ(), "CGO_ENABLED=0")
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		return nil, nil, fmt.Errorf("go list: %w\n%s", err, stderr.Bytes())
	}

	var order []*listedPackage
	byPath := map[string]*listedPackage{}
	for decoder := json.NewDecoder(bytes.NewReader(output)); ; {
		p := &listedPackage{done: make(chan struct{})}
		if err := decoder.Decode(p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, nil, fmt.Errorf("go list: %w", err)
		}
		order = append(order, p)
		byPath[p.ImportPath] = p
	}

	fset := token.NewFileSet()
	found := make([]*Package, len(order))
	failures := make([]error, len(order))
	slots := make(chan struct{}, runtime.GOMAXPROCS(0))
	var group sync.WaitGroup
	for i, p := range order {
		group.Go(func() {
			defer close(p.done)
			if p.ImportPath == "unsafe" {
				p.types = types.Unsafe
				return
			}
			// go list orders dependencies first and imports have no cycles.
			for _, path := range p.Imports {
				if dependency := byPath[path]; dependency != nil {
					<-dependency.done
				}
			}
			slots <- struct{}{}
			defer func() { <-slots }()
			found[i], failures[i] = p.check(fset, byPath)
		})
	}
	group.Wait()
	if err := errors.Join(failures...); err != nil {
		return nil, nil, err
	}
	matched := found[:0]
	for _, p := range found {
		if p != nil {
			matched = append(matched, p)
		}
	}
	return fset, matched, nil
}

func (p *listedPackage) check(fset *token.FileSet, byPath map[string]*listedPackage) (*Package, error) {
	mode := parser.SkipObjectResolution
	if !p.DepOnly {
		mode |= parser.ParseComments
	}
	files := make([]*ast.File, 0, len(p.GoFiles))
	for _, name := range p.GoFiles {
		file, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, mode)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	var failure error
	config := types.Config{
		IgnoreFuncBodies: p.DepOnly,
		Importer: importerFunc(func(path string) (*types.Package, error) {
			if mapped := p.ImportMap[path]; mapped != "" {
				path = mapped
			}
			if path == "unsafe" {
				return types.Unsafe, nil
			}
			if dependency := byPath[path]; dependency != nil && dependency.types != nil {
				return dependency.types, nil
			}
			return nil, fmt.Errorf("%s was not listed", path)
		}),
		Error: func(err error) {
			// Skipped bodies make the imports of a dependency look unused.
			if !p.DepOnly && failure == nil {
				failure = err
			}
		},
	}
	var info *types.Info
	if !p.DepOnly {
		info = &types.Info{
			Types:      map[ast.Expr]types.TypeAndValue{},
			Defs:       map[*ast.Ident]types.Object{},
			Uses:       map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
		}
	}
	p.types, _ = config.Check(p.ImportPath, fset, files, info)
	if p.DepOnly {
		return nil, nil
	}
	return &Package{Files: files, Types: p.types, Info: info}, failure
}

type importerFunc func(string) (*types.Package, error)

func (f importerFunc) Import(path string) (*types.Package, error) { return f(path) }
