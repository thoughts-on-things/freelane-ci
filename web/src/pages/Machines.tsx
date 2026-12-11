import { useState } from "react";
import { duration, machinesVerdict, ms, runnersOn } from "../fleet/derive";
import { type Agent, type Runner, Runner_State } from "../gen/freelane/v1/fleet_pb";
import { useLive } from "../live";
import { Action, buttonClass } from "../ui/atoms";
import { FactRow, HeaderRow } from "../ui/FactRow";
import type { Key } from "../ui/keys";
import { Page } from "../ui/Page";
import { Panel, Quiet } from "../ui/Panel";
import { EnrollDialog, RevokeDialog } from "./agents";
import { clock, PoolRow, poolsMeta } from "./rows";

const runnerNotes: Record<Runner_State, string> = {
  [Runner_State.UNSPECIFIED]: "",
  [Runner_State.PENDING]: "placed, waiting for its agent",
  [Runner_State.STARTING]: "starting",
  [Runner_State.IDLE]: "idle, ready for a job",
  [Runner_State.BUSY]: "running a job",
  [Runner_State.REMOVING]: "removing",
};

// Machines answers: is there enough capacity, and is every machine healthy?
export function MachinesPage() {
  const { fleet, now, session } = useLive();
  // Only admins enroll and revoke: an enrolled machine gets the org's jobs and their secrets.
  const admin = session?.admin ?? false;
  const [enrolling, setEnrolling] = useState(false);
  const [revoking, setRevoking] = useState<Agent>();
  const jobs = new Map(fleet.jobs.map((j) => [j.id, j]));
  const agentNames = new Map(fleet.agents.map((a) => [a.id, a.name]));
  const keys: Key[] = admin
    ? [{ keys: ["e"], label: "enroll agent", run: () => setEnrolling(true) }]
    : [];

  function runnerRow(runner: Runner) {
    const job = runner.state === Runner_State.BUSY ? jobs.get(runner.jobId) : undefined;
    const since = duration(now - (ms(runner.since) ?? now));
    const where = [runner.pool, agentNames.get(runner.agentId)].filter(Boolean).join(" on ");
    if (job) {
      return (
        <FactRow
          key={runner.name}
          label={runner.name}
          note={`${job.repository} · ${job.name}`}
          value={since}
          mark={<span className="spinner text-run" />}
          to="/jobs/$jobId"
          params={{ jobId: String(job.id) }}
        />
      );
    }
    const idle = runner.state === Runner_State.IDLE;
    return (
      <FactRow
        key={runner.name}
        label={runner.name}
        mark={<span className={idle ? "text-ok" : "text-dim"}>{idle ? "○" : "◌"}</span>}
        note={`${runnerNotes[runner.state]} · ${where}`}
        value={since}
      />
    );
  }

  function agentRow(agent: Agent) {
    const used = runnersOn(fleet, agent);
    const note = agent.online
      ? [agent.arch, agent.pools.join(","), agent.cache ? "cache" : "", agent.version]
          .filter(Boolean)
          .join(" · ")
      : `offline since ${clock(ms(agent.lastSeenAt) ?? ms(agent.createdAt))}`;
    return (
      <FactRow
        key={agent.id}
        label={agent.name}
        mark={
          agent.online ? <span className="text-ok">●</span> : <span className="text-attn">✗</span>
        }
        note={note}
        share={agent.slots ? Math.round((used / agent.slots) * 100) : 0}
        tone={agent.online ? "run" : "attn"}
        value={`${used}/${agent.slots}`}
        action={
          admin && (
            <button
              type="button"
              className="text-[12px] text-dim transition-colors hover:text-attn"
              onClick={() => setRevoking(agent)}
              aria-label={`revoke ${agent.name}`}
            >
              revoke
            </button>
          )
        }
      />
    );
  }

  return (
    <Page
      mode="machines"
      verdict={machinesVerdict(fleet)}
      keys={keys}
      actions={
        admin && (
          <Action hotkey="e" onClick={() => setEnrolling(true)} primary={fleet.agents.length === 0}>
            enroll agent
          </Action>
        )
      }
    >
      <Panel title="pools" meta={poolsMeta(fleet)}>
        {fleet.pools.length > 0 && <HeaderRow label="pool" note="arch · scope" value="busy" />}
        {fleet.pools.map((pool) => (
          <PoolRow key={pool.name} fleet={fleet} pool={pool} />
        ))}
        {fleet.pools.length === 0 && (
          <Quiet>no pools. define them in the control plane's pools file.</Quiet>
        )}
      </Panel>

      <Panel title="agents">
        {fleet.agents.length > 0 && <HeaderRow label="agent" note="serves" value="slots" />}
        {fleet.agents.map(agentRow)}
        {fleet.agents.length === 0 && (
          <Quiet>
            no agents yet. an agent runs runners on one machine.{" "}
            {admin ? (
              <button type="button" className={buttonClass()} onClick={() => setEnrolling(true)}>
                enroll one
              </button>
            ) : (
              "an admin enrolls them."
            )}
          </Quiet>
        )}
      </Panel>

      <Panel title="runners">
        {fleet.runners.length > 0 && <HeaderRow label="runner" note="doing" value="for" />}
        {fleet.runners.map(runnerRow)}
        {fleet.runners.length === 0 && <Quiet>no runners up. one starts when a job arrives.</Quiet>}
      </Panel>

      <EnrollDialog open={enrolling} onOpenChange={setEnrolling} />
      <RevokeDialog agent={revoking} onClose={() => setRevoking(undefined)} />
    </Page>
  );
}
