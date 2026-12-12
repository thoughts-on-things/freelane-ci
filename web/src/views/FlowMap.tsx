import { Link } from "@tanstack/react-router";
import { memo } from "react";
import {
  busy,
  capacity,
  clock,
  jobState,
  jobTitle,
  machinesFor,
  ms,
  waitingJobs,
  waitStart,
} from "../fleet/derive";
import type { Job, Pool } from "../gen/freelane/v1/fleet_pb";
import { Elapsed, useLive } from "../live";
import { Icon } from "../ui/Icon";
import { Rack } from "./Rack";

const finishedFor = 15 * 60_000;

function JobLink({ job }: { job: Job }) {
  const state = jobState(job);
  return (
    <Link
      data-row
      to="/jobs/$jobId"
      params={{ jobId: String(job.id) }}
      className="flex min-w-0 items-center gap-2 text-[13px] hover:text-run"
    >
      <span
        aria-hidden="true"
        className={state === "passed" ? "text-ok" : state === "failed" ? "text-fail" : "text-attn"}
      >
        {state === "waiting" ? (
          <Icon name="time" size={14} />
        ) : state === "failed" ? (
          "✕"
        ) : state === "passed" ? (
          "✓"
        ) : (
          "–"
        )}
      </span>
      <span className="sr-only">{state}</span>
      <span className="truncate">{jobTitle(job)}</span>
      <span className="num ml-auto shrink-0 text-[12px] text-dim">
        {state === "waiting" ? <Elapsed since={waitStart(job)} /> : clock(ms(job.finishedAt))}
      </span>
    </Link>
  );
}

const row = "grid gap-3 px-5 py-3.5 sm:grid-cols-[1fr_1.2fr_1fr_1.25fr] sm:items-center sm:gap-6";
function PoolRow({ pool }: { pool: Pool }) {
  const { fleet, session, addMachine } = useLive();
  const now = ms(fleet.now) ?? Date.now();
  const waiting = waitingJobs(fleet, pool.name);
  const machines = machinesFor(fleet, pool.name);
  const finished = fleet.jobs
    .filter((j) => j.pool === pool.name && (ms(j.finishedAt) ?? 0) > now - finishedFor)
    .slice(0, 3);
  return (
    <article
      aria-label={pool.name}
      className={`${row} border-line border-t text-[13px] max-sm:first-of-type:border-0`}
    >
      <div className="flex min-w-0 flex-col gap-1">
        <span className="text-[12px] text-faint sm:hidden">Queued</span>
        {waiting.slice(0, 3).map((job) => (
          <JobLink key={job.id} job={job} />
        ))}
        {waiting.length > 3 && (
          <span className="text-attn">+{waiting.length - 3} more waiting</span>
        )}
        {!waiting.length && <span className="text-faint">Nothing queued</span>}
      </div>
      <div className="min-w-0">
        <h3 className="num truncate font-medium">
          <Link className="hover:underline" to="/machines" search={{ label: pool.name }}>
            {pool.name}
          </Link>
        </h3>
        <span className="text-[12px] text-faint">
          {pool.arch} · {pool.listening ? `limit ${pool.maxRunners}` : "GitHub isn't sending jobs"}
        </span>
      </div>
      <div className="min-w-0">
        {machines.length ? (
          <>
            <p className="break-words">{machines.map((a) => a.name).join(", ")}</p>
            <p className="text-[12px] text-faint">
              {busy(fleet, pool.name)} of {capacity(fleet, pool.name)} running
            </p>
          </>
        ) : session?.admin ? (
          <button
            type="button"
            onClick={() => addMachine(pool.name)}
            className="text-attn hover:underline"
          >
            + Add an {pool.arch} machine
          </button>
        ) : (
          <span className="text-attn">No machine runs {pool.name} jobs. An admin can add one.</span>
        )}
      </div>
      <div className="flex min-w-0 flex-col gap-1">
        <span className="text-[12px] text-faint sm:hidden">Finished · 15 min</span>
        {finished.map((job) => (
          <JobLink key={job.id} job={job} />
        ))}
        {!finished.length && <span className="text-faint">Nothing finished lately</span>}
      </div>
    </article>
  );
}

export const FlowMap = memo(function FlowMap() {
  const { fleet } = useLive();
  return (
    <section aria-label="Right now" className="flex min-w-0 animate-rise flex-col gap-6">
      <Rack />
      <div className="card">
        <div className={`${row} hidden text-[12px] text-faint sm:grid`}>
          {["Queued", "Label", "Machines"].map((title) => (
            <span key={title} className="flex justify-between">
              {title}
              <Icon name="arrow" />
            </span>
          ))}
          <span>Finished · 15 min</span>
        </div>
        {fleet.pools.map((pool) => (
          <PoolRow key={pool.name} pool={pool} />
        ))}
        {!fleet.pools.length && (
          <p className="p-5 text-dim">
            No labels yet. Define them in the control plane's pools.yaml.
          </p>
        )}
      </div>
    </section>
  );
});
