import { createVerify, generateKeyPairSync } from "node:crypto";
import type { AddressInfo } from "node:net";
import { afterEach, describe, expect, it } from "vitest";
import { appJwt, brokerEnv, customLabels, JitBroker, startBroker } from "../src/broker";

const { privateKey, publicKey } = generateKeyPairSync("rsa", { modulusLength: 2048 });
const pem = privateKey.export({ type: "pkcs8", format: "pem" }).toString();

interface Call {
  method?: string;
  url: string;
  auth?: string;
  body?: unknown;
}

function fakeGitHub(calls: Call[]) {
  return async (url: string, init?: { method?: string; headers?: Record<string, string>; body?: string }) => {
    calls.push({ method: init?.method, url, auth: init?.headers?.Authorization, body: init?.body ? JSON.parse(init.body) : undefined });
    const body = url.endsWith("/installation")
      ? { id: 42 }
      : url.endsWith("/access_tokens")
        ? { token: "inst-token", expires_at: "2026-12-07T05:00:00Z" }
        : { encoded_jit_config: "ENCODED" };
    return { ok: true, status: 201, statusText: "Created", json: async () => body };
  };
}

function broker(calls: Call[], now = Date.parse("2026-12-07T04:00:00Z")) {
  return new JitBroker({
    appId: "123",
    privateKey: pem,
    org: "acme",
    labels: ["self-hosted", "Linux", "x64", "freelane-pool"],
    namePrefix: "homelab",
    fetchImpl: fakeGitHub(calls),
    now: () => now
  });
}

describe("appJwt", () => {
  it("signs an RS256 App JWT GitHub accepts", () => {
    const now = Date.parse("2026-12-07T04:00:00Z");
    const [header, payload, signature] = appJwt("123", pem, now).split(".");

    expect(JSON.parse(Buffer.from(header, "base64url").toString())).toEqual({ alg: "RS256", typ: "JWT" });
    expect(JSON.parse(Buffer.from(payload, "base64url").toString())).toEqual({ iat: now / 1000 - 60, exp: now / 1000 + 540, iss: "123" });
    expect(createVerify("RSA-SHA256").update(`${header}.${payload}`).verify(publicKey, Buffer.from(signature, "base64url"))).toBe(true);
  });
});

describe("JitBroker", () => {
  it("creates an org JIT config with custom labels only", async () => {
    const calls: Call[] = [];
    const config = await broker(calls).jitConfig();

    expect(config.encodedJitConfig).toBe("ENCODED");
    expect(config.name).toMatch(/^homelab-[0-9a-f]{8}$/);
    expect(calls.map((call) => `${call.method} ${call.url}`)).toEqual([
      "GET https://api.github.com/orgs/acme/installation",
      "POST https://api.github.com/app/installations/42/access_tokens",
      "POST https://api.github.com/orgs/acme/actions/runners/generate-jitconfig"
    ]);
    expect(calls[2].auth).toBe("Bearer inst-token");
    expect(calls[2].body).toEqual({ name: config.name, runner_group_id: 1, labels: ["freelane-pool"], work_folder: "_work" });
  });

  it("reuses the installation token until it nears expiry", async () => {
    const calls: Call[] = [];
    const subject = broker(calls);
    await subject.jitConfig();
    await subject.jitConfig();

    expect(calls.filter((call) => call.url.endsWith("/access_tokens"))).toHaveLength(1);
  });

  it("rejects ambiguous scope and label-less pools", () => {
    expect(() => new JitBroker({ appId: "1", privateKey: pem, labels: ["x"] })).toThrow("exactly one of org or repo");
    expect(() => new JitBroker({ appId: "1", privateKey: pem, org: "acme", labels: ["self-hosted", "linux"] })).toThrow("custom label");
  });

  it("drops GitHub's default labels", () => {
    expect(customLabels(["self-hosted", "Linux", "X64", "gpu"])).toEqual(["gpu"]);
  });
});

describe("startBroker", () => {
  let server: ReturnType<typeof startBroker> | undefined;
  afterEach(() => server?.close());

  async function call(path: string, auth?: string) {
    const port = (server!.address() as AddressInfo).port;
    const response = await fetch(`http://127.0.0.1:${port}${path}`, { method: path === "/healthz" ? "GET" : "POST", headers: auth ? { Authorization: auth } : {} });
    return { status: response.status, body: await response.json() as Record<string, unknown> };
  }

  it("serves configs only with the bearer token", async () => {
    server = startBroker(broker([]), "s3cret", 0, () => undefined);
    await new Promise((resolve) => server!.once("listening", resolve));

    expect((await call("/healthz")).status).toBe(200);
    expect((await call("/jitconfig")).status).toBe(401);
    expect((await call("/jitconfig", "Bearer wrong!")).status).toBe(401);
    const ok = await call("/jitconfig", "Bearer s3cret");
    expect(ok.status).toBe(200);
    expect(ok.body.encoded_jit_config).toBe("ENCODED");
  });
});

describe("brokerEnv", () => {
  it("reads FREELANE_* settings and unescapes the key", () => {
    const env = brokerEnv({
      FREELANE_BROKER_TOKEN: "t",
      FREELANE_APP_ID: "123",
      FREELANE_APP_KEY: "-----BEGIN-----\\nabc\\n-----END-----",
      FREELANE_ORG: "acme",
      FREELANE_LABELS: "self-hosted, linux, freelane-pool",
      PORT: "9000"
    });

    expect(env.port).toBe(9000);
    expect(env.options.privateKey).toBe("-----BEGIN-----\nabc\n-----END-----");
    expect(env.options.labels).toEqual(["self-hosted", "linux", "freelane-pool"]);
    expect(() => brokerEnv({})).toThrow("missing FREELANE_BROKER_TOKEN");
  });
});
