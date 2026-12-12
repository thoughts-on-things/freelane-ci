import { Link } from "@tanstack/react-router";
import { clock, duration, jobTitle, ms, remedy, waitingJobs, waitStart } from "../fleet/derive";
import type { Problem } from "../gen/freelane/v1/fleet_pb";
import { useLive, useNow } from "../live";
import { Button } from "../ui/atoms";

// RemedyButton is the one thing to do about a problem. Viewers get the same
// words without the add-machine control, which only admins have.
export function RemedyButton({ problem, primary }: { problem: Problem; primary?: boolean }) {
  const { fleet, session, addMachine } = useLive();
  const r = remedy(problem, fleet);
  const look = primary ? "warning" : "secondary";
  switch (r.kind) {
    case "add-machine":
      return session?.admin ? (
        <Button look={look} onClick={() => addMachine(r.pool)}>
          {r.label}
        </Button>
      ) : (
        <span className="self-center text-[13px] text-dim">An admin can add a machine.</span>
      );
    case "open-job":
      return (
        <Button look={look} to="/jobs/$jobId" params={{ jobId: String(r.jobId) }}>
          {r.label}
        </Button>
      );
    case "docs":
      return (
        <Button look={look} href={r.href}>
          {r.label}
        </Button>
      );
    default:
      return (
        <Button look={look} to="/machines">
          {r.label}
        </Button>
      );
  }
}

// FixCard is a problem with its cause, what it holds up, and the way out.
export function FixCard({ problem }: { problem: Problem }) {
  const { fleet } = useLive();
  const now = useNow();
  const held = problem.pool ? waitingJobs(fleet, problem.pool) : [];
  return (
    <article
      aria-label={problem.title}
      className="card flex animate-rise flex-col gap-2 border-attn/30 bg-attn/4 px-5 py-4 sm:grid [overflow-wrap:anywhere] sm:grid-cols-[minmax(0,1fr)_auto] sm:gap-x-6"
    >
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <h2 className="font-semibold text-[15px]">{problem.title}</h2>
        {problem.since && (
          <span className="num text-[12px] text-faint">since {clock(ms(problem.since))}</span>
        )}
      </div>
      <p className="text-[13px] text-dim">{problem.detail}</p>
      {held.length > 0 && (
        <div className="flex flex-wrap items-center gap-2 text-[13px] text-dim">
          Waiting:
          {held.slice(0, 4).map((job) => (
            <Link
              data-row
              key={String(job.id)}
              to="/jobs/$jobId"
              params={{ jobId: String(job.id) }}
              className="inline-flex min-w-0 items-center gap-2 rounded-[7px] border border-attn/25 bg-attn/10 px-2.5 py-1 text-ink hover:bg-attn/15"
            >
              <span className="truncate">{jobTitle(job)}</span>
              <span className="num shrink-0 text-attn">
                {duration(now - (waitStart(job) ?? now))}
              </span>
            </Link>
          ))}
        </div>
      )}
      <div className="flex items-center sm:col-start-2 sm:row-span-3 sm:row-start-1">
        <RemedyButton problem={problem} primary />
      </div>
    </article>
  );
}
