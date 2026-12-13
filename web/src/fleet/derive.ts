// Pure readings of the fleet: what each screen says and draws, so components only lay it out.

import { create } from "@bufbuild/protobuf";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { timestampMs } from "@bufbuild/protobuf/wkt";
import { Away } from "../gen/freelane/v1/agent_pb";
import {
  type Agent,
  AgentSchema,
  type Fleet,
  type Job,
  type Pool,
  type Problem,
  Problem_Kind,
  type Runner,
  Runner_State,
} from "../gen/freelane/v1/fleet_pb";

export type Tone = "ok" | "attn" | "run";

// Verdict answers a screen's one question: a short label, a sentence, and what it rests on.
export interface Verdict {
  tone: Tone;
  label: string;
  title: string;
  sub: string;
}

export type JobState =
  | "waiting"
  | "running"
  | "passed"
  | "failed"
  | "canceled"
  | "refused"
  | "finished";

export const ms = (t: Timestamp | undefined): number | undefined =>
  t ? timestampMs(t) : undefined;

export function duration(milliseconds: number): string {
  const s = Math.max(0, Math.round(milliseconds / 1000));
  if (s < 60) return `${s}s`;
  const pad = (n: number) => String(n).padStart(2, "0");
  if (s < 3600) return `${Math.floor(s / 60)}m ${pad(s % 60)}s`;
  return `${Math.floor(s / 3600)}h ${pad(Math.floor(s / 60) % 60)}m`;
}

export function count(n: number, noun: string): string {
  return `${n} ${noun}${n === 1 ? "" : "s"}`;
}

export function jobState(job: Job): JobState {
  if (job.finishedAt) {
    switch (job.result.toLowerCase()) {
      case "succeeded":
        return "passed";
      case "failed":
        return "failed";
      case "canceled":
      case "cancelled":
        return "canceled";
      // A workstation turned it down as not its owner's own.
      case "refused":
        return "refused";
      default:
        return "finished";
    }
  }
  return job.startedAt ? "running" : "waiting";
}

export const isLive = (job: Job) => !job.finishedAt;

export const jobTitle = (job: Job) => `${job.repository} · ${job.name}`;

// waitStart is when a job began waiting on Freelane rather than on GitHub.
export const waitStart = (job: Job) => ms(job.assignedAt) ?? ms(job.queuedAt);

export interface Phase {
  label: string;
  ms: number;
}

// phases splits a job's time so a slow machine and a slow job look different.
export function phases(job: Job, now: number): Phase[] {
  const marks: [string, number | undefined][] = [
    [job.assignedAt ? "Queued on GitHub" : "Queued", ms(job.queuedAt)],
    ["Waiting for a machine", ms(job.assignedAt)],
    ["Running", ms(job.startedAt)],
  ];
  const result: Phase[] = [];
  const end = ms(job.finishedAt) ?? now;
  marks.forEach(([label, from], i) => {
    if (from === undefined) return;
    const next = marks.slice(i + 1).find(([, t]) => t !== undefined)?.[1];
    result.push({ label, ms: Math.max(0, (next ?? end) - from) });
  });
  return result;
}

const repository = /^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/;

// githubRunUrl only links what it can check, since job fields come from GitHub payloads.
export function githubRunUrl(job: Job): string | undefined {
  if (!repository.test(job.repository) || job.repository.includes("..") || job.runId <= 0n) {
    return undefined;
  }
  return `https://github.com/${job.repository}/actions/runs/${job.runId}`;
}

const inPool = (pool?: string) => (item: { pool: string }) =>
  pool === undefined || item.pool === pool;

// busy counts runners running a job, in one pool or all of them.
export function busy(fleet: Fleet, pool?: string): number {
  return fleet.runners.filter((r) => r.state === Runner_State.BUSY && inPool(pool)(r)).length;
}

