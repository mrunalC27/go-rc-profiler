package gosource

import (
	"go/token"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

func bindingSources() map[string]fs.FS {
	return map[string]fs.FS{
		"example.com/binding": fstest.MapFS{
			"bindings.go":      {Data: []byte("package binding\n\ntype Region string\n\nconst RegionEU Region = \"eu\"\n\nfunc Service(Region) struct{} { return struct{}{} }\n")},
			"bindings_test.go": {Data: []byte("package binding\n\nthis does not parse\n")},
		},
	}
}

func TestLoadSourceTypeChecksAgainstSuppliedPackages(t *testing.T) {
	fset := token.NewFileSet()
	source := "package main\n\nimport b \"example.com/binding\"\n\nvar _ = b.Service(b.RegionEU)\n"
	files, semantic, err := LoadSource(fset, "workload.go", source, NewSourceImporter(fset, bindingSources()))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Path != "workload.go" {
		t.Fatalf("files: %+v", files)
	}
	region := selector(t, files, "RegionEU")
	if value, ok := semantic.ConstantValue(region); !ok || value.ExactString() != `"eu"` {
		t.Fatalf("expected the binding constant, got %v %v", value, ok)
	}
	if object := semantic.ObjectForExpr(selector(t, files, "Service")); object == nil || object.Pkg().Path() != "example.com/binding" {
		t.Fatalf("expected the binding function, got %v", object)
	}
}

func TestLoadSourceFailsOnUnavailableImportsAndTypeErrors(t *testing.T) {
	for name, test := range map[string]struct{ source, want string }{
		"standard library": {"package main\n\nimport \"strings\"\n\nvar _ = strings.ToUpper(\"x\")\n", `"strings" is not available`},
		"type error":       {"package main\n\nimport b \"example.com/binding\"\n\nvar _ = b.Service(1)\n", "type-check failed"},
		"syntax error":     {"var x = 1\n", "parse workload.go"},
	} {
		t.Run(name, func(t *testing.T) {
			fset := token.NewFileSet()
			_, _, err := LoadSource(fset, "workload.go", test.source, NewSourceImporter(fset, bindingSources()))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected %q, got %v", test.want, err)
			}
		})
	}
}
