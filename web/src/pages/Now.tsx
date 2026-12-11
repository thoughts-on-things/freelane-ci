import { useState } from "react";
import { isLive, ms, nowVerdict } from "../fleet/derive";
import { type Problem, Problem_Kind } from "../gen/freelane/v1/fleet_pb";
import { useLive } from "../live";
import { Action, buttonClass, Kbd } from "../ui/atoms";
import { HeaderRow } from "../ui/FactRow";
import type { Key } from "../ui/keys";
import { Page } from "../ui/Page";
import { Panel } from "../ui/Panel";
import { ProblemRow } from "../ui/ProblemRow";
import { clock, JobRow, PoolRow, poolsMeta } from "./rows";

const recentShown = 5;

// What a person does about each problem, with the key that does it.
function remedy(problem: Problem) {
  return problem.kind === Problem_Kind.SLOW_START
    ? {
        hotkey: "o",
        label: "open job",
        to: "/jobs/$jobId" as const,
        params: { jobId: String(problem.jobId) },
      }
    : { hotkey: "m", label: "see machines", to: "/machines" as const, params: undefined };
}

// Now answers: does anything need me, and are the pools keeping up?
export function NowPage() {
  const { fleet, now, openPalette } = useLive();
  const [recentOpen, setRecentOpen] = useState(false);
  const live = fleet.jobs.filter(isLive);
  const recent = fleet.jobs.filter((j) => !isLive(j)).slice(0, recentShown);

  // One key per remedy; the first problem with it is the one the key acts on.
  const remedies = new Map(
    fleet.problems
      .map((p) => remedy(p))
      .reverse()
      .map((r) => [r.hotkey, r] as const),
  );
  const keys: Key[] = [
    ...[...remedies.values()].map((r) => {
      return {
        keys: [r.hotkey],
        label: r.label,
        run: () =>
          document.querySelector<HTMLAnchorElement>(`[data-remedy="${r.hotkey}"] a`)?.click(),
      };
    }),
    ...(recent.length
      ? [{ keys: ["r"], label: "recent jobs", run: () => setRecentOpen((o) => !o) }]
      : []),
  ];

  return (
    <Page
      mode="now"
      verdict={nowVerdict(fleet, now)}
      keys={keys}
      actions={
        <button type="button" className={buttonClass()} onClick={openPalette}>
          <Kbd>⌘K</Kbd>go to anything
        </button>
      }
    >
      {fleet.problems.length > 0 && (
        <Panel title="needs you" count={fleet.problems.length} attn>
          {fleet.problems.map((problem) => {
            const r = remedy(problem);
            return (
              <ProblemRow
                key={`${problem.kind}-${problem.pool}-${problem.agentId}-${problem.jobId}`}
                title={problem.title}
                since={`since ${clock(ms(problem.since))}`}
                action={
                  <span data-remedy={r.hotkey} className="contents">
                    <Action hotkey={r.hotkey} to={r.to} params={r.params} primary>
                      {r.label}
                    </Action>
                  </span>
                }
              >
                {problem.detail}
              </ProblemRow>
            );
          })}
        </Panel>
      )}

      {live.length > 0 && (
        <Panel title="in progress">
          <HeaderRow label="job" note="runner" value="time" />
          {live.map((job) => (
            <JobRow key={String(job.id)} job={job} now={now} />
          ))}
        </Panel>
      )}

      <Panel title="pools" meta={poolsMeta(fleet)}>
        {fleet.pools.map((pool) => (
          <PoolRow key={pool.name} fleet={fleet} pool={pool} />
        ))}
        {recent.length > 0 && (
          <button
            type="button"
            aria-expanded={recentOpen}
            onClick={() => setRecentOpen((o) => !o)}
            className="mt-1 self-start px-4 py-1 text-dim transition-colors hover:text-ink"
          >
            {recentOpen ? "[−] recent jobs" : `[+] recent jobs · ${recent.length}`}
          </button>
        )}
        {recentOpen && <HeaderRow label="job" note="result" value="time" />}
        {recentOpen && recent.map((job) => <JobRow key={String(job.id)} job={job} now={now} />)}
      </Panel>
    </Page>
  );
}
