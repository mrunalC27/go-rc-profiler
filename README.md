# Go Runtime Conditions Profiler

`go-rc-profiler` reads a Go project's source and generates a validated Runtime
Conditions Profile. It recognizes declarations made through generated Go
extension binding packages. It analyzes source and package resources without
running the project or its dependencies.

Runtime Conditions is seeking adoption by an established parent project. The
repositories in this organization support implementation, review, and demos;
they are not intended to present Runtime Conditions as a standalone foundation
or competing project. Start at https://runtimeconditions.github.io/.

## What you need

- A Go project with a `go.mod` and a working Go toolchain.
- An installed `go-rc-profiler` executable built with the approved, versioned
  core profile schema. Download the archive for your platform from
  [GitHub Releases](https://github.com/runtimeconditions/go-rc-profiler/releases).
- A published generated Go binding module available through your normal Go
  package management configuration, such as `runtimeconditions.io/x/rc/common`
  or `runtimeconditions.io/x/rc/env`.

The developer does not need an `extensions`, `spec`, or profiler source
checkout. The Go module download supplies each binding package. Its generated
declarations and four resources live together in the resolved package
directory: `runtimeconditions.bindings.yaml`,
`runtimeconditions.binding-model.yaml`, `runtimeconditions.extension.yaml`, and
`runtimeconditions.binding-release.yaml`.

## Install the executable

Release builds support Linux and macOS on `amd64` and `arm64`, and Windows on
`amd64`. Download the matching archive and `checksums.txt` from the same release,
verify the archive's SHA-256, and extract it. On Linux and macOS, place
`go-rc-profiler` in a directory on `PATH`. On Windows, place `go-rc-profiler.exe`
in a directory on `PATH`. Run `go-rc-profiler --version` to check the release
version and source commit. Go must also be installed for workload analysis.

The [release workflow](.github/workflows/release.yaml) runs on `vMAJOR.MINOR.PATCH`
tags, including prereleases. It runs the test workflow, builds and checks each
executable on its native platform and the WebAssembly module, and publishes
archives plus `checksums.txt` only after all jobs pass. The core schema is downloaded from the pinned `spec`
release `v0.4.0`, checked against the digest in
[the build script](scripts/build-with-core-schema.sh), and embedded in each
binary. A manual workflow run builds artifacts without publishing a release.

## Use as a library

Package `cli` exposes the command line as `cli.Run(ctx, args, stdout, stderr)`, and `cli.Exit` turns its
error into an exit code. The `go` toolchain must be on `PATH`. The core schema is never committed, so a
program that imports `cli` must pass the same link-time flag as the release build:

```sh
go build -ldflags "-X github.com/runtimeconditions/go-rc-profiler/extensioncheck.installedCoreSchemaBase64=$(base64 < schema.yaml | tr -d '\r\n')"
```

cli.Exit starts its messages with the same command name. `--version --json` prints the name, version and supported core schemas for callers such as `rc`.

## Generate a profile

Set `PROJECT_DIR` to the absolute path of the Go project you want to profile.
Install the published binding modules needed by your project:

```sh
PROJECT_DIR="$HOME/work/my-service"
go -C "$PROJECT_DIR" get runtimeconditions.io/x/rc/common@v0.1.0 runtimeconditions.io/x/rc/env@v0.1.0
```

Import the binding packages in the project's Go source and use their generated
declaration APIs. For example:

```go
package main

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
```

Use the real declarations and types supplied by your binding package. The
profiler must be able to determine the declaration's values statically, for
example from literals, named constants, typed composite literals, and supported
optional pointer expressions. A declaration with a dynamic or ambiguous value
fails rather than producing a partial Condition.

Download dependencies with Go tooling, then run the installed profiler against
the absolute project directory:

```sh
go -C "$PROJECT_DIR" mod download
go-rc-profiler generate \
  --project "$PROJECT_DIR" \
  --name my-service \
  --workload-uri https://example.com/my-service \
  --workload-version 1.2.3 \
  --out "$PROJECT_DIR/runtimeconditions.profile.yaml"
```

The command writes the file only after the project type-checks, declarations
are resolved, packaged resources and the extension dependency closure pass
integrity checks, and the complete profile passes core and applicable extension
schemas. On failure it exits nonzero and does not replace the output file.
Omit `--out` to print YAML to stdout. `--name` and `--workload-uri` are required;
the profiler does not guess them. `--workload-version` is optional and is left out
of the profile when it isn't given. `--dir` still works as an alias for `--project`.

The Go import path identifies the **binding package**. Current bindings identify
extensions by their complete definition URI. A profile `extensions` entry is the
extension id without its trailing `/<version>/runtimeconditions.extension.yaml`,
followed by `:<version>` (the version comes from the binding model):

```yaml
extensions:
  - https://runtimeconditions.io/extensions/rc/common-integrations:v1alpha1
  - https://runtimeconditions.io/extensions/rc/env-configuration:v1alpha1
```

An id that is not an https URL ending that way is written whole, and an extension
with no version is written as its bare id. When it validates a profile, the profiler
expands a short entry back to the definition's full id and version. A dependency, or
a profile entry, that names an extension by its id alone resolves to the one definition
with that id, whatever `metadata.version` it carries. An id shared by several versions
is ambiguous and is rejected until a version is given, and an explicit version must
match exactly.

`metadata.id` is required and `metadata.version` is an optional annotation. The profiler
checks the full dependency closure, including validation-only dependencies,
using the installed binding resources. Profiles use core schema `0.4.0`.
The exact approved `0.2.0` core input recorded in the published `v0.1.0`
bindings is also supported; output is validated with core `0.4.0`, which accepts
complete definition URIs. Other core identities or digests must match the
installed schema. Profile consumers resolve the declared references through
their configured extension resolver.

Dependency archive checks accept the publisher's exact ZIP bytes or reproduce
its deterministic ZIP from Go's downloaded module files before comparing the
recorded SHA-256. This permits proxy ZIP metadata differences while retaining
the file inventory and content check. Go's module checksum verification also
runs before package inspection.

To inspect installed binding packages before generation, use their Go import
paths:

```sh
go-rc-profiler validate-extensions --project "$PROJECT_DIR"
go-rc-profiler validate-extension \
  --project "$PROJECT_DIR" \
  --package runtimeconditions.io/x/rc/common
```

`generate` already performs the checks needed for its output. These separate
commands are useful when diagnosing a package or dependency problem. Go module
resolution may contact the configured module proxy while downloading packages;
after the modules are installed, the profiler can run with dependency retrieval
disabled.

## Command name and errors

Usage and errors start with the command that was run: `go-rc-profiler: ...` by default.
A caller such as `rc` can set `RC_COMMAND_PREFIX` to the command the user typed, for example
`rc profile go`, and the messages then start with that instead. A usage error exits with status
2, any other failure with 1.

If the project directory is not inside a Go module, the error says so: `no Go module
found in <dir>; use --project to point at a directory with a go.mod`.

## Generate a profile in a browser

The [`wasm`](wasm/) folder compiles the profiler to WebAssembly, so a web page
can generate a validated profile where no Go toolchain is available, such as a
documentation site, a playground or a demo. The page supplies one Go source
file and the module ZIPs of the binding packages it uses, and the profile comes
back after the same checks `generate` makes. Each release publishes the module,
its runtime glue and a small JavaScript library as
`go-rc-profiler_<version>_js_wasm.tar.gz`, and each stable release's files are
served at `https://runtimeconditions.io/wasm/go/<tag>/` so any page can load
them. The
[WebAssembly README](wasm/README.md) covers the motivation, the build,
the JavaScript interface and how it behaves in a browser. To build it and open
the demo page at <http://127.0.0.1:8080/>:

```sh
curl -fLo /tmp/runtimeconditions.profile.schema.yaml \
  https://github.com/runtimeconditions/spec/releases/download/v0.4.0/runtimeconditions.profile.schema.yaml
wasm/testbed.sh demo /tmp/runtimeconditions.profile.schema.yaml
```
