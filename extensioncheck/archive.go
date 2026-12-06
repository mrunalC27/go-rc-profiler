package extensioncheck

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	modzip "golang.org/x/mod/zip"
)

// ModuleArchives resolves generated binding packages from Go module ZIPs held
// in memory, in place of the Go toolchain and module cache. Each archive is
// the exact ZIP a Go module proxy serves at $GOPROXY/<module>/@v/<version>.zip.
//
// It supports environments that cannot run the go command, such as a
// WebAssembly build in a browser. The package resources pass the same checks
// as installed packages do. A package dependency is checked against the
// module ZIP SHA-256 its dependent recorded, using the supplied archive of
// that dependency, so every dependency in the closure must be supplied.
//
// What ModuleArchives cannot check is the go.sum and checksum database
// verification that go mod verify performs for the workload's own requirements:
// the archives of the packages a workload imports directly are trusted as
// supplied.
type ModuleArchives struct {
	modules  map[string]*archivedModule
	packages map[string]goListPackage
}

type archivedModule struct {
	module goListModule
	data   []byte
	goMod  []byte
}

// NewModuleArchives reads module ZIPs and indexes the generated binding
// packages they contain. A module path may be supplied only once.
func NewModuleArchives(archives [][]byte) (*ModuleArchives, error) {
	result := &ModuleArchives{modules: map[string]*archivedModule{}, packages: map[string]goListPackage{}}
	for index, data := range archives {
		if err := result.add(data); err != nil {
			return nil, fmt.Errorf("module archive %d: %w", index, err)
		}
	}
	return result, nil
}

func (a *ModuleArchives) add(data []byte) error {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	if len(reader.File) == 0 {
		return errors.New("module zip is empty")
	}
	version, err := archiveModuleVersion(reader.File[0].Name)
	if err != nil {
		return err
	}
	if err := checkModuleZip(version, data); err != nil {
		return fmt.Errorf("%s@%s: %w", version.Path, version.Version, err)
	}
	if other := a.modules[version.Path]; other != nil {
		return fmt.Errorf("module %s is supplied more than once (%s and %s)", version.Path, other.module.Version, version.Version)
	}
	root := version.Path + "@" + version.Version
	files, err := fs.Sub(reader, root)
	if err != nil {
		return err
	}
	goModName := root + "/go.mod"
	goMod, err := fs.ReadFile(files, "go.mod")
	if err != nil {
		return fmt.Errorf("%s: %w", goModName, err)
	}
	parsed, err := modfile.Parse(goModName, goMod, nil)
	if err != nil {
		return err
	}
	if parsed.Module == nil || parsed.Module.Mod.Path != version.Path {
		return fmt.Errorf("%s does not declare module %s", goModName, version.Path)
	}
	module := goListModule{Path: version.Path, Version: version.Version, Dir: root, GoMod: goModName}
	if parsed.Go != nil {
		module.GoVersion = parsed.Go.Version
	}
	a.modules[version.Path] = &archivedModule{module: module, data: data, goMod: goMod}

	directories := map[string]bool{}
	for _, file := range reader.File {
		name := strings.TrimPrefix(file.Name, root+"/")
		if path.Base(name) == bindingsFile {
			directories[path.Dir(name)] = true
		}
	}
	for directory := range directories {
		importPath, dir := version.Path, root
		if directory != "." {
			importPath, dir = version.Path+"/"+directory, root+"/"+directory
		}
		packageFiles, err := fs.Sub(files, directory)
		if err != nil {
			return err
		}
		name, err := archivedPackageName(packageFiles)
		if err != nil {
			return fmt.Errorf("%s: %w", importPath, err)
		}
		if other, found := a.packages[importPath]; found {
			return fmt.Errorf("package %s is supplied by both %s and %s", importPath, other.Module.Path, version.Path)
		}
		owner := module
		a.packages[importPath] = goListPackage{ImportPath: importPath, Name: name, Dir: dir, Module: &owner, files: packageFiles}
	}
	return nil
}

