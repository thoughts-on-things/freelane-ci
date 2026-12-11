import { Link } from "@tanstack/react-router";
import {
  busy,
  capacity,
  clock,
  duration,
  jobState,
  jobTitle,
  machinesFor,
  ms,
  slots,
  waitingJobs,
} from "../fleet/derive";
import type { Fleet, Pool } from "../gen/freelane/v1/fleet_pb";
import { useLive } from "../live";
import { Dot } from "../ui/atoms";
import { SlotCell } from "./Slots";

// Finished jobs stay on the map this long, so the last few results are in view.
const finishedFor = 15 * 60_000;
const chipsShown = 3;

type Flow = "idle" | "wait" | "run" | "broken" | "done";

const lineLook: Record<Flow, string> = {
  idle: "border-ink/14 border-dashed",
  wait: "border-attn/70 text-attn travel",
  run: "border-run/70 text-run travel",
  broken: "border-attn/60 border-dashed",
  done: "border-ok/40",
};

// Line joins two stages of a label's row; a travelling dot means jobs flow through it.
function Line({ flow }: { flow: Flow }) {
  return (
    <div aria-hidden className="hidden items-center lg:flex">
      <div className={`w-full border-t-2 ${lineLook[flow]}`} />
    </div>
  );
}

const column = "flex min-w-0 flex-col justify-center gap-2";
const chip =
  "flex h-11 min-w-0 items-center gap-2.5 rounded-[10px] border px-3 text-[13px] transition-colors";

