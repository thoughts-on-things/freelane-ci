// @vitest-environment node
import { mkdir, mkdtemp, writeFile } from "node:fs/promises";
import http from "node:http";
import type { AddressInfo } from "node:net";
import { BlockList } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import {
  type Config,
  clientIPHeader,
  createHandler,
  createServer,
  loadConfig,
  userHeader,
} from "./proxy.ts";

const servers: http.Server[] = [];
afterEach(() => {
  for (const s of servers.splice(0)) s.close();
});

async function listen(handler: http.RequestListener): Promise<string> {
  const server = http.createServer(handler);
  servers.push(server);
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  return `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
}

interface Seen {
  method?: string;
  url?: string;
  headers?: http.IncomingHttpHeaders;
  body?: string;
}

function loopback() {
  const trusted = new BlockList();
  trusted.addSubnet("127.0.0.0", 8, "ipv4");
  return trusted;
}

async function fixture(options: Partial<Config> = {}) {
  const dist = await mkdtemp(join(tmpdir(), "freelane-web-"));
  await mkdir(join(dist, "assets"));
  await writeFile(join(dist, "index.html"), "<!doctype html>app");
  await writeFile(join(dist, "assets", "index-abc.js"), "console.log(1)");
  const seen: Seen = {};
  const upstream = await listen((req, res) => {
    let body = "";
    req.on("data", (chunk) => {
      body += chunk;
    });
    req.on("end", () => {
      Object.assign(seen, { method: req.method, url: req.url, headers: req.headers, body });
      if (req.url?.startsWith("/freelane.v1.FleetService/Watch")) {
        res.writeHead(200, { "content-type": "application/connect+json" });
        res.write("first");
        return; // the stream stays open
      }
      res.writeHead(200, {
        "content-type": "application/json",
        "set-cookie": "freelane_session=s; Path=/",
      });
      res.end('{"ok":true}');
    });
  });
  const web = await listen(
    createHandler({
      upstream: new URL(upstream),
      dist,
      trustedProxies: new BlockList(),
      ...options,
    }),
  );
  return { web, seen, dist };
}

describe("static files", () => {
  it("serves the app, its assets and its routes", async () => {
    const { web } = await fixture();
    const index = await fetch(`${web}/`);
    expect(await index.text()).toBe("<!doctype html>app");
    expect(index.headers.get("cache-control")).toBe("no-cache");
    expect(index.headers.get("content-security-policy")).toContain("frame-ancestors 'none'");

    const asset = await fetch(`${web}/assets/index-abc.js`);
    expect(asset.headers.get("content-type")).toContain("text/javascript");
    expect(asset.headers.get("cache-control")).toContain("immutable");

    expect(await (await fetch(`${web}/jobs/42`)).text()).toBe("<!doctype html>app");
  });

  it("refuses missing files and paths outside the app", async () => {
    const { web } = await fixture();
    expect((await fetch(`${web}/assets/missing.js`)).status).toBe(404);
    expect((await fetch(`${web}/assets/..%2F..%2F..%2Fetc%2Fpasswd`)).status).toBe(404);
    expect((await fetch(`${web}/`, { method: "POST" })).status).toBe(405);
  });
});

describe("proxy", () => {
  it("passes dashboard calls and their cookies through", async () => {
    const { web, seen } = await fixture();
    const resp = await fetch(`${web}/freelane.v1.AgentsService/RevokeAgent`, {
      method: "POST",
      headers: { "content-type": "application/json", cookie: "freelane_session=s", origin: web },
      body: '{"id":"a1"}',
    });
    expect(resp.status).toBe(200);
    expect(resp.headers.get("set-cookie")).toBe("freelane_session=s; Path=/");
    expect(seen).toMatchObject({
      method: "POST",
      url: "/freelane.v1.AgentsService/RevokeAgent",
      body: '{"id":"a1"}',
    });
    expect(seen.headers?.cookie).toBe("freelane_session=s");
    expect(seen.headers?.origin).toBe(web);
  });

  it("forwards dashboard audit reads to the control plane", async () => {
    const { web, seen } = await fixture();
    const path = "/freelane.v1.AuditService/ListAuditEvents";
    const resp = await fetch(web + path, { method: "POST", body: "{}" });
    expect(resp.status).toBe(200);
    expect(seen.url).toBe(path);
  });

  it("passes sign-in with its query", async () => {
    const { web, seen } = await fixture();
    await fetch(`${web}/auth/callback?code=c&state=s`, { redirect: "manual" });
    expect(seen.url).toBe("/auth/callback?code=c&state=s");
  });

  it("streams the watch as it arrives", async () => {
    const { web } = await fixture();
    const resp = await fetch(`${web}/freelane.v1.FleetService/Watch`, {
      method: "POST",
      body: "{}",
    });
    const reader = resp.body?.getReader();
    const first = await reader?.read();
    expect(new TextDecoder().decode(first?.value)).toBe("first");
    await reader?.cancel();
  });

  it("keeps the agent API off the web service", async () => {
    const { web, seen } = await fixture();
    const resp = await fetch(`${web}/freelane.v1.AgentService/Enroll`, {
      method: "POST",
      body: "{}",
    });
    expect(resp.status).toBe(405);
    expect(seen.url).toBeUndefined();
  });

  it("never sends a request to another host", async () => {
    const { web, seen } = await fixture();
    let elsewhere = false;
    const other = await listen((_req, res) => {
      elsewhere = true;
      res.end();
    });
    // fetch normalizes "//host/path" away, so send the raw request target.
    const status = await new Promise<number | undefined>((resolve, reject) => {
      const req = http.request(`${web}/`, { path: `//${new URL(other).host}/auth/x` }, (res) => {
        res.resume();
        resolve(res.statusCode);
      });
      req.on("error", reject);
      req.end();
    });
    expect(status).toBe(200);
    expect(elsewhere).toBe(false);
    expect(seen.url).toBe("/auth/x");
  });

  it("drops a user header that no trusted proxy sent", async () => {
    const { web, seen } = await fixture({ proxyHeader: "x-user" });
    await fetch(`${web}/freelane.v1.SessionService/GetSession`, {
      method: "POST",
      headers: { "x-user": "mallory" },
      body: "{}",
    });
    expect(seen.headers?.["x-user"]).toBeUndefined();
    expect(seen.headers?.[userHeader]).toBeUndefined();
  });

  it("drops a forged user header when proxy sign-in is off", async () => {
    const { web, seen } = await fixture({ trustedProxies: loopback() });
    await fetch(`${web}/freelane.v1.SessionService/GetSession`, {
      method: "POST",
      headers: { [userHeader]: "mallory" },
      body: "{}",
    });
    expect(seen.headers?.[userHeader]).toBeUndefined();
  });

  it("passes a trusted proxy's user on in its own header", async () => {
    const { web, seen } = await fixture({ proxyHeader: "x-user", trustedProxies: loopback() });
    await fetch(`${web}/freelane.v1.SessionService/GetSession`, {
      method: "POST",
      headers: { "x-user": "alice", [userHeader]: "mallory" },
      body: "{}",
    });
    expect(seen.headers?.[userHeader]).toBe("alice");
    expect(seen.headers?.["x-user"]).toBeUndefined();
  });

  it("names the client to the control plane, and drops a forged name", async () => {
    const { web, seen } = await fixture();
    await fetch(`${web}/freelane.v1.SessionService/GetSession`, {
      method: "POST",
      headers: { [clientIPHeader]: "203.0.113.66", "x-forwarded-for": "203.0.113.77" },
      body: "{}",
    });
    // The peer is untrusted, so its X-Forwarded-For is ignored too.
    expect(seen.headers?.[clientIPHeader]).toBe("127.0.0.1");
  });

  it.each([
    ["the address left of the trusted proxy", "203.0.113.9", "203.0.113.9"],
    ["the first untrusted hop from the right", "198.51.100.1, 203.0.113.9", "203.0.113.9"],
    ["past trusted hops", "203.0.113.9, 127.0.0.5", "203.0.113.9"],
    ["the last good hop before a malformed one", "garbage, 203.0.113.9", "203.0.113.9"],
    ["the proxy when nothing is forwarded", "", "127.0.0.1"],
  ])("takes %s from a trusted proxy", async (_name, forwarded, want) => {
    const { web, seen } = await fixture({ trustedProxies: loopback() });
    await fetch(`${web}/freelane.v1.SessionService/GetSession`, {
      method: "POST",
      headers: forwarded ? { "x-forwarded-for": forwarded } : {},
      body: "{}",
    });
    expect(seen.headers?.[clientIPHeader]).toBe(want);
  });

  it("sends HSTS", async () => {
    const { web } = await fixture();
    expect((await fetch(`${web}/`)).headers.get("strict-transport-security")).toContain("max-age");
  });

  it("keeps a stream open past the request timeout, but cuts a trickled request", async () => {
    const upstream = await listen((req, res) => {
      req.resume();
      req.on("end", () => {
        res.writeHead(200);
        const timer = setInterval(() => res.write("."), 100);
        setTimeout(() => {
          clearInterval(timer);
          res.end();
        }, 1_200);
      });
    });
    const server = createServer(
      { upstream: new URL(upstream), dist: "/nonexistent", trustedProxies: new BlockList() },
      { headers: 300, request: 400, keepAlive: 100, checkEvery: 100 },
    );
    servers.push(server);
    await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
    const web = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;

    const stream = await fetch(`${web}/freelane.v1.FleetService/Watch`, {
      method: "POST",
      body: "{}",
    });
    expect((await stream.text()).length).toBeGreaterThanOrEqual(10);

    const trickled = await new Promise<number | string>((resolve) => {
      const req = http.request(`${web}/freelane.v1.FleetService/Watch`, { method: "POST" });
      req.on("response", (res) => resolve(res.statusCode ?? 0));
      req.on("error", (e) => resolve(e.message));
      req.write("{");
      // never finished
    });
    expect(trickled).not.toBe(200);
  });

  it("answers in Connect's format when the control plane is down", async () => {
    const dist = await mkdtemp(join(tmpdir(), "freelane-web-"));
    const web = await listen(
      createHandler({
        upstream: new URL("http://127.0.0.1:1"),
        dist,
        trustedProxies: new BlockList(),
      }),
    );
    const resp = await fetch(`${web}/freelane.v1.FleetService/Watch`, {
      method: "POST",
      body: "{}",
    });
    expect(resp.status).toBe(502);
    expect(await resp.json()).toMatchObject({ code: "unavailable" });
  });
});

