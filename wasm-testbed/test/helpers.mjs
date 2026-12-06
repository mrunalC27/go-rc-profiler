// Shared test fixtures: the built WebAssembly module, the example and the
// module proxy to use.

import { readFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import vm from "node:vm";

export const web = fileURLToPath(new URL("../web/", import.meta.url));
export const proxy = process.env.RC_GOPROXY || "https://proxy.golang.org";

const missingBuild =
  "web/dist/ has no WebAssembly build. Run scripts/wasm-testbed.sh build /absolute/path/to/runtimeconditions.profile.schema.yaml first.";

export async function readExample() {
  const example = JSON.parse(await readFile(`${web}examples/cache.json`, "utf8"));
  return {
    ...example,
    source: await readFile(`${web}examples/${example.source}`, "utf8"),
    profile: await readFile(`${web}examples/${example.profile}`, "utf8"),
  };
}

// loadInProcess runs the .wasm in this Node process, loading wasm_exec.js the
// way a <script> tag does. It returns the same generate() shape as
// createWorkerProfiler(), so generateProfile() works with either.
export async function loadInProcess() {
  let exec, wasm;
  try {
    exec = await readFile(`${web}dist/wasm_exec.js`, "utf8");
    wasm = await readFile(`${web}dist/go-rc-profiler.wasm`);
  } catch {
    throw new Error(missingBuild);
  }
  vm.runInThisContext(exec, { filename: "wasm_exec.js" });
  const go = new globalThis.Go();
  const { instance } = await WebAssembly.instantiate(wasm, go.importObject);
  go.run(instance);
  const api = globalThis.runtimeConditionsGoProfiler;
  if (!api) throw new Error("the WebAssembly module did not register runtimeConditionsGoProfiler");
  return {
    api,
    async generate(source, archives, options) {
      const started = performance.now();
      const result = api.generate(source, archives, options);
      return { ...result, ms: Math.round(performance.now() - started) };
    },
  };
}
