// Rows built from fleet data that more than one page shows.

import type { ReactNode } from "react";
import { busy, duration, isFull, type JobState, jobState, ms, type Tone } from "../fleet/derive";
import type { Fleet, Job } from "../gen/freelane/v1/fleet_pb";
import { FactRow } from "../ui/FactRow";
import { TrackRow } from "../ui/TrackRow";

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

export const peak = (fleet: Fleet) => `peak ${Math.max(0, ...fleet.busyPerMinute)} · last 60 min`;

export function PoolTrack({ fleet }: { fleet: Fleet }) {
  const max = Math.max(1, fleet.pool?.maxRunners ?? 0);
  const full = fleet.waiting > 0 && isFull(fleet);
  return (
    <TrackRow
      label={fleet.pool?.name ?? "pool"}
      load={`${busy(fleet)}/${fleet.pool?.maxRunners ?? 0}`}
      values={fleet.busyPerMinute.map((b) => Math.min(1, b / max))}
      tone={full ? "attn" : "run"}
    />
  );
}

export const clock = (t: number | undefined) =>
  t === undefined ? "" : new Date(t).toTimeString().slice(0, 5);