// capacity is how many jobs may run at once: what the pools allow, within the machines' slots.
export function capacity(fleet: Fleet, pool?: string): number {
  return fleet.pools
    .filter((p) => inPool(pool)({ pool: p.name }))
    .reduce((n, p) => n + Math.min(p.maxRunners, slotsFor(fleet, p.name)), 0);
}

function slotsFor(fleet: Fleet, pool: string): number {
  return machinesFor(fleet, pool).reduce((n, a) => n + a.slots, 0);
}

export function waitingJobs(fleet: Fleet, pool?: string): Job[] {
  return fleet.jobs.filter((j) => jobState(j) === "waiting" && inPool(pool)(j));
}

export function isFull(fleet: Fleet, pool: string): boolean {
  return busy(fleet, pool) >= capacity(fleet, pool);
}

// machinesFor lists the online machines that run a label's jobs.
export function machinesFor(fleet: Fleet, pool: string): Agent[] {
  const label = fleet.pools.find((p) => p.name === pool);
  if (!label) return [];
  return fleet.agents.filter((a) => a.online && a.arch === label.arch && a.pools.includes(pool));
}

export const totalSlots = (fleet: Fleet) =>
  fleet.agents.filter((a) => a.online).reduce((n, a) => n + a.slots, 0);

export const agentName = (fleet: Fleet, id: string) => fleet.agents.find((a) => a.id === id)?.name;

export type SlotKind = "busy" | "starting" | "ready" | "removing" | "free";

export interface Slot {
  kind: SlotKind;
  runner?: Runner;
  job?: Job;
}

const slotOrder: Record<SlotKind, number> = {
  busy: 0,
  starting: 1,
  ready: 2,
  removing: 3,
  free: 4,
};

// slots draws a machine's capacity: each runner holds a slot, and the rest are free.
export function slots(fleet: Fleet, agent: Agent): Slot[] {
  return machineSlots(
    agent,
    fleet.runners.filter((r) => r.agentId === agent.id),
    new Map(fleet.jobs.map((j) => [j.id, j])),
  );
}

// Index each snapshot once instead of scanning every job and runner per machine.
export function inventory(fleet: Fleet) {
  const jobs = new Map(fleet.jobs.map((j) => [j.id, j]));
  const runners = new Map<string, Runner[]>();
  for (const runner of fleet.runners) {
    const group = runners.get(runner.agentId);
    if (group) group.push(runner);
    else runners.set(runner.agentId, [runner]);
  }
  return fleet.agents.map((agent) => ({
    agent,
    bays: machineSlots(agent, runners.get(agent.id) ?? [], jobs),
  }));
}

function machineSlots(agent: Agent, runners: Runner[], jobs: Map<bigint, Job>): Slot[] {
  const held = runners.map((runner): Slot => {
    if (runner.state === Runner_State.REMOVING) return { kind: "removing", runner };
    if (runner.state === Runner_State.BUSY) {
      return { kind: "busy", runner, job: jobs.get(runner.jobId) };
    }
    return { kind: runner.state === Runner_State.IDLE ? "ready" : "starting", runner };
  });
  held.sort((a, b) => slotOrder[a.kind] - slotOrder[b.kind]);
  const free = Math.max(0, agent.slots - held.length);
  return [...held, ...Array.from({ length: free }, (): Slot => ({ kind: "free" }))];
}

function slotsSummary(fleet: Fleet): string {
  const machines = fleet.agents.filter((a) => a.online).length;
  if (machines === 0) return "No machine is online.";
  return `${busy(fleet)} of ${count(totalSlots(fleet), "slot")} busy on ${count(machines, "machine")}.`;
}

