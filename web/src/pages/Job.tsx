import { Code, ConnectError } from "@connectrpc/connect";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { fleetClient } from "../api";
import {
  duration,
  githubRunUrl,
  jobState,
  jobTitle,
  jobVerdict,
  machinesFor,
  ms,
  phases,
  slots,
} from "../fleet/derive";
import type { Job } from "../gen/freelane/v1/fleet_pb";
import { useLive, useNow } from "../live";
import { Button, Dot } from "../ui/atoms";
import { useKeys } from "../ui/keys";
import { Page, Section } from "../ui/Page";
import { Chassis } from "../views/Chassis";

function parseId(raw: string): bigint | undefined {
  return /^\d{1,19}$/.test(raw) ? BigInt(raw) : undefined;
}

type Lookup = { job?: Job; state: "loading" | "found" | "missing" | "failed" };

// useJob reads a job from the live fleet, or from history when it has left it.
function useJob(id: bigint | undefined, live: Job | undefined): Lookup {
  const [old, setOld] = useState<Lookup>({ state: "loading" });
  useEffect(() => {
    if (live || id === undefined) return;
    let current = true;
    setOld({ state: "loading" });
    fleetClient.getJob({ id }).then(
      (resp) => current && setOld({ job: resp.job, state: "found" }),
      (error) =>
        current &&
        setOld({ state: ConnectError.from(error).code === Code.NotFound ? "missing" : "failed" }),
    );
    return () => {
      current = false;
    };
  }, [id, live]);
  if (live) return { job: live, state: "found" };
  if (id === undefined) return { state: "missing" };
  return old.job && old.job.id !== id ? { state: "loading" } : old;
}

// Each phase keeps its color wherever it appears: grey GitHub, amber Freelane, lime the job.
const queued = { bar: "bg-ink/12", dot: "bg-ink/35" };
const phaseLook: Record<string, { bar: string; dot: string }> = {
  Queued: queued,
  "Queued on GitHub": queued,
  "Waiting for a machine": { bar: "hatch border border-attn/50 text-attn", dot: "bg-attn" },
  Running: { bar: "border border-run/50 bg-run/20", dot: "bg-run" },
};

