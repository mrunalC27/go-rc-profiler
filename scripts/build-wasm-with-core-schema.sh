#!/usr/bin/env bash
set -euo pipefail

# Builds the browser profiler (cmd/go-rc-profiler-wasm) with the same verified
# core profile schema as the CLI, and copies the Go runtime's wasm_exec.js
# beside it. A page loads wasm_exec.js, then runs the .wasm with `new Go()`.

if [[ $# -ne 2 || "$2" != /* ]]; then
  echo 'usage: build-wasm-with-core-schema.sh /absolute/path/to/core-schema.yaml /absolute/path/to/output-directory' >&2
  exit 2
fi

schema_file=$1
output_dir=$2
expected_source_sha256=96d430c7936fcf7334aa9613f63bb306592e07cf56fe4154af57933d2c1480e6
if command -v sha256sum >/dev/null 2>&1; then
  actual_source_sha256=$(sha256sum "$schema_file" | awk '{print $1}')
else
  actual_source_sha256=$(shasum -a 256 "$schema_file" | awk '{print $1}')
fi
if [[ "$actual_source_sha256" != "$expected_source_sha256" ]]; then
  echo "core profile schema source SHA-256 mismatch: $actual_source_sha256" >&2
  exit 1
fi

schema_base64=$(base64 < "$schema_file" | tr -d '\r\n')
build_version=${RC_PROFILER_VERSION:-dev}
build_commit=${RC_PROFILER_COMMIT:-unknown}
if [[ ! "$build_version" =~ ^[A-Za-z0-9.+-]+$ || ! "$build_commit" =~ ^[A-Za-z0-9]+$ ]]; then
  echo 'invalid profiler build version or commit' >&2
  exit 2
fi
script_dir=$(cd -- "$(dirname -- "$0")" && pwd)
cd "$script_dir/.."
linker_flags="-s -w -X github.com/runtimeconditions/go-rc-profiler/extensioncheck.installedCoreSchemaBase64=$schema_base64 -X github.com/runtimeconditions/go-rc-profiler/cli.version=$build_version -X github.com/runtimeconditions/go-rc-profiler/cli.commit=$build_commit"
mkdir -p "$output_dir"
GOOS=js GOARCH=wasm CGO_ENABLED=0 go build -trimpath -ldflags "$linker_flags" -o "$output_dir/go-rc-profiler.wasm" ./cmd/go-rc-profiler-wasm
goroot=$(go env GOROOT)
if [[ -f "$goroot/lib/wasm/wasm_exec.js" ]]; then
  cp "$goroot/lib/wasm/wasm_exec.js" "$output_dir/wasm_exec.js"
else
  cp "$goroot/misc/wasm/wasm_exec.js" "$output_dir/wasm_exec.js"
fi