// archiveModuleVersion reads the module path and version from the
// "<module>@<version>/" prefix every file name of a module ZIP carries.
func archiveModuleVersion(name string) (module.Version, error) {
	at := strings.Index(name, "@")
	if at <= 0 {
		return module.Version{}, fmt.Errorf("file %q is not inside a <module>@<version>/ directory", name)
	}
	slash := strings.Index(name[at:], "/")
	if slash < 0 {
		return module.Version{}, fmt.Errorf("file %q is not inside a <module>@<version>/ directory", name)
	}
	return module.Version{Path: name[:at], Version: name[at+1 : at+slash]}, nil
}

// archivedPackageName returns the package clause shared by the non-test Go
// files of a package directory, as go list reports it.
func archivedPackageName(files fs.FS) (string, error) {
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return "", err
	}
	name := ""
	for _, entry := range entries {
		file := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			continue
		}
		source, err := fs.ReadFile(files, file)
		if err != nil {
			return "", err
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, source, parser.PackageClauseOnly)
		if err != nil {
			return "", err
		}
		if name != "" && parsed.Name.Name != name {
			return "", fmt.Errorf("package directory mixes packages %s and %s", name, parsed.Name.Name)
		}
		name = parsed.Name.Name
	}
	if name == "" {
		return "", errors.New("package directory has no Go source")
	}
	return name, nil
}

