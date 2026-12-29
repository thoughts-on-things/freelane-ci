// A fake control plane for the browser tests: one fleet in protobuf JSON, sent as
// a Connect server stream.
import type { Page } from "@playwright/test";

const iso = (secondsAgo: number) => new Date(Date.now() - secondsAgo * 1000).toISOString();

// firstRunFleet is a control plane that has just started: a label, no machine, no job yet.
export function firstRunFleet() {
  return {
    pools: [
      { name: "linux-arm64", scope: "my-org", arch: "arm64", maxRunners: 2, listening: true },
    ],
    agents: [],
    runners: [],
    jobs: [],
    problems: [],
    now: iso(0),
  };
}

export function busyFleet() {
  return {
    pools: [
      {
        name: "linux",
        scope: "my-org",
        scaleSetId: "4",
        arch: "amd64",
        image: "ghcr.io/thoughts-on-things/freelane-runner:latest",
        maxRunners: 2,
        waiting: 1,
        listening: true,
      },
      {
        name: "arm",
        scope: "my-org",
        scaleSetId: "5",
        arch: "arm64",
        maxRunners: 2,
        listening: true,
      },
    ],
    agents: [
      {
        id: "a1",
        name: "homelab",
        arch: "amd64",
        slots: 2,
        pools: ["linux"],
        version: "v1.0.0",
        cache: true,
        online: true,
        lastSeenAt: iso(5),
        createdAt: iso(86400),
      },
      {
        id: "a2",
        name: "pi",
        arch: "arm64",
        slots: 1,
        pools: ["arm"],
        version: "v1.0.0",
        online: false,
        lastSeenAt: iso(900),
        createdAt: iso(86400),
      },
    ],
    runners: [
      {
        name: "linux-a1b2c3d4",
        pool: "linux",
        agentId: "a1",
        state: "STATE_BUSY",
        since: iso(255),
        jobId: "11",
      },
      {
        name: "linux-e5f6g7h8",
        pool: "linux",
        agentId: "a1",
        state: "STATE_BUSY",
        since: iso(92),
        jobId: "12",
      },
    ],
    jobs: [
      {
        id: "13",
        pool: "linux",
        repository: "my-org/web",
        workflow: "ci.yml",
        name: "e2e",
        runId: "7003",
        event: "pull_request",
        queuedAt: iso(44),
        assignedAt: iso(41),
      },
      {
        id: "12",
        pool: "linux",
        repository: "my-org/api",
        workflow: "ci.yml",
        name: "test",
        runId: "7002",
        event: "push",
        runner: "linux-e5f6g7h8",
        agentId: "a1",
        queuedAt: iso(100),
        assignedAt: iso(98),
        startedAt: iso(92),
      },
      {
        id: "11",
        pool: "linux",
        repository: "my-org/api",
        workflow: "release.yml",
        name: "build image",
        runId: "7001",
        event: "push",
        runner: "linux-a1b2c3d4",
        agentId: "a1",
        queuedAt: iso(262),
        assignedAt: iso(260),
        startedAt: iso(255),
      },
      {
        id: "10",
        pool: "linux",
        repository: "my-org/web",
        workflow: "ci.yml",
        name: "lint",
        runId: "7000",
        event: "push",
        runner: "linux-x9y8z7w6",
        agentId: "a1",
        queuedAt: iso(600),
        assignedAt: iso(598),
        startedAt: iso(594),
        finishedAt: iso(402),
        result: "failed",
      },
    ],
    problems: [
      {
        kind: "KIND_AT_CAPACITY",
        title: "linux is at its limit of 2 jobs at once",
        detail:
          "1 job waiting. Raise max_runners for linux in pools.yaml to run more at once, with enough machine slots to match.",
        since: iso(41),
        pool: "linux",
      },
    ],
    now: iso(0),
  };
}

// workstationFleet adds mona's laptop, running on battery, to the busy fleet.
export function workstationFleet() {
  const fleet = busyFleet();
  const pools: object[] = [...fleet.pools];
  const agents: object[] = [...fleet.agents];
  pools.push({
    name: "mona-macos26-arm64",
    scope: "my-org",
    arch: "arm64",
    maxRunners: 2,
    listening: true,
    owner: "mona",
  });
  agents.push({
    id: "w1",
    name: "octobook",
    arch: "arm64",
    slots: 2,
    pools: ["mona-macos26-arm64"],
    version: "v1.0.0",
    online: true,
    lastSeenAt: iso(5),
    createdAt: iso(3600),
    owner: "mona",
    away: "AWAY_ON_BATTERY",
  });
  return { ...fleet, pools, agents };
}

function frame(flags: number, json: unknown): Buffer {
  const body = Buffer.from(JSON.stringify(json));
  const head = Buffer.alloc(5);
  head.writeUInt8(flags, 0);
  head.writeUInt32BE(body.length, 1);
  return Buffer.concat([head, body]);
}

// serveFleet answers every Watch with one fleet, then ends the stream as a
// control plane restart would.
export async function serveFleet(page: Page, fleet: unknown) {
  await page.route("**/freelane.v1.FleetService/Watch", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/connect+json",
      body: Buffer.concat([frame(0, { fleet }), frame(2, {})]),
    }),
  );
}

// refuseSignIn answers every Watch as a control plane does for a signed-out viewer.
export async function refuseSignIn(page: Page) {
  await page.route("**/freelane.v1.FleetService/Watch", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/connect+json",
      body: frame(2, { error: { code: "unauthenticated", message: "sign in first" } }),
    }),
  );
}

// serveUnary answers one unary Connect call with a JSON body.
export async function serveUnary(page: Page, method: string, body: unknown) {
  await page.route(`**/freelane.v1.${method}`, (route) =>
    route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(body) }),
  );
}

// signIn answers the session call as the control plane does for a GitHub user.
export async function signIn(page: Page, admin: boolean, addWorkstations = false) {
  await serveUnary(page, "SessionService/GetSession", {
    login: admin ? "octocat" : "mona",
    signOutPath: "/auth/logout",
    admin,
    addWorkstations,
  });
}
