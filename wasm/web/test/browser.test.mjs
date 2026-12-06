// Drives the demo page in headless Chromium: the same page people are shown,
// with the profiler running in a Web Worker and the module ZIPs fetched from
// the Go module proxy by the browser itself (so CORS is exercised too).
//
//   npx playwright install chromium     # once
//   node --test test/browser.test.mjs
//
// RC_BROWSER_CHANNEL=chrome uses an installed Google Chrome instead of
// Playwright's Chromium. A full-page screenshot of the finished demo is saved
// to test-results/demo.png.

import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { mkdir } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import { after, before, describe, test } from "node:test";
import { chromium } from "playwright";
import { proxy, readExample } from "./helpers.mjs";

const here = fileURLToPath(new URL("..", import.meta.url));
const results = `${here}test-results`;

function startServer() {
  return new Promise((resolve, reject) => {
    const server = spawn(process.execPath, [`${here}serve.mjs`, "0"], { stdio: ["ignore", "pipe", "inherit"] });
    server.on("error", reject);
    server.on("exit", (code) => reject(new Error(`serve.mjs exited with ${code}`)));
    server.stdout.on("data", (chunk) => {
      const match = /Serving (http:\/\/\S+)/.exec(String(chunk));
      if (match) resolve({ server, url: match[1] });
    });
  });
}

describe("demo page", () => {
  let server, url, browser, example, otherServer, otherURL;

  before(async () => {
    ({ server, url } = await startServer());
    // A second server is a second origin, standing in for runtimeconditions.io.
    ({ server: otherServer, url: otherURL } = await startServer());
    browser = await chromium.launch({ channel: process.env.RC_BROWSER_CHANNEL || undefined });
    example = await readExample();
    await mkdir(results, { recursive: true });
  });

  after(async () => {
    await browser?.close();
    server?.kill();
    otherServer?.kill();
  });

  async function openPage() {
    const page = await browser.newPage({ viewport: { width: 1320, height: 900 } });
    const pageErrors = [];
    page.on("pageerror", (error) => pageErrors.push(error.message));
    await page.goto(`${url}?proxy=${encodeURIComponent(proxy)}`);
    await page.waitForSelector('#status[data-state="ready"], #status[data-state="error"]', { timeout: 60_000 });
    assert.equal(await page.getAttribute("#status", "data-state"), "ready", await page.textContent("#error"));
    return { page, pageErrors };
  }

  async function generate(page) {
    await page.click("#generate");
    await page.waitForSelector('#status[data-state="done"], #status[data-state="error"]', { timeout: 120_000 });
    return page.getAttribute("#status", "data-state");
  }

  test("generates the expected profile for the example", async () => {
    const { page, pageErrors } = await openPage();
    assert.match(await page.textContent("#wasm-version"), /^go-rc-profiler \S+, WebAssembly$/);
    const state = await generate(page);
    await page.screenshot({ path: `${results}/demo.png`, fullPage: true });
    assert.equal(state, "done", await page.textContent("#error"));
    assert.equal(await page.textContent("#profile"), example.profile);
    assert.deepEqual(await page.$$eval(".step", (steps) => steps.map((step) => step.dataset.state)), ["done", "done", "done", "done"]);
    assert.deepEqual(
      await page.$$eval("#modules-table tbody tr", (rows) => rows.map((row) => `${row.cells[0].textContent}@${row.cells[1].textContent}`)),
      example.modules,
    );
    // The profiler ran in the worker, not on the page's main thread.
    assert.equal(await page.evaluate(() => typeof globalThis.runtimeConditionsGoProfiler), "undefined");
    assert.deepEqual(pageErrors, []);
    await page.close();
  });

  test("shows the profiler's error and stops at the failing step", async () => {
    const { page, pageErrors } = await openPage();
    await page.fill("#source", example.source.replace("import (\n", 'import (\n\t"fmt"\n'));
    assert.equal(await generate(page), "error");
    assert.match(await page.textContent("#error"), /package "fmt" is not available/);
    assert.equal(await page.getAttribute('.step[data-step="generated"]', "data-state"), "error");
    assert.equal(await page.textContent("#profile"), "");
    assert.deepEqual(pageErrors, []);
    await page.close();
  });

  test("fills in the binding modules from the source's imports", async () => {
    const { page } = await openPage();
    await page.fill("#modules", "");
    await page.click("#detect");
    await page.waitForFunction(() => document.getElementById("modules").value !== "", null, { timeout: 30_000 });
    const lines = (await page.inputValue("#modules")).split("\n").map((line) => line.split("@")[0]);
    assert.deepEqual(lines, ["runtimeconditions.io/x/rc/common", "runtimeconditions.io/x/rc/env"]);
    await page.close();
  });

  test("loads the library and the module from another origin", async () => {
    // As a page elsewhere would use a release hosted at runtimeconditions.io/wasm/:
    // profiler.js is imported cross-origin, and finds the worker and the module
    // beside itself.
    const { page, pageErrors } = await openPage();
    assert.notEqual(new URL(otherURL).origin, new URL(url).origin);
    const result = await page.evaluate(
      async ({ base, example, proxy }) => {
        const { createWorkerProfiler, generateProfile } = await import(`${base}profiler.js`);
        const profiler = createWorkerProfiler();
        const { version } = await profiler.ready;
        const generated = await generateProfile({ source: example.source, modules: example.modules, options: example.options, profiler, proxy });
        profiler.terminate();
        return { version, profile: generated.profile, error: generated.error };
      },
      { base: otherURL, example: { source: example.source, modules: example.modules, options: example.options }, proxy },
    );
    assert.equal(result.error, undefined);
    assert.match(result.version, /\S/);
    assert.equal(result.profile, example.profile);
    assert.deepEqual(pageErrors, []);
    await page.close();
  });
});
