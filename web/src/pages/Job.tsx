import { Code, ConnectError } from "@connectrpc/connect";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { fleetClient } from "../api";
import {
  agentName,
  duration,
  githubRunUrl,
  jobState,
  jobTitle,
  jobVerdict,
  machinesFor,
  phases,
} from "../fleet/derive";
import type { Job } from "../gen/freelane/v1/fleet_pb";
import { useLive } from "../live";
import { Button } from "../ui/atoms";
import { useKeys } from "../ui/keys";
import { Page, Section } from "../ui/Page";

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
  return old;
}

// Each phase keeps its color wherever it appears: grey GitHub, amber Freelane, blue the job.
const phaseLook: Record<string, { bar: string; dot: string }> = {
  "Queued on GitHub": { bar: "bg-ink/12", dot: "bg-ink/35" },
  "Waiting for a machine": { bar: "hatch border border-attn/50 text-attn", dot: "bg-attn" },
  Running: { bar: "border border-run/50 bg-run/20", dot: "bg-run" },
};

// Job answers: did it wait on Freelane or on itself, and where do I look next?
export function JobPage() {
  const { jobId } = useParams({ from: "/jobs/$jobId" });
  const { fleet, now, session, addMachine } = useLive();
  const navigate = useNavigate();
  const id = parseId(jobId);
  const { job, state } = useJob(
    id,
    fleet.jobs.find((j) => j.id === id),
  );
  useKeys([{ keys: "Escape", label: "Back", group: "Lists", run: () => navigate({ to: "/" }) }]);
  const above = (
    <nav aria-label="Breadcrumb" className="text-[13px] text-faint">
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
  const waiting = jobState(job) === "waiting";
  const noMachine = waiting && machinesFor(fleet, job.pool).length === 0;

  return (
    <Page
      above={above}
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
      <Section
        title="Where the time went"
        aside={<span className="num text-[13px] text-faint">{duration(total)}</span>}
      >
        <div className="card flex flex-col gap-4 px-6 py-5">
          <div aria-hidden className="flex h-11 gap-1">
            {parts.map((p) => (
              <div
                key={p.label}
                className={`flex min-w-[6px] items-center overflow-hidden rounded-[8px] px-3 text-[12.5px] ${phaseLook[p.label]?.bar ?? ""}`}
                style={{ flexGrow: Math.max(p.ms, total * 0.02) }}
              >
                <span className="truncate text-ink">{p.ms > total * 0.2 ? p.label : ""}</span>
              </div>
            ))}
          </div>
          <dl className="grid gap-4 sm:grid-cols-3">
            {parts.map((p, i) => (
              <div key={p.label}>
                <dt className="flex items-center gap-2 text-[13px]">
                  <span
                    aria-hidden
                    className={`size-2 rounded-full ${phaseLook[p.label]?.dot ?? ""}`}
                  />
                  {p.label}
                </dt>
                <dd
                  className={`num mt-0.5 text-[13px] ${p.label === "Waiting for a machine" && waiting ? "text-attn" : "text-dim"}`}
                >
                  {duration(p.ms)}
                  {!job.finishedAt && i === parts.length - 1 ? " and counting" : ""}
                </dd>
              </div>
            ))}
          </dl>
          <p className="border-line border-t pt-3.5 text-[13px] text-dim">
            A long amber bar is Freelane: the job waited for a machine, so look at Machines. A long
            blue bar is the job itself: its log on GitHub says why.
          </p>
        </div>
      </Section>
      <Section title="Details">
        <dl className="card grid gap-x-7 gap-y-5 px-6 py-5 sm:grid-cols-3">
          {[
            ["Repository", job.repository],
            ["Workflow", [job.workflow, job.event].filter(Boolean).join(" · ")],
            ["Job", job.name],
            ["Label", job.pool],
            [
              "Machine",
              agentName(fleet, job.agentId) ?? (job.agentId ? "Removed machine" : "None yet"),
            ],
            ["Container", job.runner || "None yet"],
          ].map(([term, value]) => (
            <div key={term}>
              <dt className="text-[12px] text-faint">{term}</dt>
              <dd className="mt-0.5 break-words">{value}</dd>
            </div>
          ))}
        </dl>
      </Section>
    </Page>
  );
}
