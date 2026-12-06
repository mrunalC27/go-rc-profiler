#!/usr/bin/env bash
set -euo pipefail

# Builds and exercises the WebAssembly profiler test bed in wasm-testbed/.
#
#   wasm-testbed.sh build   /abs/core-schema.yaml          build web/dist/
#   wasm-testbed.sh go-test /abs/core-schema.yaml          Go end-to-end test on real module ZIPs
#   wasm-testbed.sh test    /abs/core-schema.yaml          build, then the Node suite
#   wasm-testbed.sh browser /abs/core-schema.yaml          build, then the headless-browser suite
#   wasm-testbed.sh demo    /abs/core-schema.yaml [port]   build, then serve the demo page
#
# The core schema is the pinned runtimeconditions.profile.schema.yaml that
# build-with-core-schema.sh also requires. RC_GOPROXY overrides the module
# proxy (default https://proxy.golang.org). browser needs npm dependencies:
# run "npm ci && npx playwright install chromium" in wasm-testbed/ once.

usage() {
  echo 'usage: wasm-testbed.sh build|go-test|test|browser|demo /absolute/path/to/core-schema.yaml [port]' >&2
  exit 2
}
[[ $# -ge 2 && "$2" == /* ]] || usage
command=$1
schema_file=$2
repo=$(cd -- "$(dirname -- "$0")/.." && pwd)
testbed="$repo/wasm-testbed"
proxy=${RC_GOPROXY:-https://proxy.golang.org}

build() {
  bash "$repo/scripts/build-wasm-with-core-schema.sh" "$schema_file" "$testbed/web/dist"
  echo "built $testbed/web/dist/go-rc-profiler.wasm"
}

go_test() {
  local archives
  archives=$(mktemp -d)
  trap 'rm -rf "$archives"' RETURN
  # The example's pinned modules are the ZIPs the Go test reads.
  local modules
  modules=$(node -e 'for (const m of require(process.argv[1]).modules) console.log(m)' "$testbed/web/examples/cache.json")
  while read -r module; do
    curl --fail --silent --show-error --location \
      --output "$archives/$(basename "${module%@*}").zip" \
      "$proxy/${module%@*}/@v/${module#*@}.zip"
  done <<< "$modules"
  local schema_base64
  schema_base64=$(base64 < "$schema_file" | tr -d '\r\n')
  (cd "$repo" && RC_GO_BINDING_ARCHIVES="$archives" go test -count=1 -run 'ExtractGeneratedSource' \
    -ldflags "-X github.com/runtimeconditions/go-rc-profiler/extensioncheck.installedCoreSchemaBase64=$schema_base64" \
    ./extractor -v)
}

case "$command" in
  build) build ;;
  go-test) go_test ;;
  test) build && (cd "$testbed" && RC_GOPROXY="$proxy" node --test test/wasm.test.mjs) ;;
  browser) build && (cd "$testbed" && RC_GOPROXY="$proxy" node --test test/browser.test.mjs) ;;
  demo) build && exec node "$testbed/serve.mjs" "${3:-8080}" ;;
  *) usage ;;
esac