export function nowVerdict(fleet: Fleet, now: number): Verdict {
  const waiting = waitingJobs(fleet);
  const problems = fleet.problems.length;
  if (problems > 0 && waiting.length > 0) {
    const wait = waiting.reduce(
      (longest, job) => Math.max(longest, now - (waitStart(job) ?? now)),
      0,
    );
    return {
      tone: "attn",
      label: "Needs attention",
      title:
        waiting.length === 1
          ? `A job has waited ${duration(wait)} for a machine`
          : `${waiting.length} jobs are waiting, the longest for ${duration(wait)}`,
      sub: slotsSummary(fleet),
    };
  }
  if (problems > 0) {
    return {
      tone: "attn",
      label: "Needs attention",
      title: problems === 1 ? (fleet.problems[0]?.title ?? "") : `${problems} things need you`,
      sub: slotsSummary(fleet),
    };
  }
  const running = fleet.jobs.filter((j) => jobState(j) === "running").length;
  if (running > 0) {
    return {
      tone: "run",
      label: "All clear",
      title: `${count(running, "job")} running`,
      sub: `${slotsSummary(fleet)} ${waiting.length ? `${waiting.length} starting.` : "Nothing waiting."}`,
    };
  }
  if (waiting.length) {
    return {
      tone: "run",
      label: "Queued",
      title: `${count(waiting.length, "job")} waiting`,
      sub: slotsSummary(fleet),
    };
  }
  return { tone: "ok", label: "All clear", title: "All quiet", sub: slotsSummary(fleet) };
}

export function machinesVerdict(fleet: Fleet): Verdict {
  const unserved = fleet.pools.filter((p) => machinesFor(fleet, p.name).length === 0);
  const tone: Tone = unserved.some((p) => p.waiting > 0) ? "attn" : "ok";
  const missing = unserved.length
    ? `Nothing runs ${unserved.map((p) => p.name).join(", ")} jobs yet.`
    : "Every label has a machine.";
  if (fleet.agents.length === 0) {
    return {
      tone: "attn",
      label: "Machines",
      title: "No machines yet",
      sub: "Add a machine, any Linux computer with Docker, to start running jobs.",
    };
  }
  const offline = fleet.agents.filter((a) => !a.online).length;
  return {
    tone: offline ? "attn" : tone,
    label: "Machines",
    title: `${count(fleet.agents.length, "machine")}, ${count(totalSlots(fleet), "job slot")}`,
    sub: [offline ? `${offline} offline.` : "", missing].filter(Boolean).join(" "),
  };
}

export function jobVerdict(job: Job, fleet: Fleet, now: number): Verdict {
  const end = ms(job.finishedAt) ?? now;
  const start = ms(job.startedAt) ?? end;
  const waited = duration(start - (waitStart(job) ?? start));
  const ran = duration(end - start);
  const queue = job.queuedAt ? `Queued for ${waited} before starting.` : "Queue time unavailable.";
  const machine = agentName(fleet, job.agentId) ?? job.runner;
  const where = machine ? ` on ${machine}` : "";
  switch (jobState(job)) {
    case "waiting": {
      if (machinesFor(fleet, job.pool).length === 0) {
        return {
          tone: "attn",
          label: "Waiting for a machine",
          title: "Held up by Freelane, not your code",
          sub: `It has waited ${waited} because no machine runs ${job.pool} jobs.`,
        };
      }
      if (isFull(fleet, job.pool)) {
        return {
          tone: "attn",
          label: "Waiting for a machine",
          title: "Waiting for a free slot",
          sub: `It has waited ${waited} because every ${job.pool} slot is busy. It starts when one frees up.`,
        };
      }
      return {
        tone: "run",
        label: "Starting",
        title: "A machine is starting it",
        sub: `It has waited ${waited} so far.`,
      };
    }
    case "running":
      return {
        tone: "run",
        label: "Running",
        title: `Running${where} for ${ran}`,
        sub: job.assignedAt ? `It waited ${waited} for a machine.` : queue,
      };
    case "passed":
      return {
        tone: "ok",
        label: "Passed",
        title: `Passed in ${ran}`,
        sub: job.assignedAt ? `It waited ${waited} for a machine, then ran${where}.` : queue,
      };
    case "failed":
      return {
        tone: "attn",
        label: "Failed",
        title: `Failed after ${ran}`,
        sub:
          job.assignedAt && job.startedAt
            ? `It got a machine in ${waited}, so the cause is in the job. Its log is on GitHub.`
            : "Check the job log on GitHub.",
      };
    case "refused":
      return {
        tone: "attn",
        label: "Refused",
        title: "Not its workstation owner's job",
        sub: "Workstations take only their owner's own pushes and pull requests, so it never reached the computer. It stays queued on GitHub: cancel it there, and run it elsewhere.",
      };
    case "canceled":
      return {
        tone: "ok",
        label: "Canceled",
        title: "Canceled",
        sub: "It was canceled on GitHub.",
      };
    default:
      return { tone: "ok", label: "Finished", title: `Finished: ${job.result}`, sub: "" };
  }
}

