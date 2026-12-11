// Entry point of the web service. Node runs this TypeScript directly.
import { fileURLToPath } from "node:url";
import { createServer, loadConfig } from "./proxy.ts";

const { config, host, port } = loadConfig(
  process.env,
  fileURLToPath(new URL("../dist", import.meta.url)),
);
const server = createServer(config);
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
