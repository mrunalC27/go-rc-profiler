# go-rc-profiler in the browser

This folder compiles the Go profiler to WebAssembly, so a web page can turn a
Go source file into a validated Runtime Conditions profile without a Go
toolchain or a server. It holds everything about that build:

- `main.go`: the WebAssembly entry point, which exposes the profiler to
  JavaScript.
- `build.sh`: builds the module with the pinned core profile schema.
- `testbed.sh`: builds the module and runs the demo page or the tests.
- `web/`: the JavaScript side.
  - `profiler.js` and `worker.js`: a small JavaScript library that does the
    work the WebAssembly module leaves to the page.
  - `index.html`: a demo page built on that library.
  - `test/`: a Node suite and a headless-browser suite that CI runs.
  - `examples/`: the example all of them share, with its expected profile.

## Motivation

The `go-rc-profiler` command needs a Go project on disk and a working Go
toolchain. It calls `go list` and `go mod download` to find and fetch the
binding packages a workload imports, and then reads their resources from the
module cache. That suits a developer machine or a CI job, but not the places
where people first meet Runtime Conditions: a documentation site, a
playground, a review tool or a demo, where nobody has Go installed and nothing
should run on a server.

The WebAssembly build brings the profiler to those places without writing a
second profiler. It is the same Go code as the command: the same declaration
reader, the same package checks and the same core and extension schema
validation. So a profile made in a browser matches the profile the command
makes for the same source and modules, and it is rejected for the same
reasons.

What changes is where the inputs come from. A browser cannot run the Go
toolchain, so the page supplies what the toolchain would:

- **One Go source file**, as a string.
- **The module ZIP of every binding module** the source needs, exactly as a Go
  module proxy serves it at `<proxy>/<module>/@v/<version>.zip`.

Inside the module, those ZIPs take the place of the module cache. They are
read in memory, the binding packages in them are checked exactly as installed
packages are, and the source is type-checked against the packages' own Go
source.

## Release builds

