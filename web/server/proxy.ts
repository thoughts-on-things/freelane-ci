// The web service: serves the built dashboard and passes its API calls and
// sign-in to the control plane on the same origin, so the browser needs no
// CORS and the session cookie stays first-party.
import { readFile, stat } from "node:fs/promises";
import http, {
  type IncomingHttpHeaders,
  type IncomingMessage,
  type ServerResponse,
} from "node:http";
import https from "node:https";
import { BlockList, isIP } from "node:net";
import { extname, join, normalize, sep } from "node:path";

export interface Config {
  // The control plane's base URL.
  upstream: URL;
  // The built dashboard.
  dist: string;
  // Set when a sign-in proxy names users: the header, lower-case, and the
  // addresses allowed to send it. Its value is passed on as userHeader.
  proxyHeader?: string;
  trustedProxies: BlockList;
}

// userHeader carries the proxy's user to the control plane, which reads it
// only from this service (auth.ProxyUserHeader in Go). It is always dropped
// from clients, so a web service without proxy sign-in configured can never
// pass a forged one on.
export const userHeader = "freelane-user";

// clientIPHeader carries the client's address to the control plane, which
// keys its rate limits on it and reads it only from this service
// (auth.ClientIPHeader in Go). Like userHeader, it is always dropped from clients.
export const clientIPHeader = "freelane-client-ip";

// The dashboard's services, sign-in, and the router's capacity reads go
// through: this is the deployment's one public address, and the router's
// OIDC tokens name it. Agents talk to the control plane directly.
export const proxied = [
  "/freelane.v1.CapacityService/",
  "/freelane.v1.FleetService/",
  "/freelane.v1.AgentsService/",
  "/freelane.v1.SessionService/",
  "/freelane.v1.AuditService/",
  "/auth/",
];

// Hop-by-hop headers belong to one connection, so they are never forwarded.
const hopByHop = new Set([
  "connection",
  "keep-alive",
  "proxy-authenticate",
  "proxy-authorization",
  "proxy-connection",
  "te",
  "trailer",
  "transfer-encoding",
  "upgrade",
  "host",
]);

const types: Record<string, string> = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".svg": "image/svg+xml",
  ".woff2": "font/woff2",
  ".json": "application/json",
  ".txt": "text/plain; charset=utf-8",
};

const securityHeaders = {
  // Browsers ignore it over plain http, which only localhost should use.
  "strict-transport-security": "max-age=31536000; includeSubDomains",
  "content-security-policy":
    "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; " +
    "object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'",
  "x-content-type-options": "nosniff",
  "referrer-policy": "no-referrer",
};

const unmapped = (address: string) =>
  address.startsWith("::ffff:") && isIP(address.slice(7)) === 4 ? address.slice(7) : address;

const peer = (req: IncomingMessage) => unmapped(req.socket.remoteAddress ?? "");

// Timeouts in milliseconds for the public side: a request's headers, and the
// whole request, must arrive in time, checked every checkEvery, so slow
// clients can't hold connections. Responses, such as the fleet's stream, may last.
export const timeouts = { headers: 10_000, request: 30_000, keepAlive: 5_000, checkEvery: 1_000 };

export function createServer(cfg: Config, t = timeouts): http.Server {
  const server = http.createServer(
    {
      connectionsCheckingInterval: t.checkEvery,
      headersTimeout: t.headers,
      requestTimeout: t.request,
    },
    createHandler(cfg),
  );
  server.keepAliveTimeout = t.keepAlive;
  return server;
}

