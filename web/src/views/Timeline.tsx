import { Link } from "@tanstack/react-router";
import { type Bar, duration, type JobState, jobTitle, type Lane } from "../fleet/derive";

const runLook: Partial<Record<JobState, string>> = {
  running: "border-run bg-run/20",
  passed: "border-ok/45 bg-ok/15",
  failed: "border-attn/55 bg-attn/15",
};

const result: Record<JobState, string> = {
  waiting: "waiting",
  running: "running",
  passed: "passed",
  failed: "failed",
  canceled: "canceled",
  finished: "finished",
};

function BarLink({ bar, from, span, now }: { bar: Bar; from: number; span: number; now: number }) {
  const left = Math.max(bar.waitFrom, from);
  const pct = (t: number) => ((t - from) / span) * 100;
  const startPct = pct(left);
  const width = Math.max(pct(bar.end) - startPct, 0.4);
  const waitShare =
    bar.start === undefined ? 1 : (Math.max(bar.start, left) - left) / (bar.end - left || 1);
  const waited = (bar.start ?? now) - bar.waitFrom;
  const ran = bar.start === undefined ? 0 : bar.end - bar.start;
  const label = `${jobTitle(bar.job)}, ${result[bar.state]}, waited ${duration(waited)}${ran ? `, ran ${duration(ran)}` : ""}`;
  return (
    <Link
      data-row
      to="/jobs/$jobId"
      params={{ jobId: String(bar.job.id) }}
      aria-label={label}
      className={`group absolute inset-y-1.5 flex overflow-visible rounded-[7px] border ${runLook[bar.state] ?? "border-ink/20 bg-ink/6"} ${bar.start === undefined ? "border-attn/60" : ""}`}
      style={{ left: `${startPct}%`, width: `${width}%` }}
    >
      {waitShare > 0 && (
        <span
          aria-hidden
          className="hatch h-full shrink-0 rounded-l-[6px] text-attn"
          style={{ width: `${waitShare * 100}%` }}
        />
      )}
      <span className="flex min-w-0 items-center overflow-hidden px-2 text-[12px]">
        <span className="truncate">{bar.job.name}</span>
      </span>
      <span
        role="tooltip"
        className="pointer-events-none absolute top-full left-0 z-10 mt-1.5 hidden w-max max-w-[280px] flex-col gap-0.5 rounded-[9px] border border-ink/14 bg-raised px-3 py-2 shadow-[0_12px_30px_-10px_rgb(0_0_0/0.8)] group-hover:flex group-focus-visible:flex"
      >
        <span className="text-[12.5px]">{jobTitle(bar.job)}</span>
        <span className="num text-[11.5px] text-dim">
          {result[bar.state]} · waited {duration(waited)}
          {ran ? ` · ran ${duration(ran)}` : ""}
        </span>
      </span>
    </Link>
  );
}

// Timeline draws a time range one lane per machine slot: busy time, gaps and waits.
export function Timeline({ lanes, from, now }: { lanes: Lane[]; from: number; now: number }) {
  const span = now - from;
  const ticks = [1, 0.75, 0.5, 0.25, 0];
  return (
    <div className="flex flex-col gap-2">
      {lanes.map((lane) => (
        <div
          key={lane.key}
          className="grid grid-cols-[120px_minmax(0,1fr)] items-center gap-4 sm:grid-cols-[160px_minmax(0,1fr)]"
        >
          <div className="min-w-0">
            <div className="truncate text-[13px]">{lane.title}</div>
            <div className={`text-[11.5px] ${lane.waiting ? "text-attn" : "text-faint"}`}>
              {lane.sub}
            </div>
          </div>
          <div className="relative h-11 rounded-[8px] bg-ink/2">
            {lane.bars.map((bar) => (
              <BarLink key={String(bar.job.id)} bar={bar} from={from} span={span} now={now} />
            ))}
            <span aria-hidden className="absolute inset-y-0 right-0 w-0.5 bg-run/60" />
          </div>
        </div>
      ))}
      {lanes.length === 0 && <p className="text-dim">No machines or jobs in this range.</p>}
      <div
        aria-hidden
        className="grid grid-cols-[120px_minmax(0,1fr)] gap-4 sm:grid-cols-[160px_minmax(0,1fr)]"
      >
        <span />
        <div className="relative h-4">
          {ticks.map((t) => (
            <span
              key={t}
              className="num absolute -translate-x-1/2 text-[11px] text-faint first:translate-x-0 last:-translate-x-full"
              style={{ left: `${(1 - t) * 100}%` }}
            >
              {t === 0
                ? "now"
                : `-${duration(span * t)
                    .replace(/ 00s$/, "")
                    .replace(/ 00m$/, "")}`}
            </span>
          ))}
        </div>
      </div>
    </div>
  );
}
