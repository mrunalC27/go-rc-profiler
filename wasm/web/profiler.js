// Browser and Node helpers for the go-rc-profiler WebAssembly build.
//
// The WebAssembly module does no module resolution and no network access: it
// is handed one Go source file and the module ZIP of every binding module in
// the closure. This file does that part against a Go module proxy:
//
//   detectModules(source)        import paths -> modules at their @latest version
//   resolveModuleClosure(roots)  minimal version selection over go.mod requires
//   fetchModuleZips(modules)     the exact ZIPs the proxy serves
//   createWorkerProfiler(urls)   runs the .wasm in a Web Worker
//   generateProfile(...)         all of the above in one call
//
// Every network call takes an injectable fetch, so the same code runs in a
// browser, in Node (fetch is global since Node 18) and in tests.

export const DEFAULT_PROXY = "https://proxy.golang.org";

// Module paths and versions are case-encoded on the proxy: each upper-case
// letter becomes "!" followed by its lower-case form.
export function escapeModulePath(value) {
  return value.replace(/[A-Z]/g, (letter) => "!" + letter.toLowerCase());
}

function proxyURL(proxy, path, suffix) {
  return `${proxy.replace(/\/+$/, "")}/${escapeModulePath(path)}/@v/${suffix}`;
}

async function get(url, fetchImpl, kind) {
  const response = await fetchImpl(url);
  if (!response.ok) {
    throw new Error(`${kind} ${url}: HTTP ${response.status}`);
  }
  return response;
}

// parseModule accepts "path@version" or {path, version}.
export function parseModule(value) {
  if (typeof value !== "string") {
    if (!value?.path || !value?.version) throw new Error(`not a module version: ${JSON.stringify(value)}`);
    return { path: value.path, version: value.version };
  }
  const at = value.lastIndexOf("@");
  if (at <= 0 || at === value.length - 1) throw new Error(`expected <module>@<version>, got ${JSON.stringify(value)}`);
  return { path: value.slice(0, at).trim(), version: value.slice(at + 1).trim() };
}

