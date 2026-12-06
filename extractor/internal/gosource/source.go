package gosource

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"sort"
	"strings"
)

// SourcePackagePath is the import path given to a workload loaded with
// LoadSource, which has no module of its own.
const SourcePackagePath = "workload"

// LoadSource type-checks one Go source file held in memory, without the Go
// toolchain. Imports are resolved only by importer, so a workload loaded this
// way can import exactly the packages importer supplies. Like Load, it fails
// on any syntax or type error rather than returning partial type information.
func LoadSource(fset *token.FileSet, filename, source string, importer types.Importer) ([]File, *Semantic, error) {
	syntax, err := parser.ParseFile(fset, filename, source, parser.SkipObjectResolution)
	if err != nil {
		return nil, nil, fmt.Errorf("parse %s: %w", filename, err)
	}
	info := newInfo()
	var failures []string
	config := &types.Config{
		Importer: importer,
		Error: func(err error) {
			failures = append(failures, err.Error())
		},
	}
	_, _ = config.Check(SourcePackagePath, fset, []*ast.File{syntax}, info)
	if len(failures) > 0 {
		return nil, nil, fmt.Errorf("type-check failed: %s", strings.Join(failures, "; "))
	}
	semantic := newSemantic()
	semantic.absorb(info)
	return []File{{Path: filename, Syntax: syntax}}, semantic, nil
}

func newInfo() *types.Info {
	return &types.Info{
		Types:      map[ast.Expr]types.TypeAndValue{},
		Defs:       map[*ast.Ident]types.Object{},
		Uses:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
}

// SourceImporter type-checks imported packages from their Go source, read
// from an fs.FS per import path. The non-test .go files at the root of each
// fs.FS make up the package. A package is checked once, on first import.
type SourceImporter struct {
	fset     *token.FileSet
	sources  map[string]fs.FS
	packages map[string]*types.Package
	loading  map[string]bool
}

// NewSourceImporter returns an importer for the packages in sources, keyed by
// import path. Any other import, the standard library included, fails.
func NewSourceImporter(fset *token.FileSet, sources map[string]fs.FS) *SourceImporter {
	return &SourceImporter{fset: fset, sources: sources, packages: map[string]*types.Package{}, loading: map[string]bool{}}
}

// Import implements types.Importer.
func (s *SourceImporter) Import(path string) (*types.Package, error) {
	if pkg := s.packages[path]; pkg != nil {
		return pkg, nil
	}
	files := s.sources[path]
	if files == nil {
		available := make([]string, 0, len(s.sources))
		for name := range s.sources {
			available = append(available, name)
		}
		sort.Strings(available)
		return nil, fmt.Errorf("package %q is not available: only the supplied binding packages can be imported (%s)", path, strings.Join(available, ", "))
	}
	if s.loading[path] {
		return nil, fmt.Errorf("import cycle through %s", path)
	}
	s.loading[path] = true
	defer delete(s.loading, path)
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var syntax []*ast.File
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, err := fs.ReadFile(files, name)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		file, err := parser.ParseFile(s.fset, path+"/"+name, source, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		syntax = append(syntax, file)
	}
	if len(syntax) == 0 {
		return nil, fmt.Errorf("%s: package has no Go source", path)
	}
	var failures []error
	config := &types.Config{Importer: s, Error: func(err error) { failures = append(failures, err) }}
	pkg, _ := config.Check(path, s.fset, syntax, nil)
	if len(failures) > 0 {
		return nil, fmt.Errorf("type-check %s: %w", path, errors.Join(failures...))
	}
	s.packages[path] = pkg
	return pkg, nil
}