// ImportPaths lists the generated binding packages in the archives.
func (a *ModuleArchives) ImportPaths() []string {
	paths := make([]string, 0, len(a.packages))
	for path := range a.packages {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

// ResolveGoPackages validates the requested binding packages and their exact
// package dependency closure from the archives. If importPaths is empty, every
// binding package in the archives is validated.
func (a *ModuleArchives) ResolveGoPackages(ctx context.Context, importPaths []string) ([]*VerifiedGoPackage, error) {
	paths := importPaths
	if len(paths) == 0 {
		paths = a.ImportPaths()
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no generated Go binding packages found in the supplied module archives")
	}
	listed := make(map[string]goListPackage, len(a.packages))
	for path, pkg := range a.packages {
		listed[path] = pkg
	}
	for _, path := range paths {
		if _, found := listed[path]; !found {
			return nil, fmt.Errorf("%s is not a generated binding package in the supplied module archives", path)
		}
	}
	paths = append([]string(nil), paths...)
	sort.Strings(paths)
	modules := make(map[string]goListModule, len(a.modules))
	for path, archived := range a.modules {
		modules[path] = archived.module
	}
	return resolvePackageClosure(ctx, a, listed, modules, paths)
}

func (a *ModuleArchives) exactPackage(_ context.Context, path string, _ goListModule) (goListPackage, error) {
	pkg, found := a.packages[path]
	if !found {
		return goListPackage{}, a.unresolved(path)
	}
	return pkg, nil
}

func (a *ModuleArchives) unresolved(path string) error {
	return fmt.Errorf("binding package %s is required but no supplied module archive contains it", path)
}

func (a *ModuleArchives) goMod(module *goListModule) ([]byte, error) {
	archived := a.modules[module.Path]
	if archived == nil || archived.module.Version != module.Version {
		return nil, fmt.Errorf("no module archive supplies %s@%s", module.Path, module.Version)
	}
	return archived.goMod, nil
}

func (a *ModuleArchives) moduleArchive(_ context.Context, path, version string) (moduleArchive, error) {
	archived := a.modules[path]
	if archived == nil {
		return moduleArchive{}, fmt.Errorf("no module archive supplies %s@%s", path, version)
	}
	if archived.module.Version != version {
		return moduleArchive{}, fmt.Errorf("module archive supplies %s@%s, but %s is required", path, archived.module.Version, version)
	}
	return moduleArchive{data: archived.data}, nil
}

// checkModuleZip applies the checks modzip.CheckZip makes to a module ZIP on
// disk to one held in memory: canonical module version, total and per-file
// size limits, the <module>@<version>/ prefix, clean and valid file paths,
// case-insensitive collisions and go.mod placement.
func checkModuleZip(version module.Version, data []byte) error {
	if canonical := module.CanonicalVersion(version.Version); canonical != version.Version {
		return fmt.Errorf("version %q is not canonical (should be %q)", version.Version, canonical)
	}
	if err := module.Check(version.Path, version.Version); err != nil {
		return err
	}
	if int64(len(data)) > modzip.MaxZipFile {
		return fmt.Errorf("module zip file is too large (%d bytes; limit is %d bytes)", len(data), modzip.MaxZipFile)
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	prefix := version.Path + "@" + version.Version + "/"
	collisions := map[string]archivePath{}
	var size uint64
	var invalid []string
	fail := func(file *zip.File, err error) {
		invalid = append(invalid, fmt.Sprintf("%s: %v", file.Name, err))
	}
	for _, file := range reader.File {
		if !strings.HasPrefix(file.Name, prefix) {
			fail(file, fmt.Errorf("path does not have prefix %q", prefix))
			continue
		}
		name := file.Name[len(prefix):]
		if name == "" {
			continue
		}
		isDir := strings.HasSuffix(name, "/")
		if isDir {
			name = name[:len(name)-1]
		}
		if path.Clean(name) != name {
			fail(file, errors.New("file path is not clean"))
			continue
		}
		if err := module.CheckFilePath(name); err != nil {
			fail(file, err)
			continue
		}
		if err := checkArchiveCollision(collisions, name, isDir); err != nil {
			fail(file, err)
			continue
		}
		if isDir {
			continue
		}
		if base := path.Base(name); strings.EqualFold(base, "go.mod") {
			if base != name {
				fail(file, errors.New("go.mod file not in module root directory"))
				continue
			}
			if name != "go.mod" {
				fail(file, errors.New("go.mod files must have lowercase names"))
				continue
			}
		}
		if file.UncompressedSize64 > uint64(modzip.MaxZipFile)-size {
			return fmt.Errorf("total uncompressed size of module contents too large (max size is %d bytes)", modzip.MaxZipFile)
		}
		size += file.UncompressedSize64
		if name == "go.mod" && file.UncompressedSize64 > modzip.MaxGoMod {
			fail(file, fmt.Errorf("go.mod file too large (max size is %d bytes)", modzip.MaxGoMod))
			continue
		}
		if name == "LICENSE" && file.UncompressedSize64 > modzip.MaxLICENSE {
			fail(file, fmt.Errorf("LICENSE file too large (max size is %d bytes)", modzip.MaxLICENSE))
		}
	}
	if len(invalid) > 0 {
		return errors.New(strings.Join(invalid, "\n"))
	}
	return nil
}

type archivePath struct {
	path  string
	isDir bool
}

func checkArchiveCollision(seen map[string]archivePath, name string, isDir bool) error {
	fold := foldPath(name)
	if other, found := seen[fold]; found {
		if name != other.path {
			return fmt.Errorf("case-insensitive file name collision: %q and %q", other.path, name)
		}
		if isDir != other.isDir {
			return fmt.Errorf("entry %q is both a file and a directory", name)
		}
		if !isDir {
			return fmt.Errorf("multiple entries for file %q", name)
		}
	} else {
		seen[fold] = archivePath{path: name, isDir: isDir}
	}
	if parent := path.Dir(name); parent != "." {
		return checkArchiveCollision(seen, parent, true)
	}
	return nil
}

// foldPath maps every rune to the smallest rune of its case-folding orbit, as
// the Go command does when it compares module file names.
func foldPath(name string) string {
	var builder strings.Builder
	for _, r := range name {
		if r == utf8.RuneError {
			builder.WriteRune(r)
			continue
		}
		smallest := r
		for folded := unicode.SimpleFold(r); folded != r; folded = unicode.SimpleFold(folded) {
			if folded < smallest {
				smallest = folded
			}
		}
		builder.WriteRune(smallest)
	}
	return builder.String()
}