// Job answers: did it wait on Freelane or on itself, and where do I look next?
export function JobPage() {
  const { jobId } = useParams({ from: "/jobs/$jobId" });
  const { fleet, session, addMachine } = useLive();
  const now = useNow();
  const navigate = useNavigate();
  const id = parseId(jobId);
  const { job, state } = useJob(
    id,
    fleet.jobs.find((j) => j.id === id),
  );
  useKeys([{ keys: "Escape", label: "Back", group: "Lists", run: () => navigate({ to: "/" }) }]);
  const above = (
    <nav aria-label="Breadcrumb" className="mb-3 text-[13px] text-faint">
      <Link to="/" className="text-dim hover:text-ink">
        Now
      </Link>{" "}
      / {job ? jobTitle(job) : `job ${jobId}`}
    </nav>
  );

  if (!job) {
    const verdicts = {
      loading: { tone: "run", label: "Job", title: "Loading…", sub: "" },
      missing: {
        tone: "ok",
        label: "Job",
        title: "Job not found",
        sub: "Jobs older than the retention period are gone.",
      },
      failed: {
        tone: "attn",
        label: "Job",
        title: "Can't load this job",
        sub: "The control plane didn't answer. Try again.",
      },
      found: { tone: "ok", label: "Job", title: "Job not found", sub: "" },
    } as const;
    return <Page above={above} verdict={verdicts[state]} />;
  }

  const url = githubRunUrl(job);
  const parts = phases(job, now);
  const total = parts.reduce((sum, p) => sum + p.ms, 0);
  const agent = fleet.agents.find((a) => a.id === job.agentId);
  const bays = agent ? slots(fleet, agent) : [];
  const waiting = jobState(job) === "waiting";
  const noMachine = waiting && machinesFor(fleet, job.pool).length === 0;

  return (
    <Page
      above={above}
      showStatus={false}
      verdict={jobVerdict(job, fleet, now)}
      actions={
        <>
          {noMachine && session?.admin && (
            <Button look="primary" onClick={() => addMachine(job.pool)}>
              Add a machine for {job.pool}
            </Button>
          )}
          {url && (
            <Button look={jobState(job) === "failed" ? "primary" : "secondary"} href={url}>
              Open on GitHub ↗
            </Button>
          )}
        </>
      }
    >
      <div className="grid gap-6 lg:grid-cols-[minmax(0,1.75fr)_minmax(0,1fr)]">
        <div className="flex min-w-0 flex-col gap-6">
          <Section
            title="Where the time went"
            aside={<span className="num text-[13px] text-dim">{duration(total)}</span>}
          >
            <div className="card px-5">
              {total > 0 && (
                <div aria-hidden className="my-5 flex h-5 overflow-hidden rounded-sm">
                  {parts.map((p) => (
                    <span
                      key={p.label}
                      className={phaseLook[p.label]?.bar}
                      style={{ width: `${(p.ms / total) * 100}%` }}
                    />
                  ))}
                </div>
              )}
              <dl>
                {parts.map((p, i) => (
                  <div
                    key={p.label}
                    className="flex items-center gap-3 border-line border-t py-4 text-[13px]"
                  >
                    <dt className="flex items-center gap-3">
                      <span
                        aria-hidden
                        className={`size-2 rounded-sm ${phaseLook[p.label]?.dot}`}
                      />
                      {p.label}
                    </dt>
                    {!job.finishedAt && i === parts.length - 1 && (
                      <dd className="text-[12px] text-faint">In progress</dd>
                    )}
                    <dd className="num ml-auto shrink-0">{duration(p.ms)}</dd>
                  </div>
                ))}
              </dl>
              {!parts.length && <p className="py-5 text-dim">Timing data unavailable.</p>}
            </div>
          </Section>
          <Section title="Details">
            <dl className="card grid gap-5 p-5 text-[13px] sm:grid-cols-2">
              {[
                ["Repository", job.repository],
                ["Workflow", job.workflow],
                ["Job", job.name],
                ["Event", job.event],
                ["Run", job.runId > 0n ? `#${job.runId}` : ""],
                [
                  job.finishedAt ? "Finished" : "Queued",
                  localTime(ms(job.finishedAt ?? job.queuedAt)),
                ],
              ].map(([term, value]) => (
                <div key={term} className="min-w-0">
                  <dt className="mb-1 text-[12px] text-faint">{term}</dt>
                  <dd>{value || "—"}</dd>
                </div>
              ))}
            </dl>
          </Section>
        </div>
        <Section title="Machine">
          <div className="card divide-y divide-line">
            {agent ? (
              <Link
                to="/machines"
                search={{ machine: agent.id }}
                aria-label={agent.name}
                className="group flex flex-col items-center px-5 pb-5"
              >
                <div className="w-3/5 max-w-[196px]">
                  <Chassis
                    online={agent.online}
                    slots={bays}
                    highlight={bays.findIndex((slot) => slot.job?.id === job.id)}
                  />
                </div>
                <span className="font-medium text-[16px] group-hover:underline">{agent.name}</span>
                <span className="mt-1 flex items-center gap-2 text-[12px] text-dim">
                  <Dot tone={agent.online ? "ok" : "attn"} />
                  {agent.online ? "Online now" : "Offline now"} · {agent.arch}
                </span>
              </Link>
            ) : (
              <p className="p-5 text-dim">
                {job.agentId
                  ? "Removed machine"
                  : waiting
                    ? "Waiting for a machine"
                    : "No machine recorded"}
              </p>
            )}
            <dl className="grid gap-4 p-5 text-[13px]">
              <div>
                <dt className="mb-1 text-[12px] text-faint">Label</dt>
                <dd>
                  <Link to="/machines" search={{ label: job.pool }} className="num hover:underline">
                    {job.pool}
                  </Link>
                </dd>
              </div>
              <div>
                <dt className="mb-1 text-[12px] text-faint">Container</dt>
                <dd className="num">{job.runner || "—"}</dd>
              </div>
            </dl>
          </div>
        </Section>
      </div>
    </Page>
  );
}

function localTime(t: number | undefined) {
  return t === undefined ? "" : new Date(t).toLocaleString();
}
