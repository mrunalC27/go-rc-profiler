package extensioncheck

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/mod/module"
	modzip "golang.org/x/mod/zip"
)

type zipEntry struct{ name, body string }

func makeZip(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		header.SetModTime(time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC))
		header.SetMode(0o644)
		stream, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := stream.Write([]byte(entry.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

// The in-memory check must agree with modzip.CheckZip, which needs a file.
func TestCheckModuleZipAgreesWithModzip(t *testing.T) {
	const prefix = "example.com/binding@v1.0.0/"
	version := module.Version{Path: "example.com/binding", Version: "v1.0.0"}
	goMod := zipEntry{prefix + "go.mod", "module example.com/binding\n"}
	cases := map[string]struct {
		version module.Version
		entries []zipEntry
	}{
		"valid":                {version, []zipEntry{goMod, {prefix + "bindings.go", "package binding\n"}, {prefix + "sub/x.yaml", "x"}}},
		"directory entries":    {version, []zipEntry{goMod, {prefix + "sub/", ""}, {prefix + "sub/x.yaml", "x"}}},
		"wrong prefix":         {version, []zipEntry{goMod, {"example.com/other@v1.0.0/x.go", "package x\n"}}},
		"case collision":       {version, []zipEntry{goMod, {prefix + "A.go", "package a\n"}, {prefix + "a.go", "package a\n"}}},
		"duplicate file":       {version, []zipEntry{goMod, {prefix + "a.go", "package a\n"}, {prefix + "a.go", "package a\n"}}},
		"file and directory":   {version, []zipEntry{goMod, {prefix + "a", "x"}, {prefix + "a/b", "x"}}},
		"nested go.mod":        {version, []zipEntry{goMod, {prefix + "sub/go.mod", "module x\n"}}},
		"upper case go.mod":    {version, []zipEntry{{prefix + "GO.MOD", "module x\n"}}},
		"unclean path":         {version, []zipEntry{goMod, {prefix + "a/../b.go", "package b\n"}}},
		"invalid file path":    {version, []zipEntry{goMod, {prefix + "a:b.go", "package b\n"}}},
		"non-canonical":        {module.Version{Path: "example.com/binding", Version: "v1.0"}, []zipEntry{{"example.com/binding@v1.0/go.mod", "module example.com/binding\n"}}},
		"invalid module path":  {module.Version{Path: "Example..com/binding", Version: "v1.0.0"}, []zipEntry{{"Example..com/binding@v1.0.0/go.mod", "module x\n"}}},
		"major version suffix": {module.Version{Path: "example.com/binding", Version: "v2.0.0"}, []zipEntry{{"example.com/binding@v2.0.0/go.mod", "module x\n"}}},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			data := makeZip(t, test.entries...)
			file := filepath.Join(t.TempDir(), "module.zip")
			if err := os.WriteFile(file, data, 0o644); err != nil {
				t.Fatal(err)
			}
			_, want := modzip.CheckZip(test.version, file)
			got := checkModuleZip(test.version, data)
			if (want == nil) != (got == nil) {
				t.Fatalf("modzip.CheckZip: %v; checkModuleZip: %v", want, got)
			}
			if valid := name == "valid" || name == "directory entries"; valid != (got == nil) {
				t.Fatalf("valid %v, got %v", valid, got)
			}
		})
	}
}

func TestArchiveModuleVersionReadsThePrefix(t *testing.T) {
	version, err := archiveModuleVersion("runtimeconditions.io/x/rc/env@v0.4.0/go.mod")
	if err != nil || version.Path != "runtimeconditions.io/x/rc/env" || version.Version != "v0.4.0" {
		t.Fatalf("%v %v", version, err)
	}
	for _, name := range []string{"go.mod", "@v1.0.0/go.mod", "example.com/x@v1.0.0"} {
		if _, err := archiveModuleVersion(name); err == nil {
			t.Errorf("%q has no module prefix but was accepted", name)
		}
	}
}