// Remedy is the one thing to do about a problem.
export type Remedy =
  | { kind: "add-machine"; label: string; pool: string }
  | { kind: "open-job"; label: string; jobId: bigint }
  | { kind: "machines"; label: string }
  | { kind: "docs"; label: string; href: string };

const troubleshooting =
  "https://github.com/thoughts-on-things/freelane-ci/blob/main/docs/dashboard.md#problems";

export function remedy(problem: Problem, fleet: Fleet): Remedy {
  const pool = fleet.pools.find((p) => p.name === problem.pool);
  // A workstation that's away comes back by itself; no one adds a machine for it.
  if (pool?.owner) return { kind: "machines", label: "See workstations" };
  switch (problem.kind) {
    case Problem_Kind.NO_AGENT:
      return {
        kind: "add-machine",
        label:
          pool && machinesFor(fleet, pool.name).length === 0
            ? `Add an ${pool.arch} machine`
            : "Add a machine",
        pool: problem.pool,
      };
    case Problem_Kind.SLOW_START:
      return { kind: "open-job", label: "Open the job", jobId: problem.jobId };
    case Problem_Kind.NOT_LISTENING:
      return { kind: "docs", label: "What to check", href: troubleshooting };
    default:
      return { kind: "machines", label: "See machines" };
  }
}

export interface SetupStep {
  kind: "control-plane" | "labels" | "github" | "machine" | "workflow";
  title: string;
  detail: string;
  done: boolean;
}

// setup is the first-run checklist, while no job has reached the control plane yet.
export function setup(fleet: Fleet, agent?: Agent): SetupStep[] {
  const listening = fleet.pools.length > 0 && fleet.pools.every((p) => p.listening);
  const names = fleet.pools.map((p) => p.name).join(", ");
  return [
    {
      kind: "control-plane",
      title: "Control plane is running",
      detail: "The dashboard is connected to it.",
      done: true,
    },
    {
      kind: "labels",
      title: fleet.pools.length ? `${count(fleet.pools.length, "label")} loaded` : "Add a label",
      detail: fleet.pools.length
        ? names
        : "Define the labels your workflows use in the control plane's pools.yaml.",
      done: fleet.pools.length > 0,
    },
    {
      kind: "github",
      title: "GitHub App is connected",
      detail: listening
        ? "GitHub sends jobs for every label."
        : "Waiting for GitHub. The control plane's logs say why if this doesn't turn green.",
      done: listening,
    },
    {
      kind: "machine",
      title: agent ? `${agent.name} is connected` : "Add a machine to run jobs",
      detail: agent
        ? "It runs each job in a fresh container."
        : "Any Linux computer with Docker. It runs the small Freelane agent, which only dials out.",
      done: !!agent,
    },
    {
      kind: "workflow",
      title: "Point a workflow at it",
      detail: "Use a label in runs-on, and the job shows up here.",
      done: fleet.jobs.length > 0,
    },
  ];
}

export const isFirstRun = (fleet: Fleet) => fleet.jobs.length === 0;

// mergeJobs adds history to the live jobs; the live copy of a job wins.
export function mergeJobs(history: Job[], live: Job[]): Job[] {
  const byId = new Map(history.map((j) => [j.id, j]));
  for (const j of live) byId.set(j.id, j);
  return [...byId.values()].sort((a, b) => (a.id < b.id ? 1 : -1));
}

