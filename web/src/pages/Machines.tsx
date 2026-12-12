import { Link, useSearch } from "@tanstack/react-router";
import { useState } from "react";
import { agentsClient } from "../api";
import {
  busy,
  busyByHour,
  capacity,
  clock,
  count,
  type HourShare,
  inventory,
  machinesFor,
  machinesVerdict,
  ms,
  poolResources,
  type Slot,
} from "../fleet/derive";
import type { Agent, Pool } from "../gen/freelane/v1/fleet_pb";
import { useLive } from "../live";
import { Dot } from "../ui/atoms";
import { Confirm } from "../ui/Modal";
import { AddMachineButton, Page, Section } from "../ui/Page";
import { Chassis } from "../views/Chassis";
import { useHistory } from "../views/history";
import { SlotList } from "../views/Slots";

function LabelRow({ pool, selected }: { pool: Pool; selected: boolean }) {
  const { fleet, session, addMachine } = useLive();
  const machines = machinesFor(fleet, pool.name);
  const running = busy(fleet, pool.name);
  const max = capacity(fleet, pool.name);
  const { cpu, memory } = poolResources(pool);
  return (
    <article
      aria-label={pool.name}
      className={`grid gap-3 px-5 py-4 text-[13px] sm:grid-cols-[1fr_1fr_1fr_1.4fr] sm:items-center ${selected ? "bg-run/5" : ""}`}
    >
      <div className="min-w-0">
        <Link
          to="/machines"
          search={{ label: pool.name }}
          className="num font-medium underline decoration-ink/25 underline-offset-4 hover:decoration-ink"
        >
          {pool.name}
        </Link>
        <p className="mt-1 flex items-center gap-2 text-[12px] text-dim">
          <Dot tone={pool.listening && !pool.waiting ? "ok" : "attn"} />
          {!pool.listening
            ? "Listener offline"
            : pool.waiting
              ? `${count(pool.waiting, "job")} waiting`
              : "Listening"}
        </p>
      </div>
      <div>
        <p>{pool.arch}</p>
        <p className="mt-1 text-[12px] text-faint">
          {[cpu && `${cpu} CPU`, memory && `${memory} GiB`].filter(Boolean).join(" · ") ||
            "No resource limit"}
        </p>
      </div>
      <div>
        <span className="num">
          {running} / {max}
        </span>{" "}
        running
        <p className="mt-1 text-[12px] text-faint">Limit {pool.maxRunners}</p>
      </div>
      <div className="min-w-0 text-dim">
        {machines.length ? (
          machines.map((a) => a.name).join(", ")
        ) : (
          <>
            <p className="text-attn">No machine runs this label.</p>
            {session?.admin && (
              <button
                type="button"
                onClick={() => addMachine(pool.name)}
                className="mt-1 hover:underline"
              >
                Add an {pool.arch} machine →
              </button>
            )}
          </>
        )}
      </div>
    </article>
  );
}

function BusyChart({ hours }: { hours: HourShare[] }) {
  const share = hours.reduce((sum, h) => sum + h.share, 0) / hours.length;
  return (
    <div className="text-[12px] text-faint">
      <div className="flex justify-between gap-3">
        Slot utilization · 24h <span className="num text-ink">{Math.round(share * 100)}%</span>
      </div>
      <div className="mt-2 flex h-10 items-end gap-0.5">
        {hours.map((h) => (
          <span
            key={h.from}
            title={`${clock(h.from)} · ${Math.round(h.share * 100)}% busy`}
            className="flex-1 rounded-[1px] bg-run"
            style={{ height: `max(2px,${h.share * 100}%)`, opacity: 0.22 + h.share * 0.78 }}
          />
        ))}
      </div>
    </div>
  );
}

