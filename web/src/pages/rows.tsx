// Rows built from fleet data that more than one page shows.

import type { ReactNode } from "react";
import {
  busy,
  capacity,
  count,
  duration,
  isFull,
  type JobState,
  jobState,
  ms,
  type Tone,
  waiting,
} from "../fleet/derive";
import type { Fleet, Job, Pool } from "../gen/freelane/v1/fleet_pb";
import { FactRow } from "../ui/FactRow";

const tones: Partial<Record<JobState, Tone>> = { running: "run", failed: "attn" };

const marks: Record<JobState, ReactNode> = {
  running: <span className="spinner text-run" />,
  waiting: <span className="text-attn">◌</span>,
  passed: <span className="text-ok">✓</span>,
  failed: <span className="text-attn">✗</span>,
  canceled: <span className="text-dim">–</span>,
  finished: <span className="text-dim">·</span>,
};

export const jobMark = (job: Job) => marks[jobState(job)];

export function JobRow({ job, now }: { job: Job; now: number }) {
  const state = jobState(job);
  const from = ms(job.startedAt) ?? ms(job.assignedAt) ?? ms(job.queuedAt) ?? now;
  const to = ms(job.finishedAt) ?? now;
  const note = state === "running" ? job.runner : state;
  return (
    <FactRow
      label={`${job.repository} · ${job.name}`}
      mark={marks[state]}
      note={note}
      value={duration(to - from)}
      tone={tones[state] ?? "plain"}
      to="/jobs/$jobId"
      params={{ jobId: String(job.id) }}
    />
  );
}

// PoolRow is one pool's load: busy runners against the most it may run.
export function PoolRow({ fleet, pool }: { fleet: Fleet; pool: Pool }) {
  const b = busy(fleet, pool.name);
  const max = capacity(fleet, pool.name);
  const queued = waiting(fleet, pool.name);
  const full = queued > 0 && isFull(fleet, pool.name);
  const note = [pool.arch, pool.scope, queued > 0 ? `${queued} waiting` : ""]
    .filter(Boolean)
    .join(" · ");
  return (
    <FactRow
      label={pool.name}
      mark={
        pool.listening ? <span className="text-ok">●</span> : <span className="text-attn">○</span>
      }
      note={note}
      share={max ? Math.round((b / max) * 100) : 0}
      tone={full ? "attn" : "run"}
      value={`${b}/${max}`}
    />
  );
}

export const poolsMeta = (fleet: Fleet) =>
  `${busy(fleet)}/${capacity(fleet)} · ${count(fleet.pools.length, "pool")}`;

export const clock = (t: number | undefined) =>
  t === undefined ? "" : new Date(t).toTimeString().slice(0, 5);