export interface Bar {
  job: Job;
  // Waiting for a machine, then running, in milliseconds; start is undefined while waiting.
  waitFrom: number;
  start?: number;
  end: number;
  state: JobState;
}

export interface Lane {
  key: string;
  title: string;
  sub: string;
  waiting?: boolean;
  bars: Bar[];
}

function bar(job: Job, now: number): Bar {
  const start = ms(job.startedAt);
  return {
    job,
    waitFrom: waitStart(job) ?? start ?? now,
    start,
    end: ms(job.finishedAt) ?? now,
    state: jobState(job),
  };
}

// lanes lays a time range's jobs out one lane per machine slot, packing each
// machine's jobs into the fewest lanes, and one lane per label with jobs still waiting.
export function lanes(jobs: Job[], fleet: Fleet, from: number, now: number): Lane[] {
  const seen = jobs.filter((j) => (ms(j.finishedAt) ?? now) >= from);
  const result: Lane[] = [];
  const machines = new Map<string, Bar[]>();
  for (const job of seen) {
    if (!job.startedAt) continue;
    const list = machines.get(job.agentId) ?? [];
    list.push(bar(job, now));
    machines.set(job.agentId, list);
  }
  const agents = [...fleet.agents];
  for (const id of machines.keys()) {
    if (!agents.some((a) => a.id === id)) {
      agents.push(create(AgentSchema, { id, name: "removed machine" }));
    }
  }
  for (const agent of agents) {
    const packed: Bar[][] = [];
    const bars = (machines.get(agent.id) ?? []).sort((a, b) => (a.start ?? 0) - (b.start ?? 0));
    for (const b of bars) {
      const free = packed.find((l) => (l.at(-1)?.end ?? 0) <= (b.start ?? 0));
      if (free) free.push(b);
      else packed.push([b]);
    }
    while (packed.length < agent.slots) packed.push([]);
    packed.forEach((laneBars, i) => {
      result.push({
        key: `${agent.id}-${i}`,
        title: agent.name,
        sub: `slot ${i + 1}`,
        bars: laneBars,
      });
    });
  }
  for (const pool of fleet.pools) {
    const waiting = seen.filter((j) => j.pool === pool.name && !j.startedAt && !j.finishedAt);
    if (waiting.length === 0) continue;
    result.push({
      key: `waiting-${pool.name}`,
      title: pool.name,
      sub: machinesFor(fleet, pool.name).length ? "waiting for a slot" : "waiting, no machine",
      waiting: true,
      bars: waiting.map((j) => bar(j, now)),
    });
  }
  return result;
}

const overlap = (a0: number, a1: number, b0: number, b1: number) =>
  Math.max(0, Math.min(a1, b1) - Math.max(a0, b0));

export interface RangeStats {
  total: number;
  passed: number;
  failed: number;
  live: number;
  // Median time from waiting to running, of jobs that started; undefined when none did.
  typicalWait?: number;
  // Share of the online machines' slot time spent running jobs, 0 to 1.
  busyShare: number;
}

export function rangeStats(jobs: Job[], fleet: Fleet, from: number, now: number): RangeStats {
  const seen = jobs.filter((j) => (ms(j.finishedAt) ?? now) >= from);
  const states = seen.map(jobState);
  const waits = seen
    .map((j) => bar(j, now))
    .filter((b) => b.start !== undefined && b.start >= from)
    .map((b) => (b.start ?? 0) - b.waitFrom)
    .sort((a, b) => a - b);
  const running = seen
    .map((j) => bar(j, now))
    .reduce((n, b) => n + (b.start === undefined ? 0 : overlap(b.start, b.end, from, now)), 0);
  const slotTime = totalSlots(fleet) * (now - from);
  return {
    total: seen.length,
    passed: states.filter((s) => s === "passed").length,
    failed: states.filter((s) => s === "failed").length,
    live: states.filter((s) => s === "running" || s === "waiting").length,
    typicalWait: waits.length ? waits[Math.floor(waits.length / 2)] : undefined,
    busyShare: slotTime > 0 ? Math.min(1, running / slotTime) : 0,
  };
}