Every tagged release on
[GitHub Releases](https://github.com/runtimeconditions/go-rc-profiler/releases)
includes `go-rc-profiler_<version>_js_wasm.tar.gz` beside the native
executables, with its SHA-256 in the same `checksums.txt`. It holds everything
a page needs, built from the release tag with the pinned core profile schema:

| File | Purpose |
| --- | --- |
| `go-rc-profiler.wasm` | The profiler module. Its `version` is the release tag. |
| `wasm_exec.js` | The Go runtime glue from the Go release that built the module. |
| `profiler.js`, `worker.js` | The JavaScript library described below. |
| `README.md` | This file. |

Before the archive is published, the release workflow runs the Node suite
against the exact files in it, and checks that the module reports the release
version.

Each stable release is also served from
[runtimeconditions.io/wasm](https://runtimeconditions.io/wasm/), which lists
every WebAssembly profiler. When a stable release is published, the release
workflow asks the site to rebuild (the `notify-site` job). The site checks the
archive against `checksums.txt` and serves its files at:

```text
https://runtimeconditions.io/wasm/go/<tag>/<file>    one release; never changes
https://runtimeconditions.io/wasm/go/latest/<file>   the newest stable release
```

Those files allow cross-origin requests, so a page on any site can import
`profiler.js` from there directly. Pin a release for anything you ship.
`latest` moves with every release.

To host a release yourself, download the archive and `checksums.txt` from the
same release, verify the archive's SHA-256, extract it, and serve the files
together from one folder. The release download URLs on GitHub cannot be loaded
by a page directly: GitHub does not send the cross-origin headers `fetch`
needs.

## Build

To build the module yourself, you need Go 1.25 and the pinned core profile schema. Node 20 or later is only
needed for the demo server and the tests.

### The core profile schema

The profiler validates every profile against the Runtime Conditions core
profile schema, `runtimeconditions.profile.schema.yaml`, from the `spec`
repository. The schema is not loaded at run time: the build checks the file
against a pinned SHA-256 and embeds it in the binary, exactly as the
command's release build does. Only the `v0.4.0` release file is accepted:

```sh
curl -fLo /tmp/runtimeconditions.profile.schema.yaml \
  https://github.com/runtimeconditions/spec/releases/download/v0.4.0/runtimeconditions.profile.schema.yaml
```

### Building the module

From the repository root:

```sh
bash wasm/build.sh /tmp/runtimeconditions.profile.schema.yaml "$PWD/out"
```

Both paths must be absolute. The script:

1. Checks the schema file's SHA-256 and stops if it differs from the pinned
   digest.
2. Embeds the schema, the profiler version and the source commit with linker
   flags. Set `RC_PROFILER_VERSION` and `RC_PROFILER_COMMIT` to record a
   release; they default to `dev` and `unknown`.
3. Builds `main.go` (the `./wasm` package) with `GOOS=js GOARCH=wasm`, stripped and
   with `-trimpath`, to `go-rc-profiler.wasm`.
4. Copies the Go runtime's `wasm_exec.js` beside it. Always serve the
   `wasm_exec.js` from the same Go version that built the `.wasm`; they are
   not interchangeable across Go releases.

The module is about 11 MB, or about 3 MB with gzip.

`wasm/testbed.sh build <schema>` runs the same build into `web/`, beside
`profiler.js`, where the demo page and the tests expect it. A release archive,
the hosted release folders and a build in `web/` all have the same flat
layout, so `profiler.js` always finds the module beside itself.

Go programs can use the same in-memory path without WebAssembly by calling
`extractor.ExtractGeneratedSource(source, archives, options)`.

## The JavaScript interface

There are two levels. The WebAssembly module exposes one function, which
needs every module ZIP handed to it. `profiler.js` wraps it with module
resolution, downloads and a Web Worker. Most pages want `profiler.js`.

### The WebAssembly module

Load `wasm_exec.js` (a classic script that defines the global `Go` class),
then start the module:

```js
const go = new Go();
const { instance } = await WebAssembly.instantiateStreaming(fetch("go-rc-profiler.wasm"), go.importObject);
go.run(instance); // do not await: it resolves only if the program exits
```

`go.run` registers the API before it returns control, so it is usable on the
next line:

```js
globalThis.runtimeConditionsGoProfiler = {
  version,   // string: the profiler version linked in at build time, "dev" by default
  generate,  // (source, extensions, options) => result
};
```

`generate(source, extensions, options)` takes:

| Argument | Type | Meaning |
| --- | --- | --- |
| `source` | string | One complete Go source file. It may import the binding packages in `extensions` and nothing else, not even the standard library. |
| `extensions` | array of `Uint8Array` or base64 strings | One module ZIP per binding module: every module the source imports and every binding module those depend on. Each module may appear once, at one version. |
| `options.name` | string, required | The profile's `metadata.name`. |
| `options.workloadUri` | string, required | The profile's `workload.uri`. |
| `options.workloadVersion` | string, default `"dev"` | The profile's `workload.version`. |

It returns synchronously, and never throws:

- On success, `{ profile, profileJSON }`. `profile` is the profile as YAML and
  `profileJSON` is the same document as JSON.
- On failure, `{ error }`, a message saying what failed. A Go panic is caught
  and returned the same way.

There is never a partial profile: one is returned only after every check
passes. Some errors you can expect:

| Cause | Message contains |
| --- | --- |
| A binding module in the closure was not supplied | `binding package … is required but no supplied module archive contains it` |
| A dependency was supplied at another version than its dependent tested | `testedVersion v0.4.1 differs from resolved module version v0.4.0` |
| The source imports something that was not supplied | `package "fmt" is not available: only the supplied binding packages can be imported (…)` |
| The source has a syntax or type error | `type-check failed: workload.go:…` |
| A module ZIP is damaged or not a valid module ZIP | `module archive 0: …` |
| The same module is supplied twice | `module … is supplied more than once` |
| `name` or `workloadUri` is missing | `profile name, workload URI and workload version are required` |
| The arguments have the wrong types | `generate(source, extensions, options) needs …` |

### profiler.js

`profiler.js` is an ES module with no dependencies. Everything that touches
the network takes `proxy` (default `https://proxy.golang.org`) and `fetch`
(default the global `fetch`), so it runs in browsers, in Node and in tests.

#### `createWorkerProfiler({ workerURL, wasmURL, execURL })`

Starts the module in a Web Worker. By default it uses the `worker.js`,
`go-rc-profiler.wasm` and `wasm_exec.js` beside `profiler.js`, wherever
`profiler.js` was loaded from. URLs you pass are resolved against the page.

Browsers only start a worker from the page's own origin. When `worker.js` is
on another origin, such as runtimeconditions.io, `createWorkerProfiler` starts
it through a one-line `blob:` worker that loads it with `importScripts`, which
may cross origins. A page whose Content-Security-Policy forbids `blob:` workers
(`worker-src`) has to host the files itself.

It returns:

| Member | Meaning |
| --- | --- |
| `ready` | A promise of `{ version }` once the module is running. It rejects if the worker cannot load the module. |
| `generate(source, archives, options)` | The module's `generate`, run in the worker. Returns a promise of its result plus `ms`, the time the call took. `archives` are `Uint8Array`s; they are copied before being sent, so the caller's arrays stay usable. |
| `terminate()` | Stops the worker and frees its memory. |

#### `generateProfile({ source, modules, options, profiler, proxy, fetch, onProgress })`

The whole flow in one call:

1. Takes `modules` (`"path@version"` strings or `{ path, version }`), or,
   when it is empty, finds them from the source's imports with
   `detectModules`.
2. Resolves their dependency closure with `resolveModuleClosure`.
3. Downloads the ZIPs with `fetchModuleZips`.
4. Calls `profiler.generate`. `profiler` is anything with that method:
   `createWorkerProfiler()` in a page, or the module called directly.

It resolves to the profiler's result plus `modules`, the closure that was
supplied. A failure in the profiler comes back as `result.error`, while a
network failure (an unknown module, an unreachable proxy) rejects the promise.
`onProgress` is called as each stage finishes:

| Event | Details |
| --- | --- |
| `{ step: "detected", modules }` | Only when modules were found from the imports. |
| `{ step: "resolved", modules }` | The full closure, as `{ path, version }`. |
| `{ step: "downloaded", modules }` | The same, with `bytes` for each ZIP. |
| `{ step: "generated", ms, error }` | The profiler has returned. |

#### Lower-level helpers

| Function | Returns |
| --- | --- |
| `detectModules(source, { proxy, fetch })` | The module providing each import, at its `@latest` version. It asks the proxy for the import path and then each parent path until one is a module. Standard library imports are skipped, which leaves the profiler to reject them. |
| `resolveModuleClosure(roots, { proxy, fetch })` | Go's minimal version selection: it reads the `go.mod` of every reachable module version and keeps the highest version required of each module, sorted by path. Starting from `env@v0.4.0` alone gives `common@v0.4.1` and `env@v0.4.0`. |
| `fetchModuleZips(modules, { proxy, fetch })` | `{ path, version, data }` for each module, with `data` the ZIP as the proxy served it. |
| `importsOf(source)` | The import paths a file declares. |
| `parseGoModRequires(text)` | The `require` directives of a `go.mod`, as `{ path, version }`. |
| `compareSemver(a, b)` | Orders Go module versions by semantic version precedence. |
| `parseModule(value)`, `escapeModulePath(path)` | Parses `"path@version"`, and case-encodes a path for proxy URLs. |

### The worker protocol

To run the module in a worker of your own, `worker.js` speaks this protocol.
It is a classic worker, because it loads `wasm_exec.js` with `importScripts`.

| Direction | Message |
| --- | --- |
| To the worker | `{ id, type: "init", wasmURL, execURL }` |
| From the worker | `{ id, type: "ready", version }` |
| To the worker | `{ id, type: "generate", source, archives, options }` |
| From the worker | `{ id, type: "result", result, ms }`, where `result` is `{ profile, profileJSON }` or `{ error }` |
| From the worker | `{ id, type: "error", message }` if a message could not be handled at all |

## What happens in the browser

**Loading.** The worker downloads and compiles the module and starts the Go
runtime. `instantiateStreaming` compiles while the file downloads when the
server sends `Content-Type: application/wasm`. Otherwise the worker falls back
to downloading the whole file first. When `ready` resolves, the profiler is
idle and waiting for calls.

**Network.** The module makes no network requests and writes nothing: no
cookies, no storage, no files. All traffic comes from `profiler.js`, and
only to the module proxy:

- `<module>/@latest` for each import, only when modules are found from the
  imports
- `<module>/@v/<version>.mod` for each module version in the closure
- `<module>/@v/<version>.zip` for each selected module

`proxy.golang.org` allows cross-origin requests, so a page on any origin can
call it directly. A private proxy must send `Access-Control-Allow-Origin` for
the page's origin.

**Running.** `generate` is synchronous inside the worker, so the page stays
responsive while it runs. Calls to one worker run one at a time, in order. The
example profile takes about half a second to a second. The worker keeps its memory until
`terminate()`.

**Checks.** Before a profile is returned, every binding package passes the
same checks as an installed package: resource, identity, release, dependency
lock, closure, and core and extension schema. Each dependency ZIP must match
the module ZIP SHA-256 its dependent recorded, and must be at the version that
dependent tested. The profile itself is validated against the embedded core
schema.

**Limits.**

- The browser cannot run `go mod verify`: there is no `go.sum` and no checksum
  database to check against. The ZIPs of the modules the source imports
  directly are trusted as supplied, so fetch them from a proxy you trust. Their
  dependencies are verified by hash.
- The source is one file, and it can import only the supplied binding
  packages. That suits a file that declares a workload's conditions, but not a
  whole program.
- The module needs a browser with WebAssembly and Web Workers. It is tested in
  headless Chromium.

## Run it and interact with it

### The demo page

Build the module and serve `web/` with one command, from the repository root:

```sh
wasm/testbed.sh demo /tmp/runtimeconditions.profile.schema.yaml   # optional third argument: port
```

Open <http://127.0.0.1:8080/>. The page loads the example and shows the
profiler version when the module is ready. Select **Generate profile**, and
four steps fill in as they run:

1. **Choose modules**: the modules listed, or the ones found from the imports.
2. **Resolve dependencies**: the full closure, at the versions Go would pick.
3. **Download ZIPs**: the total downloaded from the proxy.
4. **Check and generate**: the time the profiler took.

The profile then appears with **Copy YAML** and **Download** buttons, and the
table below it lists every module supplied, with its size. If anything fails,
the step that failed turns red and the profiler's message appears above the
profile.

Things worth trying:

- Clear **Binding modules**, or select **Use latest versions**, to find the
  modules from the imports at their latest versions.
- Change `common@v0.4.1` to `common@v0.4.0`. `env` still requires
  `common@v0.4.1`, so step 2 selects that version, as Go would.
- Add `"fmt"` to the imports to see the profiler reject anything that is not a
  supplied binding package.
- Change the profile name, workload URI and version, or the module proxy,
  under **Workload and proxy**.
- Add `?autorun` to the URL to generate as soon as the page loads, and
  `?proxy=https://your.proxy` to start with another proxy.

`web/serve.mjs` is a small static server with no dependencies. It sends
`.wasm` as `application/wasm` and allows cross-origin requests, as GitHub
Pages does. Once the module is built, the demo is a static site:
`index.html`, `profiler.js`, `worker.js`, `go-rc-profiler.wasm`,
`wasm_exec.js` and `examples/`. Any static host can serve those files: add
compression for the `.wasm`. The CI job uploads them as the `wasm-demo`
artifact.

### Using it in your own page

Import `profiler.js` from a release on runtimeconditions.io, or from your own
copy of a [release](#release-builds). Then, from a module script:

```js
// Pin a release folder, such as /wasm/go/v1.2.3/, for anything you ship.
import { createWorkerProfiler, generateProfile } from "https://runtimeconditions.io/wasm/go/latest/profiler.js";

const profiler = createWorkerProfiler();
const result = await generateProfile({
  source, // one Go file
  modules: ["runtimeconditions.io/x/rc/env@v0.4.0"], // or [] to follow the imports
  options: { name: "my-service", workloadUri: "https://example.com/my-service", workloadVersion: "1.2.3" },
  profiler,
});
if (result.error) throw new Error(result.error);
console.log(result.profile); // YAML; result.profileJSON is the same document as JSON
```

### The tests

All three suites use the example in `web/examples/`: `cache.go` declares a
Redis cache configured by `REDIS_URL`, with
`runtimeconditions.io/x/rc/common@v0.4.1` and
`runtimeconditions.io/x/rc/env@v0.4.0` pinned in `cache.json`. Each suite
compares its result with `cache.profile.yaml`.

```sh
wasm/testbed.sh test    /tmp/runtimeconditions.profile.schema.yaml   # the .wasm in Node
wasm/testbed.sh go-test /tmp/runtimeconditions.profile.schema.yaml   # the Go in-memory path

(cd wasm/web && npm ci && npx playwright install chromium)          # once
wasm/testbed.sh browser /tmp/runtimeconditions.profile.schema.yaml   # the demo page in Chromium
```

The browser suite saves a full-page screenshot of the finished demo to
`web/test-results/demo.png`. Set `RC_BROWSER_CHANNEL=chrome` to use an installed
Google Chrome instead of Playwright's Chromium, and `RC_GOPROXY` to use
another module proxy. All suites need network access to the proxy.

| Check | Node | Browser |
| --- | :-: | :-: |
| The example produces exactly the expected profile | ✓ | ✓ |
| The module closure is resolved as Go's minimal version selection would | ✓ | ✓ |
| ZIPs are accepted as `Uint8Array` and as base64 | ✓ | |
| A missing binding module, a dependency at the wrong version and a damaged ZIP are rejected | ✓ | |
| Imports other than the binding packages, the standard library included, are rejected | ✓ | ✓ |
| Missing workload details and bad arguments return errors | ✓ | |
| Modules are found from the imports | ✓ | ✓ |
| The browser fetches the ZIPs from the proxy itself (CORS) | | ✓ |
| The profiler runs in a Web Worker, with no page errors | | ✓ |
| A page on another origin imports the library and runs the module, as from runtimeconditions.io | | ✓ |

In CI, the `wasm` job in [`.github/workflows/test.yaml`](../.github/workflows/test.yaml)
downloads the pinned schema, builds the module, and runs all three suites. It
keeps the screenshot and the built demo as the `wasm-demo` artifact.

### Files

| Path | Purpose |
| --- | --- |
| `main.go` | The WebAssembly entry point. It is part of the profiler's Go module. |
| `build.sh` | Builds the module with the pinned core profile schema. |
| `testbed.sh` | Builds the module, then serves the demo or runs a test suite. |
| `web/index.html` | The demo page. |
| `web/profiler.js` | The JavaScript library. |
| `web/worker.js` | The Web Worker that runs the module. |
| `web/examples/` | The example source, its pinned modules and its expected profile. |
| `web/go-rc-profiler.wasm`, `web/wasm_exec.js` | The built module and its runtime glue; not committed. |
| `web/serve.mjs` | The static server for the demo and the browser suite. |
| `web/test/` | The Node and browser suites. |
| `web/package.json` | The test dependency (Playwright) and npm scripts. |
| `web/go.mod` | Keeps `web/` out of the profiler's Go module, so `go build ./...` skips the example and `node_modules/`. |
