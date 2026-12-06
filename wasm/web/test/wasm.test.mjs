// Runs the WebAssembly build in Node against real binding modules from the Go
// module proxy, through the same profiler.js a page uses.
//
//   node --test test/wasm.test.mjs
//
// Needs a build beside profiler.js (wasm/testbed.sh build) and network access to the
// proxy; set RC_GOPROXY to use a different one.
// Set RC_EXPECT_VERSION to require that version from the built module.

import assert from "node:assert/strict";
import { before, describe, test } from "node:test";
import {
  compareSemver,
  detectModules,
  escapeModulePath,
  fetchModuleZips,
  generateProfile,
  importsOf,
  parseGoModRequires,
  resolveModuleClosure,
} from "../profiler.js";
import { loadInProcess, proxy, readExample } from "./helpers.mjs";

describe("profiler.js helpers", () => {
  test("orders module versions by semantic version precedence", () => {
    const sorted = ["v1.10.0", "v1.2.0", "v1.2.0-rc.1", "v1.2.0-beta.2", "v1.2.0-beta.11", "v0.9.9"].sort(compareSemver);
    assert.deepEqual(sorted, ["v0.9.9", "v1.2.0-beta.2", "v1.2.0-beta.11", "v1.2.0-rc.1", "v1.2.0", "v1.10.0"]);
  });

  test("reads single-line and block requires from go.mod", () => {
    const goMod = 'module example.com/a\n\ngo 1.25\n\nrequire example.com/b v1.0.0\nrequire (\n\texample.com/c v0.2.0 // indirect\n\t"example.com/d" v0.3.0\n)\n';
    assert.deepEqual(parseGoModRequires(goMod), [
      { path: "example.com/b", version: "v1.0.0" },
      { path: "example.com/c", version: "v0.2.0" },
      { path: "example.com/d", version: "v0.3.0" },
    ]);
  });

  test("lists imports and ignores commented-out ones", () => {
    const source = 'package main\n\nimport "a.io/x"\nimport y "b.io/y"\nimport (\n\t"c.io/z"\n\t// "d.io/gone"\n\t_ "e.io/w"\n)\n';
    assert.deepEqual(importsOf(source), ["a.io/x", "b.io/y", "c.io/z", "e.io/w"]);
  });

  test("case-encodes module paths for the proxy", () => {
    assert.equal(escapeModulePath("github.com/Azure/SDK"), "github.com/!azure/!s!d!k");
  });
});

describe("WebAssembly build", () => {
  let profiler, example, zips;

  before(async () => {
    profiler = await loadInProcess();
    example = await readExample();
    zips = Object.fromEntries((await fetchModuleZips(example.modules, { proxy })).map((zip) => [zip.path, zip.data]));
  });

  test("registers the JavaScript API", () => {
    assert.equal(typeof profiler.api.generate, "function");
    assert.equal(typeof profiler.api.version, "string");
    // The release workflow sets this to check the version linked into the build.
    if (process.env.RC_EXPECT_VERSION) assert.equal(profiler.api.version, process.env.RC_EXPECT_VERSION);
  });

  test("resolves the dependency closure the way Go does", async () => {
    // env requires common, so starting from env alone must add common.
    const closure = await resolveModuleClosure(["runtimeconditions.io/x/rc/env@v0.4.0"], { proxy });
    assert.deepEqual(closure, [
      { path: "runtimeconditions.io/x/rc/common", version: "v0.4.1" },
      { path: "runtimeconditions.io/x/rc/env", version: "v0.4.0" },
    ]);
  });

  test("generates the expected profile for the example", async () => {
    const result = await generateProfile({ source: example.source, modules: example.modules, options: example.options, profiler, proxy });
    assert.equal(result.error, undefined);
    assert.equal(result.profile, example.profile);
    const json = JSON.parse(result.profileJSON);
    assert.equal(json.kind, "RuntimeConditionsProfile");
    assert.equal(json.conditions[0].kind, "cache");
    assert.deepEqual(json.workload, { uri: example.options.workloadUri, version: example.options.workloadVersion });
  });

  test("accepts module ZIPs as base64 strings", async () => {
    const base64 = Object.values(zips).map((data) => Buffer.from(data).toString("base64"));
    const result = await profiler.generate(example.source, base64, example.options);
    assert.equal(result.error, undefined);
    assert.equal(result.profile, example.profile);
  });

  test("rejects a closure with a binding module missing", async () => {
    const result = await profiler.generate(example.source, [zips["runtimeconditions.io/x/rc/env"]], example.options);
    assert.match(result.error, /runtimeconditions\.io\/x\/rc\/common is required but no supplied module archive contains it/);
  });

  test("rejects a dependency at a different version than its dependent tested", async () => {
    const [older] = await fetchModuleZips(["runtimeconditions.io/x/rc/common@v0.4.0"], { proxy });
    const result = await profiler.generate(example.source, [older.data, zips["runtimeconditions.io/x/rc/env"]], example.options);
    assert.match(result.error, /testedVersion v0\.4\.1 differs from resolved module version v0\.4\.0/);
  });

  test("rejects a damaged module ZIP", async () => {
    const damaged = zips["runtimeconditions.io/x/rc/common"].slice(0, -64);
    const result = await profiler.generate(example.source, [damaged, zips["runtimeconditions.io/x/rc/env"]], example.options);
    assert.ok(result.error, "a truncated ZIP must not produce a profile");
    assert.equal(result.profile, undefined);
  });

  test("rejects imports other than the supplied binding packages", async () => {
    const source = example.source.replace("import (\n", 'import (\n\t"fmt"\n');
    const result = await profiler.generate(source, Object.values(zips), example.options);
    assert.match(result.error, /package "fmt" is not available/);
  });

  test("requires the workload identity", async () => {
    const result = await profiler.generate(example.source, Object.values(zips), { name: "my-service" });
    assert.match(result.error, /workload URI and workload version are required/);
  });

  test("reports bad arguments as an error", () => {
    assert.match(profiler.api.generate(42).error, /needs a source string and an extensions array/);
    assert.match(profiler.api.generate(example.source, [7], example.options).error, /must be a Uint8Array or a base64 string/);
  });

  test("finds the binding modules from the source's imports", async () => {
    const found = await detectModules(example.source, { proxy });
    assert.deepEqual(found.map((mod) => mod.path), ["runtimeconditions.io/x/rc/common", "runtimeconditions.io/x/rc/env"]);
    for (const mod of found) assert.ok(compareSemver(mod.version, "v0.4.0") >= 0, `${mod.path}@${mod.version}`);
  });
});
