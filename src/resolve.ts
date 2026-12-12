import type { Candidate, FreelaneConfig, JobConfig, RouteContext, RoutingDecision } from "./types";
import { getRunnerOption } from "./providers";
import { quotaFor, roundQuota } from "./quota";
import { isSelfHosted, selfHostedLabels, selfHostedSkipReason } from "./self-hosted";

export function resolveFreelane(config: FreelaneConfig, jobId: string, context: RouteContext = {}): RoutingDecision {
  const job = config.jobs[jobId];
  if (!job) throw new Error(`unknown job: ${jobId}`);

  if (job.runner) {
    return directDecision(jobId, job);
  }

  const providerIds = job.providers ?? Object.keys(config.providers);
  const skipped = skippedSelfHosted(config, providerIds, job, context);
  const candidates = providerIds
    .map((id) => candidateFor(config, id, job, context))
    .filter((candidate): candidate is Candidate => Boolean(candidate));

  if (candidates.length === 0) {
    throw new Error(`no enabled provider can satisfy job: ${jobId}${skipped}`);
  }

  const free = candidates.find((candidate) => !candidate.paidRequired);
  if (free) return decision(jobId, free, `${selectedReason(config, free)}${skipped}`);

  const fallback = fallbackCandidate(config, job, candidates, context);
  if (fallback) return decision(jobId, fallback, `fallback to ${fallback.option.provider}; free quota unavailable${skipped}`);

  const paid = config.defaults?.paid ?? "avoid";
  if (paid === "forbid") {
    throw new Error(`free quota unavailable for job: ${jobId}`);
  }

  return decision(jobId, candidates[0], `selected ${candidates[0].option.provider}; free quota unavailable${skipped}`);
}

function selectedReason(config: FreelaneConfig, candidate: Candidate): string {
  const id = candidate.option.provider;
  if (config.providers[id]?.workstations) return `selected ${id}: your own computer is free`;
  if (isSelfHosted(config.providers[id])) return `selected self-hosted ${id} with a free runner`;
  return `selected ${id} within configured free quota`;
}

function skippedSelfHosted(config: FreelaneConfig, providerIds: string[], job: JobConfig, context: RouteContext): string {
  const notes = providerIds.flatMap((id) => {
    const provider = config.providers[id];
    if (!provider || provider.enabled === false || !isSelfHosted(provider)) return [];
    const reason = selfHostedLabels(provider).length || provider.workstations ? selfHostedSkipReason(provider, job, context) : "no labels configured";
    return reason ? [`${id} skipped: ${reason}`] : [];
  });
  return notes.length ? ` (${notes.join("; ")})` : "";
}

function candidateFor(config: FreelaneConfig, providerId: string, job: JobConfig, context: RouteContext): Candidate | undefined {
  const provider = config.providers[providerId];
  if (!provider || provider.enabled === false) return undefined;

  const option = getRunnerOption(providerId, provider, job, context);
  if (!option) return undefined;

  const reserve = config.defaults?.reserve?.[providerId] ?? 0;
  const quota = quotaFor(provider, option.quotaUnit, reserve);
  const available = quota.available;
  const paidRequired = quota.total !== Number.POSITIVE_INFINITY && available < option.quotaBurn;

  return { option, available, paidRequired };
}

function fallbackCandidate(config: FreelaneConfig, job: JobConfig, candidates: Candidate[], context: RouteContext): Candidate | undefined {
  const fallbackIds = config.defaults?.fallback?.providers ?? [];
  for (const id of fallbackIds) {
    const existing = candidates.find((candidate) => candidate.option.provider === id);
    if (existing) return existing;
    const fallback = candidateFor(config, id, job, context);
    if (fallback) return fallback;
  }
  return undefined;
}

function decision(jobId: string, candidate: Candidate, reason: string): RoutingDecision {
  const runner = candidate.option.runner;
  return {
    job: jobId,
    provider: candidate.option.provider,
    runner,
    label: typeof runner === "string" ? runner : undefined,
    runsOnJson: JSON.stringify(runner),
    reason,
    paidRequired: candidate.paidRequired,
    quotaUnit: candidate.option.quotaUnit,
    quotaBurn: roundQuota(candidate.option.quotaBurn),
    available: roundQuota(candidate.available)
  };
}

function directDecision(jobId: string, job: JobConfig): RoutingDecision {
  const runner = job.runner ?? "ubuntu-latest";
  return {
    job: jobId,
    provider: "manual",
    runner,
    label: typeof runner === "string" ? runner : undefined,
    runsOnJson: JSON.stringify(runner),
    reason: "selected job-specific runner",
    paidRequired: false,
    quotaUnit: "unlimited",
    quotaBurn: 0,
    available: Number.POSITIVE_INFINITY
  };
}
