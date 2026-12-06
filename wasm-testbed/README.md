# WebAssembly test bed

This folder proves that go-rc-profiler works in a browser, and lets you show it
working. It has three parts that share one example:

- **A demo page** (`web/index.html`). Paste a Go file, and the page finds the
  binding modules it needs on the Go module proxy, downloads their ZIPs and
  runs the profiler in a Web Worker. It shows each step as it happens and the
  validated profile at the end.
- **A small JavaScript library** (`web/profiler.js` and `web/worker.js`). It
  does the work the `.wasm` leaves to the page: choosing module versions the
  way Go does, downloading the ZIPs and running the profiler off the main
  thread. The demo page uses it, the tests use it, and so can your page.
- **Tests for CI.** A Node suite runs the `.wasm` directly, and a browser suite
  drives the demo page in headless Chromium. Both compare the result with
  `web/examples/cache.profile.yaml`.

The example (`web/examples/cache.go`) declares a Redis cache configured by
`REDIS_URL`, using `runtimeconditions.io/x/rc/common@v0.4.1` and
`runtimeconditions.io/x/rc/env@v0.4.0`. The versions are pinned in
`web/examples/cache.json` so the expected profile never changes.

## Show the demo

You need Go 1.25, Node 20 or later, and the pinned core profile schema (the
same file the CLI release build uses):

```sh
curl -fLo /tmp/runtimeconditions.profile.schema.yaml \
  https://github.com/runtimeconditions/spec/releases/download/v0.4.0/runtimeconditions.profile.schema.yaml
scripts/wasm-testbed.sh demo /tmp/runtimeconditions.profile.schema.yaml
```

Open <http://127.0.0.1:8080/> and select **Generate profile**. Things worth
showing:

- Clear **Binding modules** to have the page work out the modules from the
  imports, at their latest versions.
- Add `"fmt"` to the imports to see the profiler reject anything that is not a
  supplied binding package.
- Change `v0.4.1` to `v0.4.0` in the module list: `env` still requires
  `common@v0.4.1`, so the page selects that version, as Go would.
- Add `?autorun` to the URL to generate as soon as the page loads, and
  `?proxy=https://your.proxy` to use another module proxy.

`web/` is a static site once `web/dist/` is built, so it can also be served by
GitHub Pages or any static host. The CI job uploads it as an artifact.

## Run the tests

```sh
scripts/wasm-testbed.sh test    /tmp/runtimeconditions.profile.schema.yaml   # Node suite
scripts/wasm-testbed.sh go-test /tmp/runtimeconditions.profile.schema.yaml   # Go in-memory path

cd wasm-testbed && npm ci && npx playwright install chromium && cd ..
scripts/wasm-testbed.sh browser /tmp/runtimeconditions.profile.schema.yaml   # demo page in Chromium
```

The browser suite saves a full-page screenshot to `test-results/demo.png`. Set
`RC_BROWSER_CHANNEL=chrome` to use an installed Google Chrome instead of
Playwright's Chromium, and `RC_GOPROXY` to use another module proxy. All
suites need network access to the proxy.

In CI, the `wasm` job in `.github/workflows/test.yaml` runs all three suites
and keeps the screenshot and the built demo as the `wasm-testbed` artifact.

What the tests check:

| Check | Node | Browser |
| --- | :-: | :-: |
| The example produces exactly the expected profile | ✓ | ✓ |
| The module list is resolved as Go's minimal version selection would | ✓ | ✓ |
| ZIPs are accepted as `Uint8Array` and as base64 | ✓ | |
| A missing binding module, a dependency at the wrong version and a damaged ZIP are rejected | ✓ | |
| Imports other than the binding packages, the standard library included, are rejected | ✓ | ✓ |
| Missing workload details and bad arguments return errors | ✓ | |
| Modules are found from the imports | ✓ | ✓ |
| The browser fetches the ZIPs from the proxy itself (CORS) | | ✓ |
| The profiler runs in a Web Worker, with no page errors | | ✓ |

## Use it in your page

Copy `web/dist/`, `web/worker.js` and `web/profiler.js`, then:

```js
import { createWorkerProfiler, generateProfile } from "./profiler.js";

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

The lower-level pieces (`detectModules`, `resolveModuleClosure`,
`fetchModuleZips`) are exported too. Serve the `.wasm` with
`Content-Type: application/wasm` so it compiles while it downloads, and with
compression: it is about 11 MB, or about 3 MB gzipped.

The `go.mod` in this folder only keeps it out of the profiler's Go module, so
`go build ./...` skips the example and `node_modules/`.
