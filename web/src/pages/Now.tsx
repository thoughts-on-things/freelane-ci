import { useState } from "react";
import { duration, isFirstRun, lanes, mergeJobs, nowVerdict, rangeStats } from "../fleet/derive";
import { useLive } from "../live";
import { Page, Section } from "../ui/Page";
import { Segmented } from "../ui/Segmented";
import { FixCard } from "../views/FixCard";
import { FlowMap } from "../views/FlowMap";
import { useHistory } from "../views/history";
import { Timeline } from "../views/Timeline";
import { Setup } from "./Setup";

const ranges = { "30m": 30 * 60_000, "6h": 6 * 3_600_000, "24h": 24 * 3_600_000 } as const;
type Range = keyof typeof ranges;
const rangeWords: Record<Range, string> = {
  "30m": "Last 30 minutes",
  "6h": "Last 6 hours",
  "24h": "Last 24 hours",
};

function Stat({ label, value, note }: { label: string; value: string; note: string }) {
  return (
    <div className="card flex-1 basis-[240px] px-5 py-4">
      <div className="text-[12px] text-faint">{label}</div>
      <div className="mt-0.5 font-semibold text-[22px]">
        {value} <span className="font-normal text-[13px] text-dim">{note}</span>
      </div>
    </div>
  );
}

// Now answers: does anything need me, where is every job, and how has it gone lately?
export function NowPage() {
  const { fleet, now } = useLive();
  const [range, setRange] = useState<Range>("30m");
  const history = useHistory(ranges[range]);
  if (isFirstRun(fleet)) return <Setup />;

  const from = now - ranges[range];
  const jobs = mergeJobs(history.jobs ?? [], fleet.jobs);
  const stats = rangeStats(jobs, fleet, from, now);

  return (
    <Page verdict={nowVerdict(fleet, now)}>
      {fleet.problems.map((problem) => (
        <FixCard
          key={`${problem.kind}-${problem.pool}-${problem.agentId}-${problem.jobId}`}
          problem={problem}
        />
      ))}

      <Section
        title="Right now"
        hint="Jobs move left to right: queued, matched to a label, run in a machine's slot, done."
      >
        <FlowMap />
      </Section>

      <Section
        title={rangeWords[range]}
        hint="Each bar is a job in a machine's slot. Hatching is time spent waiting for a machine."
        aside={
          <Segmented
            label="Range"
            options={Object.keys(ranges) as Range[]}
            value={range}
            onChange={setRange}
            mono
          />
        }
      >
        <div className="card px-5 pt-4 pb-3">
          {history.error && (
            <p className="mb-3 text-[13px] text-attn">
              Older jobs didn't load: {history.error}. Showing the live ones.
            </p>
          )}
          <Timeline lanes={lanes(jobs, fleet, from, now)} from={from} now={now} />
        </div>
      </Section>

      <div className="flex animate-rise flex-wrap gap-4">
        <Stat
          label={`Jobs, ${rangeWords[range].toLowerCase()}`}
          value={String(stats.total)}
          note={`${stats.passed} passed · ${stats.failed} failed · ${stats.live} in progress`}
        />
        <Stat
          label="Typical wait for a machine"
          value={stats.typicalWait === undefined ? "–" : duration(stats.typicalWait)}
          note="from ready to running"
        />
        <Stat
          label="Slots busy"
          value={`${Math.round(stats.busyShare * 100)}%`}
          note="of the online machines' time"
        />
      </div>
    </Page>
  );
}