func TestNewModuleArchivesIndexesBindingPackages(t *testing.T) {
	const prefix = "example.com/binding@v1.2.3/"
	data := makeZip(t,
		zipEntry{prefix + "go.mod", "module example.com/binding\n\ngo 1.25\n"},
		zipEntry{prefix + "bindings.go", "package binding\n"},
		zipEntry{prefix + bindingsFile, "kind: x\n"},
		zipEntry{prefix + "nested/bindings.go", "package nested\n"},
		zipEntry{prefix + "nested/" + bindingsFile, "kind: x\n"},
		zipEntry{prefix + "plain/plain.go", "package plain\n"},
	)
	archives, err := NewModuleArchives([][]byte{data})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(archives.ImportPaths(), ","); got != "example.com/binding,example.com/binding/nested" {
		t.Fatalf("binding packages: %s", got)
	}
	pkg := archives.packages["example.com/binding/nested"]
	if pkg.Name != "nested" || pkg.Module.Version != "v1.2.3" || pkg.Module.GoVersion != "1.25" || pkg.Dir != "example.com/binding@v1.2.3/nested" {
		t.Fatalf("package identity: %+v %+v", pkg, pkg.Module)
	}
	source, err := pkg.fsys().Open("bindings.go")
	if err != nil {
		t.Fatal(err)
	}
	source.Close()
	goMod, err := archives.goMod(pkg.Module)
	if err != nil || !strings.HasPrefix(string(goMod), "module example.com/binding") {
		t.Fatalf("go.mod: %q %v", goMod, err)
	}
	if _, err := archives.moduleArchive(context.Background(), "example.com/binding", "v1.2.4"); err == nil || !strings.Contains(err.Error(), "v1.2.4 is required") {
		t.Fatalf("expected a version mismatch, got %v", err)
	}
	if _, err := archives.ResolveGoPackages(context.Background(), []string{"example.com/missing"}); err == nil || !strings.Contains(err.Error(), "not a generated binding package") {
		t.Fatalf("expected an unknown package to fail, got %v", err)
	}
}

func TestNewModuleArchivesRejectsMalformedArchives(t *testing.T) {
	const prefix = "example.com/binding@v1.0.0/"
	valid := makeZip(t, zipEntry{prefix + "go.mod", "module example.com/binding\n"}, zipEntry{prefix + "bindings.go", "package binding\n"})
	for name, test := range map[string]struct {
		archives [][]byte
		want     string
	}{
		"not a zip":         {[][]byte{[]byte("plain text")}, "not a valid zip"},
		"empty":             {[][]byte{makeZip(t)}, "empty"},
		"supplied twice":    {[][]byte{valid, valid}, "more than once"},
		"no go.mod":         {[][]byte{makeZip(t, zipEntry{prefix + "bindings.go", "package binding\n"})}, "go.mod"},
		"other module":      {[][]byte{makeZip(t, zipEntry{prefix + "go.mod", "module example.com/other\n"})}, "does not declare module"},
		"invalid zip":       {[][]byte{makeZip(t, zipEntry{prefix + "go.mod", "module example.com/binding\n"}, zipEntry{prefix + "sub/go.mod", "module x\n"})}, "not in module root"},
		"mixed packages":    {[][]byte{makeZip(t, zipEntry{prefix + "go.mod", "module example.com/binding\n"}, zipEntry{prefix + bindingsFile, ""}, zipEntry{prefix + "a.go", "package a\n"}, zipEntry{prefix + "b.go", "package b\n"})}, "mixes packages"},
		"bindings, no code": {[][]byte{makeZip(t, zipEntry{prefix + "go.mod", "module example.com/binding\n"}, zipEntry{prefix + bindingsFile, ""})}, "no Go source"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewModuleArchives(test.archives); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected an error containing %q, got %v", test.want, err)
			}
		})
	}
}

func TestPublishedModuleZipDigestFromMemory(t *testing.T) {
	const prefix = "example.com/binding@v1.0.0/"
	version := module.Version{Path: "example.com/binding", Version: "v1.0.0"}
	published := makeZip(t, zipEntry{prefix + "a.go", "package a\n"}, zipEntry{prefix + "go.mod", "module example.com/binding\n"})
	sum := sha256.Sum256(published)
	// The same files, stored in another order and without compression.
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, entry := range []zipEntry{{prefix + "go.mod", "module example.com/binding\n"}, {prefix + "a.go", "package a\n"}} {
		stream, err := writer.CreateHeader(&zip.FileHeader{Name: entry.name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		stream.Write([]byte(entry.body))
	}
	writer.Close()
	digest, err := publishedModuleZipSHA256(moduleArchive{data: buffer.Bytes()}, version)
	if err != nil {
		t.Fatal(err)
	}
	if digest != hex.EncodeToString(sum[:]) {
		t.Fatalf("a re-encoded archive must reproduce the published digest")
	}
	tampered := makeZip(t, zipEntry{prefix + "a.go", "package a\n"}, zipEntry{prefix + "b/../c.go", "package a\n"}, zipEntry{prefix + "go.mod", "module example.com/binding\n"})
	if _, err := publishedModuleZipSHA256(moduleArchive{data: tampered}, version); err == nil {
		t.Fatal("an invalid in-memory archive must fail its module zip check")
	}
}
