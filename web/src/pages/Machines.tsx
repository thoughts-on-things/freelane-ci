import { ConnectError } from "@connectrpc/connect";
import { useState } from "react";
import { agentsClient } from "../api";
import {
  busy,
  busyByHour,
  capacity,
  clock,
  count,
  type HourShare,
  machinesFor,
  machinesVerdict,
  mergeJobs,
  ms,
  slots,
} from "../fleet/derive";
import type { Agent, Pool } from "../gen/freelane/v1/fleet_pb";
import { useLive } from "../live";
import { Button, buttonClass, Dot } from "../ui/atoms";
import { Modal } from "../ui/Modal";
import { Page, Section } from "../ui/Page";
import { useHistory } from "../views/history";
import { SlotCell } from "../views/Slots";

const day = 24 * 3_600_000;
const explainerKey = "freelane.explainer.hidden";

const steps = [
  ["A workflow asks for a label", "runs-on: linux in a job picks the label linux."],
  [
    "The label's pool queues it",
    "Each label in pools.yaml sets the arch, size and how many run at once.",
  ],
  [
    "A machine with a free slot runs it",
    "Machines run the Freelane agent. Each slot is one job, in a fresh container.",
  ],
] as const;

function Explainer() {
  const [hidden, setHidden] = useState(() => localStorage.getItem(explainerKey) === "1");
  if (hidden) return null;
  return (
    <section
      aria-label="How a job reaches a machine"
      className="card flex animate-rise flex-col gap-4 px-6 py-5"
    >
      <div className="flex items-center gap-3">
        <h2 className="font-semibold text-[15px]">How a job reaches a machine</h2>
        <button
          type="button"
          className="ml-auto h-7 rounded-[7px] border border-ink/14 px-2.5 text-[12.5px] text-dim hover:text-ink"
          onClick={() => {
            localStorage.setItem(explainerKey, "1");
            setHidden(true);
          }}
        >
          Hide
        </button>
      </div>
      <ol className="flex flex-wrap gap-7">
        {steps.map(([title, text], i) => (
          <li key={title} className="flex flex-[1_1_220px] gap-3.5">
            <span className="num grid size-[26px] shrink-0 place-items-center rounded-full border border-ink/18 text-[12px] text-dim">
              {i + 1}
            </span>
            <div>
              <div className="font-medium">{title}</div>
              <div className="text-[13px] text-dim">{text}</div>
            </div>
          </li>
        ))}
      </ol>
    </section>
  );
}

function LabelCard({ pool }: { pool: Pool }) {
  const { fleet, session, addMachine } = useLive();
  const machines = machinesFor(fleet, pool.name);
  const running = busy(fleet, pool.name);
  const max = capacity(fleet, pool.name);
  const cpus = Number(pool.nanoCpus) / 1e9;
  const memory = Number(pool.memoryBytes) / 2 ** 30;
  const attn = machines.length === 0 || !pool.listening;
  return (
    <article
      aria-label={pool.name}
      className={`card flex flex-col gap-3.5 px-6 py-5 ${attn ? "border-attn/38" : ""}`}
    >
      <div className="flex items-center gap-2.5">
        <span className="num text-[16px]">{pool.name}</span>
        <span
          className={`ml-auto flex items-center gap-2 text-[12.5px] ${pool.listening ? (pool.waiting ? "text-attn" : "text-ok") : "text-attn"}`}
        >
          <Dot tone={pool.listening ? (pool.waiting ? "attn" : "ok") : "attn"} />
          {!pool.listening
            ? "GitHub isn't sending jobs"
            : pool.waiting
              ? `${count(pool.waiting, "job")} waiting`
              : "Listening on GitHub"}
        </span>
      </div>
      <dl className="grid grid-cols-3 gap-3 text-[13px]">
        <div>
          <dt className="text-[12px] text-faint">Architecture</dt>
          <dd>{pool.arch}</dd>
        </div>
        <div>
          <dt className="text-[12px] text-faint">Each job gets</dt>
          <dd>{cpus ? `${cpus} CPU · ${memory} GB` : "No limit"}</dd>
        </div>
        <div>
          <dt className="text-[12px] text-faint">At once</dt>
          <dd>up to {pool.maxRunners}</dd>
        </div>
      </dl>
      <div aria-hidden className="h-1.5 overflow-hidden rounded-full bg-ink/7">
        <div
          className="h-full bg-run transition-[width] duration-700"
          style={{ width: `${max ? (running / max) * 100 : 0}%` }}
        />
      </div>
      {machines.length > 0 ? (
        <p className="text-[13px] text-dim">
          {running} of {max} running on {machines.map((m) => m.name).join(", ")}
          {max < pool.maxRunners ? `. Machine slots allow ${max} of its ${pool.maxRunners}.` : "."}
        </p>
      ) : (
        <div className="flex flex-wrap items-center gap-3 text-[13px] text-dim">
          No machine runs this label.
          {session?.admin && (
            <button
              type="button"
              className="ml-auto text-run hover:underline"
              onClick={() => addMachine(pool.name)}
            >
              Add an {pool.arch} machine →
            </button>
          )}
        </div>
      )}
    </article>
  );
}

function BusyChart({ hours }: { hours: HourShare[] }) {
  const share = hours.reduce((n, h) => n + h.share, 0) / (hours.length || 1);
  return (
    <div className="flex items-center gap-2.5 text-[12px] text-faint">
      <span>Busy, last 24h</span>
      <div aria-hidden className="flex h-[22px] flex-1 items-end gap-0.5">
        {hours.map((h) => (
          <span
            key={h.from}
            className="flex-1 rounded-[1px] bg-run"
            style={{ height: `${Math.max(2, h.share * 22)}px`, opacity: 0.3 + h.share * 0.7 }}
          />
        ))}
      </div>
      <span className="num">{Math.round(share * 100)}%</span>
    </div>
  );
}

