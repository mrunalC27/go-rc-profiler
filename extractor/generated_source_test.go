package extractor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/runtimeconditions/go-rc-profiler/extensioncheck"
)

// This test runs the in-memory path, as the WebAssembly build uses it, on
// published module ZIPs of runtimeconditions.io/x/rc/common and
// runtimeconditions.io/x/rc/env. Set RC_GO_BINDING_ARCHIVES to a directory
// holding exactly those ZIPs, and link the release core schema.
func TestExtractGeneratedSourceFromModuleArchives(t *testing.T) {
	dir := os.Getenv("RC_GO_BINDING_ARCHIVES")
	if dir == "" {
		t.Skip("set RC_GO_BINDING_ARCHIVES to a directory of binding module ZIPs")
	}
	if _, err := extensioncheck.InstalledCoreSchema(); err != nil {
		t.Fatal("module archive tests require the release core schema linker flag")
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.zip"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no module ZIPs in %s: %v", dir, err)
	}
	var archives [][]byte
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		archives = append(archives, data)
	}
	source := `package main

import (
	"runtimeconditions.io/x/rc/common"
	"runtimeconditions.io/x/rc/env"
)

func init() {
	_ = common.Cache(
		common.KeyValue{Engine: &[]common.KeyValueEngine{common.KeyValueEngineRedis}[0]},
		env.KeyValueConfiguration{
			Env: env.KeyValueConfigurationEnv{
				{Name: "REDIS_URL", Property: env.KeyValueConfigurationEnvPropertyUrl},
			},
		},
	)
}

func main() {}
`
	opts := GeneratedOptions{Name: "my-service", WorkloadURI: "https://example.com/my-service", WorkloadVersion: "1.2.3"}
	profile, err := ExtractGeneratedSource(source, archives, opts)
	if err != nil {
		t.Fatal(err)
	}
	data, err := MarshalProfileYAML(profile)
	if err != nil {
		t.Fatal(err)
	}
	want := "conditions:\n    - configuration:\n        env:\n            - name: REDIS_URL\n              property: url\n      interface:\n        engine: redis\n        type: key_value\n      kind: cache\n"
	if !strings.HasSuffix(string(data), want) || !strings.Contains(string(data), "common-integrations:") || !strings.Contains(string(data), "env-configuration:") {
		t.Fatalf("unexpected profile:\n%s", data)
	}

	// Every binding package in the closure must be supplied.
	for index, path := range paths {
		if strings.Contains(filepath.Base(path), "common") {
			rest := append(append([][]byte(nil), archives[:index]...), archives[index+1:]...)
			if _, err := ExtractGeneratedSource(source, rest, opts); err == nil || !strings.Contains(err.Error(), "no supplied module archive contains it") {
				t.Fatalf("expected a missing dependency archive to fail, got %v", err)
			}
		}
	}
	// Only the supplied binding packages can be imported.
	withStrings := strings.Replace(source, "import (\n", "import (\n\t\"strings\"\n", 1)
	if _, err := ExtractGeneratedSource(withStrings, archives, opts); err == nil || !strings.Contains(err.Error(), `"strings" is not available`) {
		t.Fatalf("expected the standard library import to fail, got %v", err)
	}
}

func TestExtractGeneratedSourceRequiresIdentity(t *testing.T) {
	if _, err := ExtractGeneratedSource("package main\n", nil, GeneratedOptions{Name: "x"}); err == nil || !strings.Contains(err.Error(), "required") {
		t.Fatalf("expected missing identity to fail, got %v", err)
	}
}