describe("loadConfig", () => {
  it("reads the defaults", () => {
    const { config, host, port } = loadConfig(
      { FREELANE_SERVER_URL: "http://freelane-server:8080" },
      "/app/dist",
    );
    expect(config.upstream.host).toBe("freelane-server:8080");
    expect(config.proxyHeader).toBeUndefined();
    expect([host, port]).toEqual([undefined, 3000]);
  });

  it("trusts the listed proxies only", () => {
    const { config } = loadConfig(
      {
        FREELANE_SERVER_URL: "http://freelane-server:8080",
        FREELANE_LISTEN: "127.0.0.1:8000",
        FREELANE_PROXY_USER_HEADER: "Tailscale-User-Login",
        FREELANE_TRUSTED_PROXIES: "10.0.0.0/8, fd7a:115c:a1e0::1",
      },
      "/app/dist",
    );
    expect(config.proxyHeader).toBe("tailscale-user-login");
    expect(config.trustedProxies.check("10.1.2.3", "ipv4")).toBe(true);
    expect(config.trustedProxies.check("192.168.1.1", "ipv4")).toBe(false);
    expect(config.trustedProxies.check("fd7a:115c:a1e0::1", "ipv6")).toBe(true);
  });

  it.each([
    [{ FREELANE_SERVER_URL: "" }, "FREELANE_SERVER_URL"],
    [{ FREELANE_SERVER_URL: "ftp://x" }, "FREELANE_SERVER_URL"],
    [{ FREELANE_LISTEN: "3000" }, "FREELANE_LISTEN"],
    [{ FREELANE_PROXY_USER_HEADER: "x-user" }, "FREELANE_TRUSTED_PROXIES"],
    [{ FREELANE_TRUSTED_PROXIES: "10.0.0.0/40" }, "not an address"],
  ])("rejects %j", (env, message) => {
    expect(() => loadConfig({ FREELANE_SERVER_URL: "http://s:8080", ...env }, "/d")).toThrow(
      message,
    );
  });
});