const SEMVER = /^v(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$/;

// compareSemver orders Go module versions by semantic version precedence.
export function compareSemver(a, b) {
  const x = SEMVER.exec(a);
  const y = SEMVER.exec(b);
  if (!x || !y) throw new Error(`not a semantic version: ${!x ? a : b}`);
  for (let i = 1; i <= 3; i++) {
    const diff = Number(x[i]) - Number(y[i]);
    if (diff !== 0) return Math.sign(diff);
  }
  if (x[4] === y[4]) return 0;
  if (x[4] === undefined) return 1;
  if (y[4] === undefined) return -1;
  const p = x[4].split(".");
  const q = y[4].split(".");
  for (let i = 0; i < Math.max(p.length, q.length); i++) {
    if (p[i] === undefined) return -1;
    if (q[i] === undefined) return 1;
    const pn = /^\d+$/.test(p[i]);
    const qn = /^\d+$/.test(q[i]);
    if (pn && qn && Number(p[i]) !== Number(q[i])) return Math.sign(Number(p[i]) - Number(q[i]));
    if (pn !== qn) return pn ? -1 : 1;
    if (p[i] !== q[i]) return p[i] < q[i] ? -1 : 1;
  }
  return 0;
}

// parseGoModRequires returns the require directives of a go.mod file, in
// both the single-line and the block form.
export function parseGoModRequires(text) {
  const requires = [];
  let inBlock = false;
  for (const raw of text.split("\n")) {
    const line = raw.replace(/\/\/.*$/, "").trim();
    if (!line) continue;
    if (inBlock) {
      if (line === ")") inBlock = false;
      else requires.push(requireLine(line));
      continue;
    }
    if (/^require\s*\($/.test(line)) inBlock = true;
    else if (/^require\s+/.test(line)) requires.push(requireLine(line.replace(/^require\s+/, "")));
  }
  return requires;
}

function requireLine(line) {
  const [path, version] = line.replace(/"/g, "").split(/\s+/);
  if (!path || !version) throw new Error(`malformed go.mod require: ${line}`);
  return { path, version };
}

// importsOf lists the import paths a Go file declares. It is a light scan for
// choosing modules to download; the profiler parses the file properly.
export function importsOf(source) {
  const code = source.replace(/\/\*[\s\S]*?\*\//g, "").replace(/\/\/[^\n]*/g, "");
  const paths = new Set();
  for (const block of code.matchAll(/\bimport\s*\(([\s\S]*?)\)/g)) {
    for (const match of block[1].matchAll(/"([^"]+)"/g)) paths.add(match[1]);
  }
  for (const match of code.matchAll(/\bimport\s+(?:[\w.]+\s+)?"([^"]+)"/g)) paths.add(match[1]);
  return [...paths].sort();
}

// detectModules finds the module providing each non-standard-library import
// by asking the proxy for @latest of the import path and then of each parent
// path. Standard library imports are left out: the profiler rejects them with
// a clear error of its own.
export async function detectModules(source, { proxy = DEFAULT_PROXY, fetch: fetchImpl = globalThis.fetch } = {}) {
  const found = new Map();
  for (const importPath of importsOf(source)) {
    if (!importPath.split("/")[0].includes(".")) continue;
    if ([...found.keys()].some((path) => importPath === path || importPath.startsWith(path + "/"))) continue;
    let candidate = importPath;
    for (;;) {
      const response = await fetchImpl(`${proxy.replace(/\/+$/, "")}/${escapeModulePath(candidate)}/@latest`);
      if (response.ok) {
        found.set(candidate, (await response.json()).Version);
        break;
      }
      if (response.status !== 404 && response.status !== 410) {
        throw new Error(`${candidate}/@latest: HTTP ${response.status}`);
      }
      const slash = candidate.lastIndexOf("/");
      if (slash < 0) throw new Error(`no module on ${proxy} provides ${importPath}`);
      candidate = candidate.slice(0, slash);
    }
  }
  return [...found].map(([path, version]) => ({ path, version })).sort((a, b) => a.path.localeCompare(b.path));
}

// resolveModuleClosure applies Go's minimal version selection: it reads the
// go.mod of every reachable module version and selects, for each module path,
// the highest version anything requires. The result is the set of module ZIPs
// the profiler needs.
export async function resolveModuleClosure(roots, { proxy = DEFAULT_PROXY, fetch: fetchImpl = globalThis.fetch } = {}) {
  const selected = new Map();
  const visited = new Set();
  let level = roots.map(parseModule);
  while (level.length > 0) {
    const next = [];
    const fresh = [];
    for (const mod of level) {
      const current = selected.get(mod.path);
      if (current === undefined || compareSemver(mod.version, current) > 0) selected.set(mod.path, mod.version);
      const key = `${mod.path}@${mod.version}`;
      if (!visited.has(key)) {
        visited.add(key);
        fresh.push(mod);
      }
    }
    const goMods = await Promise.all(
      fresh.map(async (mod) => (await get(proxyURL(proxy, mod.path, `${escapeModulePath(mod.version)}.mod`), fetchImpl, "go.mod")).text()),
    );
    for (const goMod of goMods) next.push(...parseGoModRequires(goMod));
    level = next;
  }
  return [...selected].map(([path, version]) => ({ path, version })).sort((a, b) => a.path.localeCompare(b.path));
}

// fetchModuleZips downloads each module ZIP exactly as the proxy serves it.
export async function fetchModuleZips(modules, { proxy = DEFAULT_PROXY, fetch: fetchImpl = globalThis.fetch } = {}) {
  return Promise.all(
    modules.map(parseModule).map(async (mod) => {
      const response = await get(proxyURL(proxy, mod.path, `${escapeModulePath(mod.version)}.zip`), fetchImpl, "module zip");
      return { ...mod, data: new Uint8Array(await response.arrayBuffer()) };
    }),
  );
}

// startWorker starts the classic worker at url. Browsers only start a worker
// from the page's own origin, so a worker hosted elsewhere (such as
// https://runtimeconditions.io/wasm/) is started through a one-line
// same-origin bootstrap that loads it with importScripts, which may cross
// origins. A page whose Content-Security-Policy blocks blob: workers must host
// the files itself.
function startWorker(url) {
  if (!globalThis.location || url.origin === globalThis.location.origin) return new Worker(url);
  const bootstrap = new Blob([`importScripts(${JSON.stringify(url.href)});`], { type: "text/javascript" });
  const bootstrapURL = URL.createObjectURL(bootstrap);
  try {
    return new Worker(bootstrapURL);
  } finally {
    URL.revokeObjectURL(bootstrapURL);
  }
}

// createWorkerProfiler loads the .wasm in a Web Worker, so a long profile run
// never blocks the page. By default worker.js, go-rc-profiler.wasm and
// wasm_exec.js are the files beside this profiler.js, wherever it is served
// from; relative URLs given here are resolved against the page.
export function createWorkerProfiler({ workerURL, wasmURL, execURL } = {}) {
  const page = globalThis.location?.href;
  const resolve = (given, file) => (given === undefined ? new URL(file, import.meta.url) : new URL(given, page));
  const worker = startWorker(resolve(workerURL, "./worker.js"));
  const pending = new Map();
  let nextID = 0;
  const call = (message, transfer = []) =>
    new Promise((resolve, reject) => {
      const id = nextID++;
      pending.set(id, { resolve, reject });
      worker.postMessage({ ...message, id }, transfer);
    });
  worker.onmessage = ({ data }) => {
    const waiter = pending.get(data.id);
    if (!waiter) return;
    pending.delete(data.id);
    if (data.type === "error") waiter.reject(new Error(data.message));
    else waiter.resolve(data);
  };
  worker.onerror = (event) => {
    for (const waiter of pending.values()) waiter.reject(new Error(event.message || "profiler worker failed"));
    pending.clear();
  };
  const ready = call({ type: "init", wasmURL: resolve(wasmURL, "./go-rc-profiler.wasm").href, execURL: resolve(execURL, "./wasm_exec.js").href });
  return {
    ready: ready.then(({ version }) => ({ version })),
    async generate(source, archives, options) {
      await ready;
      const copies = archives.map((archive) => archive.slice());
      const { result, ms } = await call({ type: "generate", source, archives: copies, options }, copies.map((copy) => copy.buffer));
      return { ...result, ms };
    },
    terminate() {
      worker.terminate();
    },
  };
}

// generateProfile runs the whole flow: pick modules (detected from the
// source's imports when none are given), resolve their closure, download the
// ZIPs and call the profiler. profiler is anything with
// generate(source, archives, options), such as createWorkerProfiler().
// onProgress receives {step, ...details} as each stage finishes.
export async function generateProfile({ source, modules = [], options, profiler, proxy = DEFAULT_PROXY, fetch: fetchImpl = globalThis.fetch, onProgress = () => {} }) {
  const net = { proxy, fetch: fetchImpl };
  let roots = modules.map(parseModule);
  if (roots.length === 0) {
    roots = await detectModules(source, net);
    onProgress({ step: "detected", modules: roots });
  }
  const closure = await resolveModuleClosure(roots, net);
  onProgress({ step: "resolved", modules: closure });
  const zips = await fetchModuleZips(closure, net);
  onProgress({ step: "downloaded", modules: zips.map(({ path, version, data }) => ({ path, version, bytes: data.byteLength })) });
  const result = await profiler.generate(source, zips.map((zip) => zip.data), options);
  onProgress({ step: "generated", ms: result.ms, error: result.error });
  return { ...result, modules: closure };
}
