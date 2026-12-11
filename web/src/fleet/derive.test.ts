import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";
import {
  AgentSchema,
  type Fleet,
  FleetSchema,
  type Job,
  JobSchema,
  PoolSchema,
  Problem_Kind,
  ProblemSchema,
  Runner_State,
  RunnerSchema,
} from "../gen/freelane/v1/fleet_pb";
import {
  duration,
  githubRunUrl,
  jobState,
  jobVerdict,
  machinesVerdict,
  nowVerdict,
  phases,
} from "./derive";

const t0 = Date.UTC(2026, 11, 7, 9, 0, 0);
const at = (seconds: number) => timestampFromMs(t0 + seconds * 1000);

function job(fields: MessageInitShape<typeof JobSchema> = {}): Job {
  return create(JobSchema, {
    id: 1n,
    pool: "pool",
    repository: "my-org/api",
    name: "test",
    runId: 900n,
    queuedAt: at(0),
    assignedAt: at(2),
    ...fields,
  });
}

function fleet(fields: MessageInitShape<typeof FleetSchema> = {}): Fleet {
  return create(FleetSchema, {
    pools: [create(PoolSchema, { name: "pool", maxRunners: 4, arch: "amd64" })],
    agents: [create(AgentSchema, { id: "a1", name: "box", slots: 4, online: true })],
    ...fields,
  });
}

const busyRunner = (name: string, pool = "pool") =>
  create(RunnerSchema, { name, pool, agentId: "a1", state: Runner_State.BUSY });

describe("duration", () => {
  it.each([
    [0, "0s"],
    [41_400, "41s"],
    [192_000, "3m 12s"],
    [7_500_000, "2h 05m"],
  ])("formats %d ms as %s", (ms, want) => {
    expect(duration(ms)).toBe(want);
  });
});

describe("jobState", () => {
  it.each([
    [job(), "waiting"],
    [job({ startedAt: at(5) }), "running"],
    [job({ startedAt: at(5), finishedAt: at(60), result: "succeeded" }), "passed"],
    [job({ startedAt: at(5), finishedAt: at(60), result: "failed" }), "failed"],
    [job({ finishedAt: at(60), result: "canceled" }), "canceled"],
    [job({ finishedAt: at(60), result: "abandoned" }), "finished"],
  ])("reads %#", (j, want) => {
    expect(jobState(j)).toBe(want);
  });
});

describe("phases", () => {
  it("splits a finished job into its wait in GitHub, wait for a runner, and run", () => {
    const j = job({ startedAt: at(5), finishedAt: at(65) });
    expect(phases(j, t0 + 999_000)).toEqual([
      { label: "queued in github", ms: 2000 },
      { label: "waiting for a runner", ms: 3000 },
      { label: "running", ms: 60_000 },
    ]);
  });

  it("counts an unfinished phase up to now", () => {
    expect(phases(job(), t0 + 10_000)).toEqual([
      { label: "queued in github", ms: 2000 },
      { label: "waiting for a runner", ms: 8000 },
    ]);
  });
});

describe("githubRunUrl", () => {
  it("links the workflow run", () => {
    expect(githubRunUrl(job())).toBe("https://github.com/my-org/api/actions/runs/900");
  });

  it.each([
    ["a repository that is not owner/name", job({ repository: "../evil" })],
    ["a missing run", job({ runId: 0n })],
  ])("refuses %s", (_, j) => {
    expect(githubRunUrl(j)).toBeUndefined();
  });
});

describe("nowVerdict", () => {
  it("is quiet when nothing needs a person", () => {
    const v = nowVerdict(fleet(), t0);
    expect(v).toMatchObject({ tone: "ok", title: "all clear", tail: ". nothing needs you." });
  });

  it("counts problems", () => {
    const problems = [create(ProblemSchema, { kind: Problem_Kind.AT_CAPACITY })];
    expect(nowVerdict(fleet({ problems }), t0)).toMatchObject({
      tone: "attn",
      title: "1 needs you",
    });
  });

  it("sums up the pool with the longest wait", () => {
    const f = fleet({
      pools: [
        create(PoolSchema, { name: "pool", maxRunners: 4, waiting: 1 }),
        create(PoolSchema, { name: "large", maxRunners: 2 }),
      ],
      runners: [busyRunner("pool-a"), busyRunner("large-a", "large")],
      jobs: [job({ id: 2n, startedAt: at(3) }), job({ id: 3n, assignedAt: at(10) })],
    });
    expect(nowVerdict(f, t0 + 51_000).sub).toBe(
      "2 of 6 runners busy · 1 waiting · longest wait 41s",
    );
  });
});

describe("machinesVerdict", () => {
  it("warns when a pool is full", () => {
    const f = fleet({
      pools: [
        create(PoolSchema, { name: "pool", maxRunners: 2, waiting: 3 }),
        create(PoolSchema, { name: "large", maxRunners: 2 }),
      ],
      runners: [busyRunner("r1"), busyRunner("r2")],
    });
    expect(machinesVerdict(f)).toMatchObject({
      tone: "attn",
      title: "2 of 4 busy",
      tail: ". a pool is full.",
      sub: "2 pools · 1 of 1 agent online",
    });
  });

  it("asks for an agent when there is none", () => {
    expect(machinesVerdict(fleet({ agents: [] }))).toMatchObject({
      tone: "attn",
      title: "no agents",
    });
  });

  it("says how much room is left", () => {
    expect(machinesVerdict(fleet())).toMatchObject({
      tone: "ok",
      title: "0 of 4 busy",
      tail: ". idle.",
    });
  });
});

describe("jobVerdict", () => {
  it("blames nothing it cannot know when a job fails", () => {
    const j = job({ runner: "pool-a", startedAt: at(5), finishedAt: at(65), result: "failed" });
    expect(jobVerdict(j, fleet(), t0)).toEqual({
      tone: "attn",
      title: "failed",
      tail: " after 1m 00s",
      sub: "pool-a picked it up in 3s. the cause is in the job's log on github.",
    });
  });

  it("explains a wait on a full pool", () => {
    const f = fleet({
      pools: [create(PoolSchema, { name: "pool", maxRunners: 1 })],
      runners: [busyRunner("r1")],
    });
    expect(jobVerdict(job(), f, t0 + 12_000)).toMatchObject({
      tone: "attn",
      title: "waiting",
      tail: " for a runner · 10s",
      sub: "the pool is full. it starts when a runner frees up.",
    });
  });

  it("follows a running job", () => {
    const j = job({ runner: "pool-a", startedAt: at(5) });
    expect(jobVerdict(j, fleet(), t0 + 65_000)).toMatchObject({
      tone: "run",
      title: "running",
      tail: " on pool-a · 1m 00s",
    });
  });
});
