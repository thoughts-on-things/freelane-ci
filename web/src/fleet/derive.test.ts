import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";
import { Away } from "../gen/freelane/v1/agent_pb";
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
  agentCommand,
  availability,
  busyByHour,
  duration,
  githubRunUrl,
  installCommands,
  inventory,
  jobState,
  jobVerdict,
  lanes,
  machinesFor,
  machinesVerdict,
  mayManage,
  mergeJobs,
  nowVerdict,
  pauseUntil,
  phases,
  rangeStats,
  remedy,
  setup,
  slots,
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
    agents: [
      create(AgentSchema, {
        id: "a1",
        name: "box",
        arch: "amd64",
        slots: 2,
        online: true,
        pools: ["pool"],
      }),
    ],
    ...fields,
  });
}

const busyRunner = (name: string, pool = "pool", jobId = 0n) =>
  create(RunnerSchema, { name, pool, agentId: "a1", state: Runner_State.BUSY, jobId });

const minute = 60_000;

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
    [job({ finishedAt: at(60), result: "refused" }), "refused"],
    [job({ finishedAt: at(60), result: "abandoned" }), "finished"],
  ])("reads %#", (j, want) => {
    expect(jobState(j)).toBe(want);
  });
});

describe("phases", () => {
  it("splits a finished job into its wait on GitHub, wait for a machine, and run", () => {
    const j = job({ startedAt: at(5), finishedAt: at(65) });
    expect(phases(j, t0 + 999_000)).toEqual([
      { label: "Queued on GitHub", ms: 2000 },
      { label: "Waiting for a machine", ms: 3000 },
      { label: "Running", ms: 60_000 },
    ]);
  });

  it("counts an unfinished phase up to now", () => {
    expect(phases(job(), t0 + 10_000)).toEqual([
      { label: "Queued on GitHub", ms: 2000 },
      { label: "Waiting for a machine", ms: 8000 },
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
  it("is quiet when nothing runs", () => {
    expect(nowVerdict(fleet(), t0)).toEqual({
      tone: "ok",
      label: "All clear",
      title: "All quiet",
      sub: "0 of 2 slots busy on 1 machine.",
    });
  });

  it("leads with the longest wait when something needs a person", () => {
    const problems = [create(ProblemSchema, { kind: Problem_Kind.NO_AGENT, title: "No machine" })];
    const f = fleet({ problems, jobs: [job({ assignedAt: at(10) })] });
    expect(nowVerdict(f, t0 + 51_000)).toMatchObject({
      tone: "attn",
      title: "A job has waited 41s for a machine",
      sub: "0 of 2 slots busy on 1 machine.",
    });
  });

  it("names a lone problem without waiting jobs", () => {
    const problems = [create(ProblemSchema, { title: "box is offline" })];
    expect(nowVerdict(fleet({ problems }), t0).title).toBe("box is offline");
  });

  it("counts running jobs", () => {
    const f = fleet({ runners: [busyRunner("r1")], jobs: [job({ startedAt: at(3) })] });
    expect(nowVerdict(f, t0)).toMatchObject({ tone: "run", title: "1 job running" });
  });
});

describe("machinesVerdict", () => {
  it("names the labels no machine runs", () => {
    const f = fleet({
      pools: [
        create(PoolSchema, { name: "pool", maxRunners: 2, arch: "amd64" }),
        create(PoolSchema, { name: "arm", maxRunners: 2, waiting: 1 }),
      ],
    });
    expect(machinesVerdict(f)).toEqual({
      tone: "attn",
      label: "Machines",
      title: "1 machine, 2 job slots",
      sub: "Nothing runs arm jobs yet.",
    });
  });

  it("asks for a machine when there is none", () => {
    expect(machinesVerdict(fleet({ agents: [] }))).toMatchObject({
      tone: "attn",
      title: "No machines yet",
    });
  });
});

describe("jobVerdict", () => {
  it("puts a failure on the job when it got a machine quickly", () => {
    const j = job({ agentId: "a1", startedAt: at(5), finishedAt: at(65), result: "failed" });
    expect(jobVerdict(j, fleet(), t0)).toEqual({
      tone: "attn",
      label: "Failed",
      title: "Failed after 1m 00s",
      sub: "It got a machine in 3s, so the cause is in the job. Its log is on GitHub.",
    });
  });

  it("blames Freelane when no machine runs the label", () => {
    expect(jobVerdict(job(), fleet({ agents: [] }), t0 + 12_000)).toMatchObject({
      tone: "attn",
      title: "Held up by Freelane, not your code",
      sub: "It has waited 10s because no machine runs pool jobs.",
    });
  });

  it("explains a wait for a free slot", () => {
    const f = fleet({ runners: [busyRunner("r1"), busyRunner("r2")] });
    expect(jobVerdict(job(), f, t0 + 12_000)).toMatchObject({ title: "Waiting for a free slot" });
  });

  it("names the machine a job runs on", () => {
    const j = job({ agentId: "a1", startedAt: at(5) });
    expect(jobVerdict(j, fleet(), t0 + 65_000).title).toBe("Running on box for 1m 00s");
  });
});

it("excludes a machine if the label now requires a different architecture", () => {
  const f = fleet({ pools: [create(PoolSchema, { name: "pool", arch: "arm64" })] });
  expect(machinesFor(f, "pool")).toEqual([]);
});

describe("slots", () => {
  it("keeps a slot occupied until the agent removes the container", () => {
    const runner = create(RunnerSchema, {
      name: "finishing",
      agentId: "a1",
      state: Runner_State.REMOVING,
    });
    const f = fleet({ runners: [runner] });
    expect(inventory(f)[0]?.bays).toEqual([{ kind: "removing", runner }, { kind: "free" }]);
  });

  it("fills a machine's slots with its runners, busy first", () => {
    const f = fleet({
      runners: [
        create(RunnerSchema, { name: "idle", agentId: "a1", state: Runner_State.IDLE }),
        busyRunner("r1", "pool", 1n),
      ],
      jobs: [job({ startedAt: at(3) })],
    });
    const agent = f.agents[0];
    if (!agent) throw new Error("no agent");
    expect(slots(f, agent).map((s) => [s.kind, s.job?.name])).toEqual([
      ["busy", "test"],
      ["ready", undefined],
    ]);
    expect(slots(fleet(), agent).map((s) => s.kind)).toEqual(["free", "free"]);
  });
});

describe("remedy", () => {
  it("offers a machine of the label's arch when none runs it", () => {
    const f = fleet({ agents: [], pools: [create(PoolSchema, { name: "arm", arch: "arm64" })] });
    const p = create(ProblemSchema, { kind: Problem_Kind.NO_AGENT, pool: "arm" });
    expect(remedy(p, f)).toEqual({
      kind: "add-machine",
      label: "Add an arm64 machine",
      pool: "arm",
    });
  });

  it("points an away workstation at Machines, not at adding one", () => {
    const pool = create(PoolSchema, { name: "mona-macos26-arm64", arch: "arm64", owner: "mona" });
    const p = create(ProblemSchema, { kind: Problem_Kind.NO_AGENT, pool: pool.name });
    expect(remedy(p, fleet({ agents: [], pools: [pool] }))).toEqual({
      kind: "machines",
      label: "See workstations",
    });
  });

  it("opens a slow job", () => {
    const p = create(ProblemSchema, { kind: Problem_Kind.SLOW_START, jobId: 7n });
    expect(remedy(p, fleet())).toMatchObject({ kind: "open-job", jobId: 7n });
  });
});

describe("setup", () => {
  it("ticks off what is done and leaves the machine for last", () => {
    const f = fleet({ agents: [], pools: [create(PoolSchema, { name: "pool", listening: true })] });
    expect(setup(f).map((s) => s.done)).toEqual([true, true, true, false, false]);
  });
});

describe("mergeJobs", () => {
  it("keeps the live copy and sorts newest first", () => {
    const old = job({ id: 1n, name: "old" });
    const live = job({ id: 1n, name: "live" });
    expect(mergeJobs([old, job({ id: 2n })], [live]).map((j) => [j.id, j.name])).toEqual([
      [2n, "test"],
      [1n, "live"],
    ]);
  });
});

describe("lanes", () => {
  it("packs a machine's jobs into its slots and adds a lane for waiting jobs", () => {
    const f = fleet();
    const jobs = [
      job({ id: 1n, agentId: "a1", startedAt: at(0), finishedAt: at(60) }),
      job({ id: 2n, agentId: "a1", startedAt: at(30), finishedAt: at(90) }),
      job({ id: 3n, agentId: "a1", startedAt: at(70), finishedAt: at(80) }),
      job({ id: 4n }),
    ];
    const result = lanes(jobs, f, t0, t0 + 2 * minute);
    expect(result.map((l) => [l.title, l.sub, l.bars.map((b) => b.job.id)])).toEqual([
      ["box", "slot 1", [1n, 3n]],
      ["box", "slot 2", [2n]],
      ["pool", "waiting for a slot", [4n]],
    ]);
  });

  it("leaves out jobs that ended before the range", () => {
    const old = job({ agentId: "a1", startedAt: at(0), finishedAt: at(10) });
    expect(lanes([old], fleet(), t0 + minute, t0 + 2 * minute)[0]?.bars).toEqual([]);
  });
});

describe("rangeStats", () => {
  it("counts results, the typical wait and how busy the slots were", () => {
    const jobs = [
      job({ id: 1n, agentId: "a1", startedAt: at(3), finishedAt: at(63), result: "succeeded" }),
      job({ id: 2n, agentId: "a1", startedAt: at(12), finishedAt: at(72), result: "failed" }),
    ];
    expect(rangeStats(jobs, fleet(), t0, t0 + 2 * minute)).toEqual({
      total: 2,
      passed: 1,
      failed: 1,
      live: 0,
      typicalWait: 10_000,
      busyShare: 0.5,
    });
  });
});

describe("busyByHour", () => {
  it("shares each hour's slot time out", () => {
    const agent = fleet().agents[0];
    if (!agent) throw new Error("no agent");
    const run = job({ agentId: "a1", startedAt: at(0), finishedAt: at(3600) });
    expect(busyByHour([run], agent, t0 + 2 * 3_600_000, 2).map((h) => h.share)).toEqual([0.5, 0]);
  });
});

describe("agentCommand", () => {
  it("writes the docker run line, leaving unknowns as placeholders", () => {
    const line = agentCommand({
      serverUrl: "",
      token: "fle_1",
      pools: ["a", "b"],
      slots: 2,
      image: "",
    });
    expect(line).toContain("FREELANE_SERVER_URL=<agent address>");
    expect(line).toContain("FREELANE_ENROLLMENT_TOKEN=fle_1");
    expect(line).toContain("FREELANE_POOLS=a,b -e FREELANE_SLOTS=2");
    expect(line).toContain("freelane-agent:<version>");
  });
});

it("times a job from the available timestamps when GitHub skips a phase", () => {
  const running = job({ assignedAt: undefined, startedAt: at(10), agentId: "a1" });
  expect(phases(running, t0 + 70_000)).toEqual([
    { label: "Queued", ms: 10_000 },
    { label: "Running", ms: 60_000 },
  ]);
  expect(jobVerdict(running, fleet(), t0 + 70_000).sub).toBe("Queued for 10s before starting.");
  expect(jobVerdict(running, fleet(), t0 + 70_000).title).toBe("Running on box for 1m 00s");
});

it("reports waiting jobs even when there are no running jobs or problems", () => {
  expect(nowVerdict(fleet({ jobs: [job()] }), t0 + 5_000).title).toBe("1 job waiting");
});

describe("workstations", () => {
  const mine = create(AgentSchema, { id: "w", name: "octobook", online: true, owner: "OctoCat" });

  it("lets admins manage any machine and people their own workstations", () => {
    const server = create(AgentSchema, { id: "s", name: "box", online: true });
    expect(mayManage(mine, "octocat", false)).toBe(true);
    expect(mayManage(mine, "hubot", false)).toBe(false);
    expect(mayManage(server, "octocat", false)).toBe(false);
    expect(mayManage(server, "hubot", true)).toBe(true);
    expect(mayManage(mine, undefined, false)).toBe(false);
  });

  it.each([
    ["takes jobs", {}, "ok", "Takes jobs"],
    ["on battery", { away: Away.ON_BATTERY }, "attn", "On battery · takes jobs once plugged in"],
    ["in use", { away: Away.IN_USE }, "attn", "In use · takes jobs once idle"],
    [
      "paused for a while",
      { pausedUntil: timestampFromMs(pauseUntil(t0, 2)) },
      "attn",
      "Paused until",
    ],
    [
      "paused until resumed",
      { pausedUntil: timestampFromMs(pauseUntil(t0)) },
      "attn",
      "Paused until resumed",
    ],
    ["past a pause", { pausedUntil: timestampFromMs(t0 - 1000) }, "ok", "Takes jobs"],
  ] as const)("reads a workstation that %s", (_, fields, tone, text) => {
    const got = availability(create(AgentSchema, { ...mine, ...fields }), t0);
    expect(got.tone).toBe(tone);
    expect(got.text).toContain(text);
  });

  it("writes the install commands", () => {
    expect(installCommands("https://agents.example.com")).toEqual({
      unix: "curl -fsSL https://agents.example.com/agent/install.sh | sh",
      windows: "irm https://agents.example.com/agent/install.ps1 | iex",
    });
  });
});
