// A fake freelaned for the browser tests: one fleet in protobuf JSON, sent as
// a Connect server stream.
import type { Page } from "@playwright/test";

const iso = (secondsAgo: number) => new Date(Date.now() - secondsAgo * 1000).toISOString();

export function busyFleet() {
  return {
    pool: {
      name: "freelane-pool",
      scaleSetId: "4",
      scope: "my-org",
      minRunners: 0,
      maxRunners: 2,
      backend: "docker",
      settings: [
        { name: "FREELANE_ORG", value: "my-org", help: "where the scale set is registered" },
        {
          name: "FREELANE_SCALE_SET",
          value: "freelane-pool",
          help: "scale set name and runs-on label",
        },
        { name: "FREELANE_MAX_RUNNERS", value: "2", help: "most runners at once" },
        { name: "FREELANE_RUNNER_CPUS", value: "2", help: "cpu cap per runner" },
        { name: "FREELANE_RUNNER_NETWORK", value: "", help: "docker network runners join" },
      ],
    },
    runners: [
      { name: "freelane-pool-a1b2c3d4", busy: true, since: iso(260), jobId: "11" },
      { name: "freelane-pool-e5f6g7h8", busy: true, since: iso(95), jobId: "12" },
    ],
    jobs: [
      {
        id: "13",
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
        repository: "my-org/api",
        workflow: "ci.yml",
        name: "test",
        runId: "7002",
        event: "push",
        runner: "freelane-pool-e5f6g7h8",
        queuedAt: iso(100),
        assignedAt: iso(98),
        startedAt: iso(92),
      },
      {
        id: "11",
        repository: "my-org/api",
        workflow: "release.yml",
        name: "build image",
        runId: "7001",
        event: "push",
        runner: "freelane-pool-a1b2c3d4",
        queuedAt: iso(262),
        assignedAt: iso(260),
        startedAt: iso(255),
      },
      {
        id: "10",
        repository: "my-org/web",
        workflow: "ci.yml",
        name: "lint",
        runId: "7000",
        event: "push",
        runner: "freelane-pool-x9y8z7w6",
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
        title: "pool is full",
        detail:
          "1 job waiting while all 2 runners are busy. Raise FREELANE_MAX_RUNNERS to run more at once.",
        since: iso(41),
      },
    ],
    busyPerMinute: Array.from({ length: 60 }, (_, i) => (i < 20 ? 0 : i < 45 ? 1 : 2)),
    waiting: 1,
    startedAt: iso(3600),
    now: iso(0),
  };
}

function frame(flags: number, json: unknown): Buffer {
  const body = Buffer.from(JSON.stringify(json));
  const head = Buffer.alloc(5);
  head.writeUInt8(flags, 0);
  head.writeUInt32BE(body.length, 1);
  return Buffer.concat([head, body]);
}

// serveFleet answers every Watch with one fleet, then ends the stream as a
// daemon restart would.
export async function serveFleet(page: Page, fleet: unknown) {
  await page.route("**/freelane.v1.FleetService/Watch", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/connect+json",
      body: Buffer.concat([frame(0, { fleet }), frame(2, {})]),
    }),
  );
}
