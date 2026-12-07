import { useNavigate, useParams } from "@tanstack/react-router";
import { duration, githubRunUrl, jobState, jobVerdict, phases } from "../fleet/derive";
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

// Job answers: did it wait on the pool or on itself, and where do I look next?
export function JobPage() {
  const { jobId } = useParams({ from: "/jobs/$jobId" });
  const { fleet, now } = useLive();
  const navigate = useNavigate();
  const id = parseId(jobId);
  const job = fleet.jobs.find((j) => j.id === id);
  const back: Key = { keys: ["Escape"], label: "back", run: () => navigate({ to: "/" }) };

  if (!job) {
    return (
      <Page
        mode="job"
        verdict={{
          tone: "ok",
          title: "job not found",
          tail: ".",
          sub: "freelaned keeps live jobs and the last 100 finished since it started.",
        }}
        keys={[back]}
      />
    );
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
        {job.runner && <FactRow label="runner" value={job.runner} />}
      </Panel>
    </Page>
  );
}
