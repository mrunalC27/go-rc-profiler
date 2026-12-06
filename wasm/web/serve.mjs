#!/usr/bin/env node
// Serves this folder for the demo and the browser test, with no dependencies.
//
//   node serve.mjs [port]     (default 8080; 0 picks a free port)
//
// It prints "Serving http://127.0.0.1:<port>/" once listening, which the
// browser test waits for. .wasm is sent as application/wasm so the page can
// stream-compile it, and every response allows cross-origin requests, as
// GitHub Pages does, so the browser test can load the library from another
// origin.

import { createServer } from "node:http";
import { readFile, stat } from "node:fs/promises";
import { extname, join, normalize, sep } from "node:path";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("./", import.meta.url));
const port = Number(process.argv[2] ?? process.env.PORT ?? 8080);
const types = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".mjs": "text/javascript; charset=utf-8",
  ".json": "application/json; charset=utf-8",
  ".wasm": "application/wasm",
  ".go": "text/plain; charset=utf-8",
  ".yaml": "text/yaml; charset=utf-8",
  ".css": "text/css; charset=utf-8",
};

const server = createServer(async (request, response) => {
  try {
    const path = decodeURIComponent(new URL(request.url, "http://localhost").pathname);
    let file = normalize(join(root, path));
    if (file !== root.slice(0, -1) && !file.startsWith(root)) {
      response.writeHead(403).end("forbidden");
      return;
    }
    if ((await stat(file).catch(() => null))?.isDirectory()) file = join(file, "index.html");
    const body = await readFile(file);
    response.writeHead(200, { "Content-Type": types[extname(file)] ?? "application/octet-stream", "Cache-Control": "no-store", "Access-Control-Allow-Origin": "*" });
    response.end(body);
  } catch {
    response.writeHead(404, { "Content-Type": "text/plain" }).end("not found");
  }
});

server.listen(port, "127.0.0.1", () => {
  console.log(`Serving http://127.0.0.1:${server.address().port}/ from ${root.split(sep).slice(-2).join("/")}`);
});
