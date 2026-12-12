import { Link } from "@tanstack/react-router";
import { type Bar, duration, type JobState, jobTitle, type Lane } from "../fleet/derive";

const runLook: Partial<Record<JobState, string>> = {
  running: "border-run/65 bg-run/14",
  passed: "border-ok/30 bg-ok/10",
  failed: "border-fail/55 bg-fail/15",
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
  const label = `${jobTitle(bar.job)}, ${bar.state}, waited ${duration(waited)}${ran ? `, ran ${duration(ran)}` : ""}`;
  return (
    <Link
      data-row
      to="/jobs/$jobId"
      params={{ jobId: String(bar.job.id) }}
      aria-label={label}
      className={`timeline-bar ${startPct + width / 2 > 33 ? "after:right-0" : "after:left-0"} absolute inset-y-1.5 flex overflow-visible rounded-sm border ${runLook[bar.state] ?? "border-ink/20 bg-ink/6"} ${bar.start === undefined ? "border-attn/60" : ""}`}
      style={{ left: `${startPct}%`, width: `${width}%` }}
    >
      {waitShare > 0 && (
        <span
          aria-hidden
          className="hatch h-full shrink-0 rounded-l-sm text-attn"
          style={{ width: `${waitShare * 100}%` }}
        />
      )}
      <span className="@container flex min-w-0 flex-1 items-center overflow-hidden text-[12px]">
        <span className="hidden truncate px-2 @min-[44px]:block">{bar.job.name}</span>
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
          className="grid grid-cols-[86px_minmax(0,1fr)] items-center gap-4 sm:grid-cols-[160px_minmax(0,1fr)]"
        >
          <div className="min-w-0 sm:flex sm:flex-wrap sm:items-baseline sm:justify-between sm:gap-x-2">
            <div className="truncate text-[13px]">{lane.title}</div>
            <div className={`text-[11.5px] ${lane.waiting ? "text-attn" : "shrink-0 text-faint"}`}>
              {lane.sub}
            </div>
          </div>
          <div className="relative h-10 rounded-sm bg-ink/2">
            {lane.bars.map((bar) => (
              <BarLink key={String(bar.job.id)} bar={bar} from={from} span={span} now={now} />
            ))}
            <span aria-hidden className="absolute inset-y-0 right-0 w-px bg-run/60" />
          </div>
        </div>
      ))}
      {lanes.length === 0 && <p className="text-dim">No machines or jobs in this range.</p>}
      <div
        aria-hidden
        className="grid grid-cols-[86px_minmax(0,1fr)] gap-4 sm:grid-cols-[160px_minmax(0,1fr)]"
      >
        <span />
        <div className="relative h-4">
          {ticks.map((t) => (
            <span
              key={t}
              className="num absolute -translate-x-1/2 whitespace-nowrap text-[11px] text-faint first:translate-x-0 last:-translate-x-full max-sm:even:hidden"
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
