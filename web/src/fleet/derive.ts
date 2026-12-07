// Pure readings of the fleet: what each screen says, so the components only lay it out.

import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { timestampMs } from "@bufbuild/protobuf/wkt";
import type { Fleet, Job } from "../gen/freelane/v1/fleet_pb";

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

export function busy(fleet: Fleet): number {
  return fleet.runners.filter((r) => r.busy).length;
}

export function isFull(fleet: Fleet): boolean {
  return busy(fleet) >= (fleet.pool?.maxRunners ?? 0);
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
  const sub = [
    `${busy(fleet)} of ${fleet.pool?.maxRunners ?? 0} runners busy`,
    fleet.waiting > 0 ? `${fleet.waiting} waiting` : "",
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
  const max = fleet.pool?.maxRunners ?? 0;
  const b = busy(fleet);
  const full = fleet.waiting > 0 && b >= max;
  const tail = full ? ". pool is full." : b === 0 ? ". idle." : `. room for ${max - b} more.`;
  const sub = [fleet.pool?.name, fleet.pool?.backend, `${count(fleet.runners.length, "runner")} up`]
    .filter(Boolean)
    .join(" · ");
  return { tone: full ? "attn" : "ok", title: `${b} of ${max} busy`, tail, sub };
}

export function jobVerdict(job: Job, fleet: Fleet, now: number): Verdict {
  const [, wait, run] = phases(job, now);
  const pickedUp = job.runner && wait ? `${job.runner} picked it up in ${duration(wait.ms)}.` : "";
  switch (jobState(job)) {
    case "waiting":
      return {
        tone: isFull(fleet) ? "attn" : "run",
        title: "waiting",
        tail: ` for a runner · ${duration(wait?.ms ?? 0)}`,
        sub: isFull(fleet)
          ? "the pool is full. it starts when a runner frees up."
          : "a runner is starting for it.",
      };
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
