// Runs go-rc-profiler.wasm off the page's main thread.
//
// Messages in:  {id, type: "init", wasmURL, execURL}
//               {id, type: "generate", source, archives: Uint8Array[], options}
// Messages out: {id, type: "ready", version}
//               {id, type: "result", result: {profile, profileJSON} | {error}, ms}
//               {id, type: "error", message}
//
// This is a classic worker, not a module worker, because wasm_exec.js is
// loaded with importScripts.

let profiler;

async function instantiate(wasmURL, imports) {
  try {
    return await WebAssembly.instantiateStreaming(fetch(wasmURL), imports);
  } catch {
    // Servers that do not send Content-Type: application/wasm cannot stream.
    const response = await fetch(wasmURL);
    if (!response.ok) throw new Error(`${wasmURL}: HTTP ${response.status}`);
    return WebAssembly.instantiate(await response.arrayBuffer(), imports);
  }
}

self.onmessage = async ({ data }) => {
  const { id } = data;
  try {
    if (data.type === "init") {
      importScripts(data.execURL);
      const go = new Go();
      const { instance } = await instantiate(data.wasmURL, go.importObject);
      // go.run resolves only when the program exits; main() registers the API
      // synchronously and then blocks forever, so do not await it.
      go.run(instance);
      profiler = self.runtimeConditionsGoProfiler;
      if (!profiler) throw new Error("the WebAssembly module did not register runtimeConditionsGoProfiler");
      self.postMessage({ id, type: "ready", version: profiler.version });
    } else if (data.type === "generate") {
      if (!profiler) throw new Error("profiler is not initialised");
      const started = performance.now();
      const result = profiler.generate(data.source, data.archives, data.options ?? {});
      self.postMessage({ id, type: "result", result: { ...result }, ms: Math.round(performance.now() - started) });
    } else {
      throw new Error(`unknown message type ${data.type}`);
    }
  } catch (error) {
    self.postMessage({ id, type: "error", message: String(error?.message ?? error) });
  }
};
