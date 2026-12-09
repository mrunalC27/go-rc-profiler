// Package extractor generates a Runtime Conditions Profile from Go source.
//
// A profile is reconstructed from the generated binding declarations a workload makes, using the
// Go toolchain's type information, and is verified against the installed bindings before it is
// returned.
//
// Nothing in the target workload is executed. The Go toolchain is used to type-check it, which is
// what makes a declaration attributable to the package that generates it.
package extractor

import (
	"context"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"io/fs"
	"path/filepath"

	"github.com/runtimeconditions/go-rc-profiler/extensioncheck"
	"github.com/runtimeconditions/go-rc-profiler/extractor/internal/gosource"
)

// GeneratedOptions contains only profile identity supplied by the caller. The
// generated-binding path has no syntax-only, validation, or catalog bypasses.
type GeneratedOptions struct {
	Name            string
	WorkloadURI     string
	WorkloadVersion string
}

type profileWorkload struct {
	URI     string `json:"uri" yaml:"uri"`
	Version string `json:"version,omitempty" yaml:"version,omitempty"`
}

// ExtractGeneratedDir reconstructs generated declarations from Go type
// information and validates the complete profile before returning it.
func ExtractGeneratedDir(dir string, opts GeneratedOptions) (map[string]any, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	fset, files, semantic, err := gosource.Load(absDir)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 || semantic == nil {
		return nil, fmt.Errorf("no type-checked Go source found in %s", absDir)
	}
	ctx := context.Background()
	packages, err := extensioncheck.ResolveImportedGoPackages(ctx, absDir, nil)
	if err != nil {
		return nil, err
	}
	resolve := func(ctx context.Context, importPaths []string) ([]*extensioncheck.VerifiedGoPackage, error) {
		return extensioncheck.ResolveImportedGoPackages(ctx, absDir, importPaths)
	}
	return extractGenerated(ctx, fset, files, semantic, packages, resolve, opts, absDir)
}

// SourceFilename is the file name diagnostics use for the source passed to
// ExtractGeneratedSource.
const SourceFilename = "workload.go"

// ExtractGeneratedSource reconstructs generated declarations from one Go
// source file held in memory and validates the complete profile before
// returning it, without the Go toolchain, a module cache or a file system.
//
// archives are the Go module ZIPs of the generated binding packages the
// source imports and of every binding package they depend on, exactly as a Go
// module proxy serves them. Every binding package in archives is verified
// before the source is type-checked against it. The source is a complete Go
// file; it can import the supplied binding packages and nothing else, the
// standard library included.
func ExtractGeneratedSource(source string, archives [][]byte, opts GeneratedOptions) (map[string]any, error) {
	if opts.Name == "" || opts.WorkloadURI == "" || opts.WorkloadVersion == "" {
		return nil, fmt.Errorf("profile name, workload URI and workload version are required")
	}
	modules, err := extensioncheck.NewModuleArchives(archives)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	packages, err := modules.ResolveGoPackages(ctx, nil)
	if err != nil {
		return nil, err
	}
	sources := make(map[string]fs.FS, len(packages))
	for _, pkg := range packages {
		sources[pkg.ImportPath] = pkg.Files()
	}
	fset := token.NewFileSet()
	files, semantic, err := gosource.LoadSource(fset, SourceFilename, source, gosource.NewSourceImporter(fset, sources))
	if err != nil {
		return nil, err
	}
	return extractGenerated(ctx, fset, files, semantic, packages, modules.ResolveGoPackages, opts, SourceFilename)
}

func extractGenerated(ctx context.Context, fset *token.FileSet, files []gosource.File, semantic *gosource.Semantic, packages []*extensioncheck.VerifiedGoPackage, resolve extensioncheck.PackageResolver, opts GeneratedOptions, where string) (map[string]any, error) {
	reader := newGeneratedReader(fset, semantic, packages)
	var conditions []any
	var sources [][]string
	for _, file := range files {
		if err := reader.rejectDeclarationAliases(file.Syntax); err != nil {
			return nil, err
		}
		var readErr error
		ast.Inspect(file.Syntax, func(node ast.Node) bool {
			if readErr != nil {
				return false
			}
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			function, ok := semantic.ObjectForExpr(call.Fun).(*types.Func)
			if !ok || function.Pkg() == nil {
				return true
			}
			declaration := reader.declarations[function.Pkg().Path()+"\x00"+function.Name()]
			if declaration == nil {
				return true
			}
			condition, used, err := reader.readDeclaration(call, function, declaration)
			if err != nil {
				readErr = gosource.NodeError(fset, call, fmt.Errorf("%s (%s): %w", function.Name(), manifestString(manifestObject(declaration, "modelRef"), "coordinate"), err))
				return false
			}
			conditions = append(conditions, condition)
			sources = append(sources, used)
			return true
		})
		if readErr != nil {
			return nil, readErr
		}
	}
	if len(conditions) == 0 {
		return nil, fmt.Errorf("no generated binding declarations found in %s", where)
	}
	profile := map[string]any{
		"apiVersion": "runtimeconditions.io/v1alpha1",
		"kind":       "RuntimeConditionsProfile",
		"metadata":   map[string]any{"name": opts.Name},
		"workload": profileWorkload{
			URI:     opts.WorkloadURI,
			Version: opts.WorkloadVersion,
		},
		"conditions": conditions,
	}
	return extensioncheck.FinalizeResolvedProfile(ctx, resolve, profile, sources)
}

// workloadSection leaves version out when the caller gave none.
func workloadSection(opts GeneratedOptions) map[string]any {
	workload := map[string]any{"uri": opts.WorkloadURI}
	if opts.WorkloadVersion != "" {
		workload["version"] = opts.WorkloadVersion
	}
	return workload
}
