import { memo, useState } from "react";
import { count, duration, isFirstRun, lanes, nowVerdict, rangeStats } from "../fleet/derive";
import { useLive, useNow } from "../live";
import { AddMachineButton, Page, Section } from "../ui/Page";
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

// Now answers: does anything need me, where is every job, and how has it gone lately?
export function NowPage() {
  const { fleet } = useLive();
  return isFirstRun(fleet) ? <Setup /> : <Dashboard />;
}

function Dashboard() {
  const { fleet } = useLive();
  const now = useNow();
  return (
    <Page verdict={nowVerdict(fleet, now)} actions={<AddMachineButton />}>
      {fleet.problems.map((problem) => (
        <FixCard
          key={`${problem.kind}-${problem.pool}-${problem.agentId}-${problem.jobId}`}
          problem={problem}
        />
      ))}

      <FlowMap />

      <Activity />
    </Page>
  );
}

const Activity = memo(function Activity() {
  const { fleet } = useLive();
  const [range, setRange] = useState<Range>("30m");
  const { jobs, now, error } = useHistory(ranges[range]);
  const from = now - ranges[range];
  const stats = rangeStats(jobs, fleet, from, now);
  return (
    <Section
      title={rangeWords[range]}
      hint="Hatching marks time waiting for a machine."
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
        {error && (
          <p className="mb-3 text-[13px] text-attn">Couldn’t refresh job history. {error}</p>
        )}
        <Timeline lanes={lanes(jobs, fleet, from, now)} from={from} now={now} />
        <div className="mt-4 flex flex-wrap items-baseline gap-x-6 gap-y-2 border-line border-t pt-3 text-[12.5px] text-dim">
          <span className="mr-auto">
            <strong className="mr-2 font-medium text-ink">{count(stats.total, "job")}</strong>
            {stats.passed} passed · {stats.failed} failed · {stats.live} in progress
          </span>
          <span>
            Typical wait{" "}
            <span className="num text-ink">
              {stats.typicalWait === undefined ? "–" : duration(stats.typicalWait)}
            </span>
          </span>
          <span>
            Slot utilization{" "}
            <span className="num text-ink">{Math.round(stats.busyShare * 100)}%</span>
          </span>
        </div>
      </div>
    </Section>
  );
});
