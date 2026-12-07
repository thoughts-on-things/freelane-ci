import { createSign, randomBytes, timingSafeEqual } from "node:crypto";
import { createServer, type IncomingMessage, type Server, type ServerResponse } from "node:http";

type FetchLike = (url: string, init?: { method?: string; headers?: Record<string, string>; body?: string }) => Promise<{
  ok: boolean;
  status: number;
  statusText: string;
  json(): Promise<unknown>;
}>;

// GitHub adds these to every self-hosted runner; the JIT API only takes custom labels.
const DEFAULT_LABELS = new Set(["self-hosted", "linux", "windows", "macos", "x64", "arm64"]);

export interface BrokerOptions {
  appId: string;
  privateKey: string;
  /** Organization login for org runners. Set this or repo. */
  org?: string;
  /** owner/name for repository runners. */
  repo?: string;
  labels: string[];
  runnerGroupId?: number;
  namePrefix?: string;
  apiUrl?: string;
  fetchImpl?: FetchLike;
  now?: () => number;
}

export interface BrokerEnv {
  options: BrokerOptions;
  token: string;
  port: number;
}

/** Hands out single-use JIT runner configs so runners never hold the App key. */
export class JitBroker {
  private readonly apiUrl: string;
  private readonly fetchImpl: FetchLike;
  private readonly now: () => number;
  private cached?: { token: string; expiresAt: number };

  constructor(private readonly options: BrokerOptions) {
    if (!options.org === !options.repo) throw new Error("set exactly one of org or repo");
    if (!customLabels(options.labels).length) throw new Error("labels need at least one custom label, such as freelane-pool");
    this.apiUrl = (options.apiUrl ?? "https://api.github.com").replace(/\/$/, "");
    this.fetchImpl = options.fetchImpl ?? (fetch as FetchLike);
    this.now = options.now ?? Date.now;
  }

  async jitConfig(): Promise<{ name: string; encodedJitConfig: string }> {
    const name = `${this.options.namePrefix ?? "freelane"}-${randomBytes(4).toString("hex")}`;
    const response = await this.request<{ encoded_jit_config?: string }>("POST", `${this.scopePath()}/actions/runners/generate-jitconfig`, await this.installationToken(), {
      name,
      runner_group_id: this.options.runnerGroupId ?? 1,
      labels: customLabels(this.options.labels),
      work_folder: "_work"
    });
    if (!response.encoded_jit_config) throw new Error("GitHub returned no encoded_jit_config");
    return { name, encodedJitConfig: response.encoded_jit_config };
  }

  private scopePath(): string {
    return this.options.org ? `orgs/${this.options.org}` : `repos/${this.options.repo}`;
  }

  private async installationToken(): Promise<string> {
    if (this.cached && this.cached.expiresAt - 5 * 60_000 > this.now()) return this.cached.token;
    const jwt = appJwt(this.options.appId, this.options.privateKey, this.now());
    const installation = await this.request<{ id: number }>("GET", `${this.scopePath()}/installation`, jwt);
    const access = await this.request<{ token: string; expires_at: string }>("POST", `app/installations/${installation.id}/access_tokens`, jwt);
    this.cached = { token: access.token, expiresAt: Date.parse(access.expires_at) };
    return access.token;
  }

  private async request<T>(method: string, path: string, token: string, body?: unknown): Promise<T> {
    const response = await this.fetchImpl(`${this.apiUrl}/${path}`, {
      method,
      headers: {
        Accept: "application/vnd.github+json",
        Authorization: `Bearer ${token}`,
        "Content-Type": "application/json",
        "User-Agent": "freelane-ci"
      },
      body: body === undefined ? undefined : JSON.stringify(body)
    });
    if (!response.ok) throw new Error(`GitHub API ${method} /${path} failed: ${response.status} ${response.statusText}`);
    return response.json() as Promise<T>;
  }
}

export function appJwt(appId: string, privateKey: string, nowMs: number): string {
  const now = Math.floor(nowMs / 1000);
  const encode = (value: unknown) => Buffer.from(JSON.stringify(value)).toString("base64url");
  const unsigned = `${encode({ alg: "RS256", typ: "JWT" })}.${encode({ iat: now - 60, exp: now + 540, iss: appId })}`;
  const signature = createSign("RSA-SHA256").update(unsigned).sign(privateKey).toString("base64url");
  return `${unsigned}.${signature}`;
}

export function customLabels(labels: string[]): string[] {
  return labels.filter((label) => !DEFAULT_LABELS.has(label.toLowerCase()));
}

/** POST /jitconfig with the bearer token returns {name, encoded_jit_config}. GET /healthz returns ok. */
export function startBroker(broker: JitBroker, token: string, port: number, log: (line: string) => void = console.log): Server {
  const expected = Buffer.from(`Bearer ${token}`);
  const server = createServer((request, response) => {
    void handle(request, response).catch((error: unknown) => {
      log(`jitconfig failed: ${error instanceof Error ? error.message : String(error)}`);
      send(response, 502, { error: "could not create runner config" });
    });
  });

  async function handle(request: IncomingMessage, response: ServerResponse): Promise<void> {
    if (request.method === "GET" && request.url === "/healthz") return send(response, 200, { ok: true });
    if (request.method !== "POST" || request.url !== "/jitconfig") return send(response, 404, { error: "not found" });
    const given = Buffer.from(request.headers.authorization ?? "");
    if (given.length !== expected.length || !timingSafeEqual(given, expected)) return send(response, 401, { error: "unauthorized" });
    const config = await broker.jitConfig();
    log(`issued runner ${config.name}`);
    send(response, 200, { name: config.name, encoded_jit_config: config.encodedJitConfig });
  }

  return server.listen(port);
}

/** Reads broker settings from FREELANE_* environment variables. */
export function brokerEnv(env: NodeJS.ProcessEnv = process.env): BrokerEnv {
  const required = (name: string) => {
    const value = env[name];
    if (!value) throw new Error(`missing ${name}`);
    return value;
  };
  return {
    token: required("FREELANE_BROKER_TOKEN"),
    port: Number(env.PORT ?? env.FREELANE_BROKER_PORT ?? 8080),
    options: {
      appId: required("FREELANE_APP_ID"),
      // Secret stores often flatten newlines; accept literal \n too.
      privateKey: required("FREELANE_APP_KEY").replace(/\\n/g, "\n"),
      org: env.FREELANE_ORG || undefined,
      repo: env.FREELANE_REPO || undefined,
      labels: required("FREELANE_LABELS").split(",").map((label) => label.trim()).filter(Boolean),
      runnerGroupId: env.FREELANE_RUNNER_GROUP_ID ? Number(env.FREELANE_RUNNER_GROUP_ID) : undefined,
      namePrefix: env.FREELANE_RUNNER_PREFIX || undefined,
      apiUrl: env.GITHUB_API_URL || undefined
    }
  };
}

function send(response: ServerResponse, status: number, body: unknown): void {
  response.writeHead(status, { "Content-Type": "application/json" });
  response.end(JSON.stringify(body));
}