function MachineRow({
  agent,
  bays,
  hours,
  onRemove,
}: {
  agent: Agent;
  bays: Slot[];
  hours?: HourShare[];
  onRemove?: () => void;
}) {
  const [highlight, setHighlight] = useState<number>();
  const added = ms(agent.createdAt);
  return (
    <article
      aria-label={agent.name}
      className="grid items-center gap-x-7 gap-y-4 px-5 py-5 sm:grid-cols-2 lg:grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_minmax(0,0.8fr)]"
    >
      <div className="flex min-w-0 items-center gap-4">
        <div className="-mt-4 w-[32%] max-w-[142px] shrink-0">
          <Chassis online={agent.online} slots={bays} highlight={highlight} />
        </div>
        <div className="min-w-0">
          <h3 className="font-medium text-[16px]">{agent.name}</h3>
          <p className="mt-1 flex items-center gap-2 text-[12.5px] text-dim">
            <Dot tone={agent.online ? "ok" : "attn"} />
            {agent.online
              ? "Online"
              : agent.lastSeenAt
                ? `Offline since ${clock(ms(agent.lastSeenAt))}`
                : "Never connected"}
          </p>
          <p className="mt-2 text-[12.5px] text-dim">
            {[agent.arch, ...agent.pools].filter(Boolean).join(" · ")}
          </p>
          <p className="text-[12px] text-faint">
            {[agent.version, agent.cache ? "Cache on" : "Cache off"].filter(Boolean).join(" · ")}
          </p>
        </div>
      </div>
      {agent.online ? (
        <div className="min-w-0">
          <div className="flex items-center justify-between gap-2 border-line border-b pb-2 text-[12px] text-faint">
            <span>Job slots</span>
            <span className="num">
              {bays.filter((b) => b.kind === "free").length} free / {bays.length}
            </span>
          </div>
          <SlotList slots={bays} detail highlight={setHighlight} />
        </div>
      ) : (
        <p className="text-[13px] text-dim">No slots available. Check the agent on this machine.</p>
      )}
      <div className="flex min-w-0 flex-col gap-4 sm:col-span-2 lg:col-span-1">
        {hours && <BusyChart hours={hours} />}
        <div className="flex items-center justify-between gap-2 text-[12px] text-faint">
          {added !== undefined && (
            <span>
              Added{" "}
              {new Date(added).toLocaleDateString(undefined, {
                year: "numeric",
                month: "short",
                day: "numeric",
              })}
            </span>
          )}
          {onRemove && (
            <button
              type="button"
              className="ml-auto text-dim hover:text-attn"
              aria-label={`Remove ${agent.name}`}
              onClick={onRemove}
            >
              Remove
            </button>
          )}
        </div>
      </div>
    </article>
  );
}

export function MachinesPage() {
  const { fleet, session } = useLive();
  const { machine, label } = useSearch({ from: "/machines" });
  const [removing, setRemoving] = useState<Agent>();
  const history = useHistory(24 * 3_600_000);
  const machines = inventory(fleet).filter(
    ({ agent }) => (!machine || agent.id === machine) && (!label || agent.pools.includes(label)),
  );
  const jobs = new Map<string, typeof history.jobs>();
  for (const job of history.jobs) {
    const list = jobs.get(job.agentId);
    if (list) list.push(job);
    else jobs.set(job.agentId, [job]);
  }
  return (
    <Page showStatus={false} verdict={machinesVerdict(fleet)} actions={<AddMachineButton />}>
      <Section
        title="Machines"
        hint={label ? `Serving ${label}` : undefined}
        aside={
          machine || label ? (
            <Link to="/machines" className="text-[13px] text-dim hover:underline">
              Show all machines
            </Link>
          ) : undefined
        }
      >
        <div className="card divide-y divide-line">
          {history.error && (
            <p role="alert" className="px-5 py-3 text-attn">
              Couldn’t refresh utilization. {history.error}
            </p>
          )}
          {machines.map(({ agent, bays }) => (
            <MachineRow
              key={agent.id}
              agent={agent}
              bays={bays}
              hours={
                history.loaded
                  ? busyByHour(jobs.get(agent.id) ?? [], agent, history.now)
                  : undefined
              }
              onRemove={session?.admin ? () => setRemoving(agent) : undefined}
            />
          ))}
          {!machines.length && (
            <p className="p-5 text-dim">
              {machine || label
                ? "No machines match this selection."
                : "No machines connected yet."}
            </p>
          )}
        </div>
      </Section>
      <Section title="Labels" hint="Select a label to see its machines. Edit limits in pools.yaml.">
        <div className="card divide-y divide-line">
          {fleet.pools.map((pool) => (
            <LabelRow key={pool.name} pool={pool} selected={label === pool.name} />
          ))}
          {!fleet.pools.length && <p className="p-5 text-dim">No labels configured.</p>}
        </div>
      </Section>
      {session?.admin && removing && (
        <Confirm
          title={`Remove ${removing.name}?`}
          action="Remove"
          onClose={() => setRemoving(undefined)}
          onConfirm={() => agentsClient.revokeAgent({ id: removing.id })}
        >
          Its credential stops working immediately and the control plane forgets its runners. To
          reconnect this machine, enroll it again.
        </Confirm>
      )}
    </Page>
  );
}