function PoolRow({ fleet, pool, now }: { fleet: Fleet; pool: Pool; now: number }) {
  const { session, addMachine } = useLive();
  const waiting = waitingJobs(fleet, pool.name);
  const machines = fleet.agents.filter((a) => a.pools.includes(pool.name));
  const online = machinesFor(fleet, pool.name);
  const finished = fleet.jobs
    .filter((j) => j.pool === pool.name && (ms(j.finishedAt) ?? 0) > now - finishedFor)
    .slice(0, chipsShown);
  const running = busy(fleet, pool.name);
  const max = capacity(fleet, pool.name);

  return (
    <article
      aria-label={pool.name}
      className="grid grid-cols-1 gap-3 border-line border-t px-5 py-5 first:border-t-0 lg:grid-cols-[minmax(0,1fr)_40px_200px_40px_minmax(0,1.6fr)_40px_minmax(0,1fr)] lg:gap-0"
    >
      <div className={column}>
        {waiting.slice(0, chipsShown).map((job) => (
          <Link
            data-row
            key={String(job.id)}
            to="/jobs/$jobId"
            params={{ jobId: String(job.id) }}
            className={`${chip} border-attn/40 bg-attn/10 hover:bg-attn/15`}
          >
            <Dot tone="attn" />
            <span className="flex-1 truncate">{jobTitle(job)}</span>
            <span className="num text-[12.5px] text-attn">
              {duration(now - (ms(job.assignedAt) ?? ms(job.queuedAt) ?? now))}
            </span>
          </Link>
        ))}
        {waiting.length > chipsShown && (
          <span className="text-[12.5px] text-attn">
            +{waiting.length - chipsShown} more waiting
          </span>
        )}
        {waiting.length === 0 && (
          <div className={`${chip} border-ink/12 border-dashed text-faint`}>Nothing queued</div>
        )}
      </div>
      <Line flow={waiting.length ? "wait" : "idle"} />

      <div className="flex flex-col justify-center gap-1.5 rounded-xl border border-ink/12 bg-raised px-4 py-3">
        <div className="flex items-center gap-2">
          <span className="num flex-1 truncate text-[14px]">{pool.name}</span>
          {waiting.length > 0 ? (
            <span className="rounded-full bg-attn px-1.5 font-semibold text-[11px] text-on-attn">
              {waiting.length} waiting
            </span>
          ) : (
            <span className="num text-[12px] text-faint">
              {running}/{max}
            </span>
          )}
        </div>
        <span className="text-[12px] text-faint">
          {pool.arch} ·{" "}
          {pool.listening ? `up to ${pool.maxRunners} at once` : "GitHub isn't sending jobs"}
        </span>
        <span aria-hidden className="mt-0.5 flex h-[5px] gap-0.5">
          {Array.from({ length: Math.max(max, 1) }, (_, i) => (
            <span
              // biome-ignore lint/suspicious/noArrayIndexKey: segments are positions, not items
              key={i}
              className={`flex-1 rounded-[2px] ${i < running ? "bg-run" : online.length ? "bg-ink/12" : "bg-attn/25"}`}
            />
          ))}
        </span>
      </div>
      <Line flow={online.length === 0 ? "broken" : running ? "run" : "idle"} />

      <div className={column}>
        {machines.map((agent) => (
          <div
            key={agent.id}
            className="flex flex-col gap-2 rounded-xl border border-ink/12 bg-raised p-3"
          >
            <div className="flex items-center gap-2 font-medium text-[13.5px]">
              <Dot tone={agent.online ? "ok" : "attn"} />
              {agent.name}
              <span className="ml-auto font-normal text-[12px] text-faint">
                {agent.online ? `${agent.arch}${agent.cache ? " · cache on" : ""}` : "offline"}
              </span>
            </div>
            {agent.online && (
              <div className="grid grid-cols-[repeat(auto-fill,minmax(160px,1fr))] gap-2">
                {slots(fleet, agent).map((slot, i) => (
                  // biome-ignore lint/suspicious/noArrayIndexKey: a slot is a position on the machine
                  <SlotCell key={i} slot={slot} now={now} pool={pool.name} />
                ))}
              </div>
            )}
          </div>
        ))}
        {online.length === 0 &&
          (session?.admin ? (
            <button
              type="button"
              onClick={() => addMachine(pool.name)}
              className="flex flex-col items-start gap-0.5 rounded-xl border-[1.5px] border-attn/55 border-dashed bg-attn/4 px-4 py-3.5 text-left transition-colors hover:bg-attn/8"
            >
              <span className="font-medium text-[14px] text-attn">
                + Add an {pool.arch} machine
              </span>
              <span className="text-[12px] text-dim">
                {waiting.length
                  ? "The waiting jobs start as soon as it connects."
                  : `Nothing runs ${pool.name} jobs yet.`}
              </span>
            </button>
          ) : (
            <div className="rounded-xl border-[1.5px] border-attn/55 border-dashed px-4 py-3.5 text-[13px] text-dim">
              No machine runs {pool.name} jobs. An admin can add one.
            </div>
          ))}
      </div>
      <Line flow={finished.length ? "done" : "idle"} />

      <div className={column}>
        {finished.map((job) => {
          const failed = jobState(job) === "failed";
          return (
            <Link
              data-row
              key={String(job.id)}
              to="/jobs/$jobId"
              params={{ jobId: String(job.id) }}
              className={`${chip} h-10 border-ink/8 bg-ink/3 hover:bg-ink/6`}
            >
              <span
                className={
                  failed ? "text-attn" : jobState(job) === "passed" ? "text-ok" : "text-faint"
                }
              >
                {failed ? "✕" : jobState(job) === "passed" ? "✓" : "–"}
              </span>
              <span className="flex-1 truncate text-[12.5px]">{jobTitle(job)}</span>
              <span className="num text-[11.5px] text-faint">{clock(ms(job.finishedAt))}</span>
            </Link>
          );
        })}
        {finished.length === 0 && (
          <span className="text-[12.5px] text-faint">Nothing finished lately</span>
        )}
      </div>
    </article>
  );
}

// FlowMap shows where every job is right now: queued, its label, a machine's slot, done.
export function FlowMap() {
  const { fleet, now } = useLive();
  const head = "hidden text-[12px] text-faint lg:block";
  return (
    <div className="card overflow-hidden">
      <div
        aria-hidden
        className="hidden border-line border-b px-5 py-2.5 lg:grid lg:grid-cols-[minmax(0,1fr)_40px_200px_40px_minmax(0,1.6fr)_40px_minmax(0,1fr)]"
      >
        <span className={head}>Queued on GitHub</span>
        <span />
        <span className={head}>Label (runs-on)</span>
        <span />
        <span className={head}>Machines and their slots</span>
        <span />
        <span className={head}>Finished · last 15 min</span>
      </div>
      {fleet.pools.map((pool) => (
        <PoolRow key={pool.name} fleet={fleet} pool={pool} now={now} />
      ))}
      {fleet.pools.length === 0 && (
        <p className="px-5 py-6 text-dim">
          No labels yet. Define them in the control plane's pools.yaml.
        </p>
      )}
    </div>
  );
}
