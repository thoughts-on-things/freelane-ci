// Pure readings of the fleet: what each screen says, so the components only lay it out.

import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { timestampMs } from "@bufbuild/protobuf/wkt";
import { type Agent, type Fleet, type Job, Runner_State } from "../gen/freelane/v1/fleet_pb";

export type Tone = "ok" | "attn" | "run";

export interface Verdict {
  tone: Tone;
  title: string;
  tail: string;
  sub: string;
}

export type JobState = "waiting" | "running" | "passed" | "failed" | "canceled" | "finished";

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
      default:
        return "finished";
    }
  }
  return job.startedAt ? "running" : "waiting";
}

export const isLive = (job: Job) => !job.finishedAt;

export interface Phase {
  label: string;
  ms: number;
}

// phases splits a job's time so a slow pool and a slow job look different.
export function phases(job: Job, now: number): Phase[] {
  const marks: [string, number | undefined][] = [
    ["queued in github", ms(job.queuedAt)],
    ["waiting for a runner", ms(job.assignedAt)],
    ["running", ms(job.startedAt)],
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

// capacity is how many runners may run at once.
export function capacity(fleet: Fleet, pool?: string): number {
  return fleet.pools
    .filter((p) => inPool(pool)({ pool: p.name }))
    .reduce((n, p) => n + p.maxRunners, 0);
}

export function waiting(fleet: Fleet, pool?: string): number {
  return fleet.pools
    .filter((p) => inPool(pool)({ pool: p.name }))
    .reduce((n, p) => n + p.waiting, 0);
}

export function isFull(fleet: Fleet, pool: string): boolean {
  return busy(fleet, pool) >= capacity(fleet, pool);
}

// runnersOn counts the runners an agent holds a slot for.
export function runnersOn(fleet: Fleet, agent: Agent): number {
  return fleet.runners.filter((r) => r.agentId === agent.id).length;
}

function longestWait(fleet: Fleet, now: number): number | undefined {
  const waits = fleet.jobs
    .filter((j) => jobState(j) === "waiting")
    .map((j) => now - (ms(j.assignedAt) ?? ms(j.queuedAt) ?? now));
  return waits.length ? Math.max(...waits) : undefined;
}

export function nowVerdict(fleet: Fleet, now: number): Verdict {
  const n = fleet.problems.length;
  const wait = longestWait(fleet, now);
  const queued = waiting(fleet);
  const sub = [
    `${busy(fleet)} of ${capacity(fleet)} runners busy`,
    queued > 0 ? `${queued} waiting` : "",
    wait !== undefined ? `longest wait ${duration(wait)}` : "",
  ]
    .filter(Boolean)
    .join(" · ");
  if (n > 0) {
    return { tone: "attn", title: `${n} need${n === 1 ? "s" : ""} you`, tail: ".", sub };
  }
  return { tone: "ok", title: "all clear", tail: ". nothing needs you.", sub };
}

export function machinesVerdict(fleet: Fleet): Verdict {
  const online = fleet.agents.filter((a) => a.online).length;
  const sub = [
    count(fleet.pools.length, "pool"),
    `${online} of ${count(fleet.agents.length, "agent")} online`,
  ].join(" · ");
  if (fleet.agents.length === 0) {
    return { tone: "attn", title: "no agents", tail: ". enroll one to run jobs.", sub };
  }
  const max = capacity(fleet);
  const b = busy(fleet);
  const full = fleet.pools.some((p) => p.waiting > 0 && isFull(fleet, p.name));
  const tail = full ? ". a pool is full." : b === 0 ? ". idle." : `. room for ${max - b} more.`;
  return { tone: full ? "attn" : "ok", title: `${b} of ${max} busy`, tail, sub };
}

export function jobVerdict(job: Job, fleet: Fleet, now: number): Verdict {
  const [, wait, run] = phases(job, now);
  const pickedUp = job.runner && wait ? `${job.runner} picked it up in ${duration(wait.ms)}.` : "";
  switch (jobState(job)) {
    case "waiting": {
      const full = isFull(fleet, job.pool);
      return {
        tone: full ? "attn" : "run",
        title: "waiting",
        tail: ` for a runner · ${duration(wait?.ms ?? 0)}`,
        sub: full
          ? "the pool is full. it starts when a runner frees up."
          : "a runner is starting for it.",
      };
    }
    case "running":
      return {
        tone: "run",
        title: "running",
        tail: ` on ${job.runner} · ${duration(run?.ms ?? 0)}`,
        sub: pickedUp,
      };
    case "passed":
      return { tone: "ok", title: "passed", tail: ` in ${duration(run?.ms ?? 0)}`, sub: pickedUp };
    case "failed":
      return {
        tone: "attn",
        title: "failed",
        tail: ` after ${duration(run?.ms ?? 0)}`,
        sub: `${pickedUp} the cause is in the job's log on github.`.trim(),
      };
    case "canceled":
      return { tone: "ok", title: "canceled", tail: "", sub: "canceled on github." };
    default:
      return { tone: "ok", title: "finished", tail: ` · ${job.result}`, sub: pickedUp };
  }
}