const hour = 3_600_000;

export interface HourShare {
  from: number;
  share: number;
}

// busyByHour is a machine's share of slot time spent running jobs, per hour, oldest first.
export function busyByHour(jobs: Job[], agent: Agent, now: number, hours = 24): HourShare[] {
  const runs = jobs.filter((j) => j.agentId === agent.id && j.startedAt).map((j) => bar(j, now));
  return Array.from({ length: hours }, (_, i) => {
    const from = now - (hours - i) * hour;
    const used = runs.reduce((n, b) => n + overlap(b.start ?? 0, b.end, from, from + hour), 0);
    return { from, share: agent.slots ? Math.min(1, used / (agent.slots * hour)) : 0 };
  });
}

export function poolResources(pool: Pool) {
  return { cpu: Number(pool.nanoCpus) / 1e9, memory: Number(pool.memoryBytes) / 2 ** 30 };
}

export const poolArch = (pools: Pool[], names: string[]) => [
  ...new Set(pools.filter((p) => names.includes(p.name)).map((p) => p.arch)),
];

export const clock = (t: number | undefined) =>
  t === undefined ? "" : new Date(t).toTimeString().slice(0, 5);

export interface AgentCommand {
  serverUrl: string;
  token: string;
  pools: string[];
  slots: number;
  image: string;
}

// agentCommand is the one command that starts an agent on a new machine. Blanks
// the control plane doesn't know stay as placeholders for the operator to fill.
export function agentCommand(c: AgentCommand): string {
  return [
    "docker run -d --name freelane-agent --restart always",
    `  -e FREELANE_SERVER_URL=${c.serverUrl || "<agent address>"}`,
    `  -e FREELANE_ENROLLMENT_TOKEN=${c.token}`,
    `  -e FREELANE_POOLS=${c.pools.join(",")} -e FREELANE_SLOTS=${c.slots}`,
    "  -v /var/run/docker.sock:/var/run/docker.sock",
    "  -v freelane:/var/lib/freelane",
    `  ${c.image || "ghcr.io/thoughts-on-things/freelane-agent:<version>"}`,
  ].join(" \\\n");
}

// Workstations are people's own computers, which run only their owner's jobs.
export const isWorkstation = (agent: Agent) => agent.owner !== "";

// mayManage says whether the signed-in person may pause or remove a machine:
// admins any, everyone their own workstations.
export const mayManage = (agent: Agent, login: string | undefined, admin: boolean) =>
  admin || (isWorkstation(agent) && !!login && agent.owner.toLowerCase() === login.toLowerCase());

// A pause longer than this lasts until its owner resumes it.
const untilResumed = 365 * 24 * 3_600_000;

// availability says whether an online workstation takes jobs now, and if not, why.
export function availability(agent: Agent, now: number): { tone: Tone; text: string } {
  const paused = ms(agent.pausedUntil);
  if (paused !== undefined && paused > now) {
    return {
      tone: "attn",
      text: paused - now > untilResumed ? "Paused until resumed" : `Paused until ${clock(paused)}`,
    };
  }
  if (agent.away === Away.ON_BATTERY)
    return { tone: "attn", text: "On battery · takes jobs once plugged in" };
  if (agent.away === Away.IN_USE) return { tone: "attn", text: "In use · takes jobs once idle" };
  return { tone: "ok", text: "Takes jobs" };
}

// pauseUntil is when a pause chosen now ends: after hours, or until resumed.
export const pauseUntil = (now: number, hours?: number) =>
  now + (hours === undefined ? 100 * untilResumed : hours * 3_600_000);

// installCommands are what a person runs on their computer to make it a workstation.
export function installCommands(serverUrl: string) {
  return {
    unix: `curl -fsSL ${serverUrl}/agent/install.sh | sh`,
    windows: `irm ${serverUrl}/agent/install.ps1 | iex`,
  };
}
