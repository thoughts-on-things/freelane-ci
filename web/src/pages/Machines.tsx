import { duration, machinesVerdict, ms } from "../fleet/derive";
import { useLive } from "../live";
import { FactRow, HeaderRow } from "../ui/FactRow";
import { Page } from "../ui/Page";
import { Panel, Quiet } from "../ui/Panel";
import { PoolTrack, peak } from "./rows";

// Machines answers: is there enough capacity, and what is each runner doing?
export function MachinesPage() {
  const { fleet, now } = useLive();
  const jobs = new Map(fleet.jobs.map((j) => [j.id, j]));
  const pool = fleet.pool;

  return (
    <Page mode="machines" verdict={machinesVerdict(fleet)}>
      <Panel title="busy runners" meta={peak(fleet)}>
        <PoolTrack fleet={fleet} />
      </Panel>

      <Panel title="runners">
        {fleet.runners.length > 0 && <HeaderRow label="runner" note="job" value="uptime" />}
        {fleet.runners.map((runner) => {
          const job = runner.busy ? jobs.get(runner.jobId) : undefined;
          const up = duration(now - (ms(runner.since) ?? now));
          return job ? (
            <FactRow
              key={runner.name}
              label={runner.name}
              note={`${job.repository} · ${job.name}`}
              value={up}
              mark={<span className="spinner text-run" />}
              to="/jobs/$jobId"
              params={{ jobId: String(job.id) }}
            />
          ) : (
            <FactRow
              key={runner.name}
              label={runner.name}
              mark={<span className="text-ok">○</span>}
              note="idle, ready for a job"
              value={up}
            />
          );
        })}
        {fleet.runners.length === 0 && <Quiet>no runners up. one starts when a job arrives.</Quiet>}
      </Panel>

      <Panel title="configuration" meta={pool?.backend}>
        <HeaderRow label="variable" note="what it sets" value="value" />
        {pool?.settings.map((s) => (
          <FactRow
            key={s.name}
            label={s.name}
            note={s.help}
            value={s.value || "–"}
            mark={<span className="text-ink/30">$</span>}
          />
        ))}
        <Quiet>set in freelaned's environment. restart it to apply a change.</Quiet>
      </Panel>
    </Page>
  );
}
