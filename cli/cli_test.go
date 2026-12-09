package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"os"
	"path/filepath"
)

func run(args ...string) (string, string, error) {
	var stdout, stderr bytes.Buffer
	err := Run(context.Background(), args, &stdout, &stderr)
	return stdout.String(), stderr.String(), err
}

func TestVersionIsPlainOrJSON(t *testing.T) {
	out, _, err := run("--version")
	if err != nil || out != "go-rc-profiler dev (unknown)\n" {
		t.Fatalf("%q %v", out, err)
	}
	out, _, err = run("--version", "--json")
	if err != nil || out != `{"name":"go-rc-profiler","version":"dev","coreSchemas":["0.4.0"]}`+"\n" {
		t.Fatalf("%q %v", out, err)
	}
}

func TestBadFlagExitsTwoAfterReporting(t *testing.T) {
	_, stderr, err := run("generate", "-nope")
	var exit *ExitError
	if !errors.As(err, &exit) || exit.Code != 2 || !exit.Reported || !strings.Contains(stderr, "-nope") {
		t.Fatalf("%v %q", err, stderr)
	}
	var out bytes.Buffer
	if Exit(&out, err) != 2 || out.Len() != 0 {
		t.Fatalf("reported error printed again: %q", out.String())
	}
}

func TestHelpSucceeds(t *testing.T) {
	if _, stderr, err := run("generate", "-h"); err != nil || !strings.Contains(stderr, "-workload-version") {
		t.Fatalf("%v %q", err, stderr)
	}
}

func TestUnknownCommandExitsOne(t *testing.T) {
	_, _, err := run("bogus")
	var out bytes.Buffer
	if err == nil || Exit(&out, err) != 1 || !strings.Contains(out.String(), `unknown command "bogus"`) {
		t.Fatalf("%v %q", err, out.String())
	}
}

func TestValidateExtensionRequiresPackage(t *testing.T) {
	if _, _, err := run("validate-extension"); err == nil || !strings.Contains(err.Error(), "-package is required") {
		t.Fatal(err)
	}
}

func TestCommandNameFollowsPrefix(t *testing.T) {
	t.Setenv("RC_COMMAND_PREFIX", "")
	if commandName() != "go-rc-profiler" {
		t.Fatal(commandName())
	}
	t.Setenv("RC_COMMAND_PREFIX", "rc profile go")
	if commandName() != "rc profile go" {
		t.Fatal(commandName())
	}
}

func TestProjectAndDirAreTheSameFlag(t *testing.T) {
	for _, flagName := range []string{"--project", "--dir"} {
		_, _, err := run("validate-extensions", flagName, t.TempDir())
		var exit *ExitError
		if errors.As(err, &exit) && exit.Code == 2 {
			t.Fatalf("%s was not accepted: %v", flagName, err)
		}
	}
}

func TestUsageUsesTheCommandName(t *testing.T) {
	t.Setenv("RC_COMMAND_PREFIX", "rc profile go")
	_, stderr, err := run("generate", "-h")
	if err != nil || !strings.HasPrefix(stderr, "usage: rc profile go generate --project") {
		t.Fatalf("%v %q", err, stderr)
	}
}

func TestGenerateRequiresNameAndWorkloadURI(t *testing.T) {
	var exit *ExitError
	_, _, err := run("generate", "--project", t.TempDir())
	if !errors.As(err, &exit) || exit.Code != 2 || !strings.Contains(err.Error(), "--name is required") {
		t.Fatalf("%v", err)
	}
	_, _, err = run("generate", "--project", t.TempDir(), "--name", "x")
	if !errors.As(err, &exit) || exit.Code != 2 || !strings.Contains(err.Error(), "--workload-uri is required") {
		t.Fatalf("%v", err)
	}
}

func TestRequireGoModule(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := requireGoModule(sub); err == nil || !strings.Contains(err.Error(), "no Go module found in") {
		t.Fatalf("%v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := requireGoModule(sub); err != nil {
		t.Fatalf("a parent go.mod should count: %v", err)
	}
	if err := requireGoModule(filepath.Join(root, "missing")); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("%v", err)
	}
}