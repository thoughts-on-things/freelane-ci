import { Code, ConnectError } from "@connectrpc/connect";
import { useNavigate, useParams } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { fleetClient } from "../api";
import { duration, githubRunUrl, jobState, jobVerdict, phases } from "../fleet/derive";
import type { Job } from "../gen/freelane/v1/fleet_pb";
import { useLive } from "../live";
import { Action } from "../ui/atoms";
import { FactRow } from "../ui/FactRow";
import type { Key } from "../ui/keys";
import { Page } from "../ui/Page";
import { Panel } from "../ui/Panel";
import { jobMark } from "./rows";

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

// Job answers: did it wait on the pool or on itself, and where do I look next?
export function JobPage() {
  const { jobId } = useParams({ from: "/jobs/$jobId" });
  const { fleet, now } = useLive();
  const navigate = useNavigate();
  const id = parseId(jobId);
  const { job, state } = useJob(
    id,
    fleet.jobs.find((j) => j.id === id),
  );
  const back: Key = { keys: ["Escape"], label: "back", run: () => navigate({ to: "/" }) };

  if (!job) {
    const verdicts = {
      loading: { tone: "run", title: "loading", tail: "…", sub: "" },
      missing: {
        tone: "ok",
        title: "job not found",
        tail: ".",
        sub: "jobs older than the retention period are gone.",
      },
      failed: {
        tone: "attn",
        title: "can't load this job",
        tail: ".",
        sub: "the control plane did not answer. try again.",
      },
      found: { tone: "ok", title: "job not found", tail: ".", sub: "" },
    } as const;
    return <Page mode="job" verdict={verdicts[state]} keys={[back]} />;
  }

  const url = githubRunUrl(job);
  const parts = phases(job, now);
  const total = parts.reduce((sum, p) => sum + p.ms, 0);
  const live = !job.finishedAt;
  const keys: Key[] = [
    ...(url
      ? [{ keys: ["g"], label: "github", run: () => window.open(url, "_blank", "noreferrer") }]
      : []),
    back,
  ];

  return (
    <Page
      mode="job"
      verdict={jobVerdict(job, fleet, now)}
      keys={keys}
      actions={
        url && (
          <Action hotkey="g" href={url} primary={jobState(job) === "failed"}>
            open on github
          </Action>
        )
      }
    >
      <Panel title="time" meta={duration(total)}>
        {parts.map((p, i) => (
          <FactRow
            key={p.label}
            label={p.label}
            value={duration(p.ms)}
            share={total ? Math.round((p.ms / total) * 100) : 0}
            tone={live && i === parts.length - 1 ? "run" : "plain"}
            mark={<span className="text-ink/40">{i + 1}</span>}
          />
        ))}
      </Panel>
      <Panel title="job">
        <FactRow label="repository" value={job.repository} mark={jobMark(job)} />
        <FactRow label="workflow" value={job.workflow} note={job.event} />
        <FactRow label="job" value={job.name} />
        <FactRow label="pool" value={job.pool} />
        {job.runner && <FactRow label="runner" value={job.runner} />}
      </Panel>
    </Page>
  );
}