function MachineCard({
  agent,
  hours,
  onRemove,
}: {
  agent: Agent;
  hours?: HourShare[];
  onRemove?: () => void;
}) {
  const { fleet, now } = useLive();
  return (
    <article aria-label={agent.name} className="card flex flex-col gap-3.5 px-6 py-5">
      <div className="flex items-center gap-2.5">
        <span className="font-medium text-[16px]">{agent.name}</span>
        <span
          className={`flex items-center gap-2 text-[12.5px] ${agent.online ? "text-ok" : "text-attn"}`}
        >
          <Dot tone={agent.online ? "ok" : "attn"} />
          {agent.online
            ? "Online"
            : agent.lastSeenAt
              ? `Offline since ${clock(ms(agent.lastSeenAt))}`
              : "Never connected"}
        </span>
        {onRemove && (
          <button
            type="button"
            aria-label={`Remove ${agent.name}`}
            className="ml-auto text-[12.5px] text-dim hover:text-attn"
            onClick={onRemove}
          >
            Remove
          </button>
        )}
      </div>
      <div className="flex flex-wrap gap-x-4 gap-y-1 text-[12.5px] text-dim">
        {agent.arch && <span>{agent.arch}</span>}
        <span>
          runs <code>{agent.pools.join(", ")}</code>
        </span>
        {agent.cache && <span>cache on</span>}
        {agent.version && <span className="num">agent {agent.version}</span>}
        <span>
          added{" "}
          {new Date(ms(agent.createdAt) ?? now).toLocaleDateString(undefined, {
            month: "short",
            day: "numeric",
          })}
        </span>
      </div>
      {agent.online && (
        <div className="grid grid-cols-[repeat(auto-fill,minmax(200px,1fr))] gap-2.5">
          {slots(fleet, agent).map((slot, i) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: a slot is a position on the machine
            <SlotCell key={i} slot={slot} now={now} detail />
          ))}
        </div>
      )}
      {hours && <BusyChart hours={hours} />}
    </article>
  );
}

// Machines answers: what runs my jobs, is there room, and is every machine healthy?
export function MachinesPage() {
  const { fleet, now, session, addMachine } = useLive();
  // Only admins add and remove machines: an enrolled machine gets the org's jobs and their secrets.
  const admin = session?.admin ?? false;
  const [removing, setRemoving] = useState<Agent>();
  const history = useHistory(day);
  const jobs = history.jobs && mergeJobs(history.jobs, fleet.jobs);

  return (
    <Page
      verdict={machinesVerdict(fleet)}
      actions={
        admin && (
          <Button look="primary" onClick={() => addMachine()}>
            Add machine
          </Button>
        )
      }
    >
      <Explainer />
      <Section title="Labels" hint="From pools.yaml on the control plane. Change them there.">
        <div className="grid gap-4 md:grid-cols-2">
          {fleet.pools.map((pool) => (
            <LabelCard key={pool.name} pool={pool} />
          ))}
        </div>
        {fleet.pools.length === 0 && (
          <p className="text-dim">No labels yet. Define them in pools.yaml.</p>
        )}
      </Section>
      <Section
        title="Machines"
        hint="Computers running the Freelane agent. They dial out, so nothing is exposed."
      >
        <div className="grid gap-4 md:grid-cols-2">
          {fleet.agents.map((agent) => (
            <MachineCard
              key={agent.id}
              agent={agent}
              hours={jobs && busyByHour(jobs, agent, now)}
              onRemove={admin ? () => setRemoving(agent) : undefined}
            />
          ))}
          {admin && (
            <button
              type="button"
              onClick={() => addMachine()}
              className="card flex min-h-[160px] flex-col items-start justify-center gap-1.5 border-[1.5px] border-attn/45 border-dashed bg-attn/3 px-6 py-5 text-left transition-colors hover:bg-attn/6"
            >
              <span className="font-medium text-[16px] text-attn">+ Add a machine</span>
              <span className="max-w-[380px] text-[13px] text-dim">
                Any Linux computer with Docker works.
              </span>
            </button>
          )}
        </div>
        {!admin && fleet.agents.length === 0 && (
          <p className="text-dim">No machines yet. An admin adds them.</p>
        )}
      </Section>
      <RemoveDialog agent={removing} onClose={() => setRemoving(undefined)} />
    </Page>
  );
}

function RemoveDialog({ agent, onClose }: { agent?: Agent; onClose: () => void }) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const close = () => {
    setError("");
    onClose();
  };

  async function remove() {
    if (!agent) return;
    setBusy(true);
    try {
      await agentsClient.revokeAgent({ id: agent.id });
      close();
    } catch (e) {
      setError(ConnectError.from(e).rawMessage);
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal
      open={agent !== undefined}
      onOpenChange={(open) => !open && close()}
      title={`Remove ${agent?.name ?? ""}?`}
    >
      <p className="text-dim">
        Its credential stops working at once and the control plane forgets its runners. To bring the
        machine back, add it again.
      </p>
      {error && <p className="text-attn">{error}</p>}
      <div className="flex justify-end gap-2">
        <button type="button" className={buttonClass()} onClick={close}>
          Keep it
        </button>
        <button type="button" disabled={busy} className={buttonClass("primary")} onClick={remove}>
          Remove
        </button>
      </div>
    </Modal>
  );
}