export function createHandler(cfg: Config) {
  const send = cfg.upstream.protocol === "https:" ? https.request : http.request;

  function forwardHeaders(req: IncomingMessage): IncomingHttpHeaders {
    const headers: IncomingHttpHeaders = {};
    for (const [name, value] of Object.entries(req.headers)) {
      if (!hopByHop.has(name) && name !== userHeader && name !== clientIPHeader) {
        headers[name] = value;
      }
    }
    if (cfg.proxyHeader) {
      const user = req.headers[cfg.proxyHeader];
      delete headers[cfg.proxyHeader];
      if (typeof user === "string" && trusted(peer(req))) headers[userHeader] = user;
    }
    const client = clientIP(req);
    if (client) headers[clientIPHeader] = client;
    headers.host = cfg.upstream.host;
    return headers;
  }

  function trusted(address: string): boolean {
    const family = isIP(address);
    return family !== 0 && cfg.trustedProxies.check(address, family === 6 ? "ipv6" : "ipv4");
  }

  // clientIP is the address a request came from. A trusted proxy's
  // X-Forwarded-For is read from the right, skipping trusted hops: the first
  // address no trusted proxy is at is the client, and anything left of it
  // could be forged.
  let warned = false;
  function clientIP(req: IncomingMessage): string {
    let address = peer(req);
    const forwarded = [req.headers["x-forwarded-for"] ?? []].flat().join(",");
    if (!trusted(address)) {
      if (forwarded && !warned) {
        warned = true;
        console.warn(
          `ignoring X-Forwarded-For from ${address}, which FREELANE_TRUSTED_PROXIES doesn't list. ` +
            "If it is your reverse proxy, list it, or every user shares its rate limit.",
        );
      }
      return address;
    }
    const hops = forwarded.split(",").map((hop) => unmapped(hop.trim()));
    for (const hop of hops.reverse()) {
      if (isIP(hop) === 0) break;
      address = hop;
      if (!trusted(hop)) break;
    }
    return address;
  }

  // proxy forwards to the control plane's own origin. The target is built
  // from the parsed path, never by resolving the raw request target against
  // the upstream: "//elsewhere.example/auth/x" would then name another host.
  function proxy(req: IncomingMessage, res: ServerResponse, path: string, search: string) {
    const target = new URL(cfg.upstream.origin + path + search);
    const upstream = send(
      target,
      { method: req.method, headers: forwardHeaders(req) },
      (answer) => {
        const headers: Record<string, string | string[]> = {};
        for (const [name, value] of Object.entries(answer.headers)) {
          if (value !== undefined && !hopByHop.has(name)) headers[name] = value;
        }
        res.writeHead(answer.statusCode ?? 502, headers);
        // Watch is a long stream: pass each chunk on as it arrives.
        answer.pipe(res);
      },
    );
    upstream.on("error", () => {
      if (!res.headersSent) {
        res.writeHead(502, { "content-type": "application/json" });
        res.end(
          JSON.stringify({ code: "unavailable", message: "the control plane is unreachable" }),
        );
      } else {
        res.destroy();
      }
    });
    res.on("close", () => upstream.destroy());
    req.pipe(upstream);
  }

  async function serveStatic(req: IncomingMessage, res: ServerResponse, path: string) {
    const file = await resolve(path);
    if (!file) {
      res.writeHead(404, { "content-type": "text/plain; charset=utf-8", ...securityHeaders });
      res.end("not found\n");
      return;
    }
    const body = await readFile(file);
    res.writeHead(200, {
      "content-type": types[extname(file)] ?? "application/octet-stream",
      // Built assets carry a content hash in their names; everything else may change.
      "cache-control": file.includes(`${sep}assets${sep}`)
        ? "public, max-age=31536000, immutable"
        : "no-cache",
      ...securityHeaders,
    });
    res.end(req.method === "HEAD" ? undefined : body);
  }

  // resolve maps a URL path to a file in dist. Routes of the app get
  // index.html; paths that escape dist or name a missing file get nothing.
  async function resolve(path: string): Promise<string | undefined> {
    let decoded: string;
    try {
      decoded = decodeURIComponent(path);
    } catch {
      return undefined;
    }
    const file = normalize(join(cfg.dist, decoded));
    if (file !== cfg.dist && !file.startsWith(cfg.dist + sep)) return undefined;
    const info = await stat(file).catch(() => undefined);
    if (info?.isFile()) return file;
    return extname(decoded) === "" ? join(cfg.dist, "index.html") : undefined;
  }

  return (req: IncomingMessage, res: ServerResponse) => {
    const url = new URL(req.url ?? "/", "http://web");
    const path = url.pathname;
    if (path === "/healthz") {
      res.writeHead(200, { "content-type": "text/plain" });
      res.end("ok\n");
    } else if (proxied.some((prefix) => path.startsWith(prefix))) {
      proxy(req, res, path, url.search);
    } else if (req.method === "GET" || req.method === "HEAD") {
      serveStatic(req, res, path).catch(() => {
        if (!res.headersSent) res.writeHead(500);
        res.end();
      });
    } else {
      res.writeHead(405, { allow: "GET, HEAD" });
      res.end();
    }
  };
}

// loadConfig reads the web service's FREELANE_* variables.
export function loadConfig(env: Record<string, string | undefined>, dist: string) {
  const errors: string[] = [];
  let upstream: URL | undefined;
  try {
    upstream = new URL(env.FREELANE_SERVER_URL ?? "");
  } catch {
    // reported below
  }
  if (!upstream || !["http:", "https:"].includes(upstream.protocol)) {
    errors.push(
      "FREELANE_SERVER_URL must be the control plane's http(s) URL, such as http://freelane-server:8080",
    );
  }

  const listen = env.FREELANE_LISTEN || ":3000";
  const at = listen.lastIndexOf(":");
  const port = Number(listen.slice(at + 1));
  if (at < 0 || !Number.isInteger(port) || port < 1 || port > 65535) {
    errors.push("FREELANE_LISTEN must be host:port or :port, such as :3000");
  }

  const trustedProxies = new BlockList();
  const proxyHeader = env.FREELANE_PROXY_USER_HEADER?.trim().toLowerCase() || undefined;
  const ranges = (env.FREELANE_TRUSTED_PROXIES ?? "")
    .split(",")
    .map((r) => r.trim())
    .filter(Boolean);
  for (const range of ranges) {
    const [address = "", bits] = range.split("/");
    const family = isIP(address);
    const prefix = bits === undefined ? (family === 6 ? 128 : 32) : Number(bits);
    if (
      family === 0 ||
      !Number.isInteger(prefix) ||
      prefix < 0 ||
      prefix > (family === 6 ? 128 : 32)
    ) {
      errors.push(`FREELANE_TRUSTED_PROXIES: ${range} is not an address or CIDR range`);
      continue;
    }
    trustedProxies.addSubnet(address, prefix, family === 6 ? "ipv6" : "ipv4");
  }
  if (proxyHeader && ranges.length === 0) {
    errors.push(
      "FREELANE_PROXY_USER_HEADER needs FREELANE_TRUSTED_PROXIES, the addresses of the sign-in proxy",
    );
  }

  if (errors.length > 0 || !upstream) throw new Error(errors.join("\n"));
  return {
    config: { upstream, dist, proxyHeader, trustedProxies } satisfies Config,
    host: listen.slice(0, at) || undefined,
    port,
  };
}
