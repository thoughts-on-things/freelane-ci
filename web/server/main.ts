// Entry point of the web service. Node runs this TypeScript directly.
import http from "node:http";
import { fileURLToPath } from "node:url";
import { createHandler, loadConfig } from "./proxy.ts";

const { config, host, port } = loadConfig(
  process.env,
  fileURLToPath(new URL("../dist", import.meta.url)),
);
const server = http.createServer(createHandler(config));
// Watch streams stay open; Connect's pings keep them alive, not a timeout.
server.requestTimeout = 0;
server.listen(port, host, () => {
  console.log(
    `freelane-web listening on ${host ?? "*"}:${port}, control plane ${config.upstream.origin}`,
  );
});
for (const signal of ["SIGINT", "SIGTERM"]) {
  process.on(signal, () => {
    server.close();
    server.closeAllConnections();
  });
}
