import { archFor } from "./platform";
import type { FreelaneConfig, JobConfig, ProviderConfig, RouteContext, RunnerArch, RunnerOption, WorkstationOffer } from "./types";

type FetchLike = (url: string, init?: { method?: string; headers?: Record<string, string>; body?: string }) => Promise<{
  ok: boolean;
  status: number;
  statusText: string;
  json(): Promise<unknown>;
}>;

export function isSelfHosted(provider: ProviderConfig | undefined): boolean {
  return provider?.kind === "self_hosted";
}

export function selfHostedLabels(provider: ProviderConfig): string[] {
  if (provider.labels?.length) return provider.labels;
  if (Array.isArray(provider.runner)) return provider.runner;
  if (typeof provider.runner === "string") return [provider.runner];
  return [];
}

/** Why a self-hosted pool can't take this job, or undefined when it can. */
export function selfHostedSkipReason(
  provider: ProviderConfig,
  job: JobConfig,
  context: RouteContext = {}
): string | undefined {
  if (context.repositoryPrivate === false && !provider.allow_public) return "public repository";
  if (context.forkPullRequest) return "pull request from a fork";
  if (job.needs_docker) return "job needs Docker";
  if (provider.workstations) return context.workstationRefusal ?? workstationSkipReason(provider, job);
  if (provider.os && provider.os !== job.os) return `pool serves ${provider.os}`;
  const poolArch = archFor(provider.os, provider.arch);
  if (poolArch !== archFor(job.os, job.arch)) return `pool serves ${poolArch}`;
  if (job.os_version !== undefined && provider.os_version !== job.os_version) return `pool doesn't serve ${job.os} ${job.os_version}`;
  if (provider.vcpu !== undefined && (job.min_vcpu ?? 0) > provider.vcpu) return `pool has ${provider.vcpu} vCPU`;
  if (selfHostedSlots(provider) <= 0) return "no free runner";
  return undefined;
}

/** Free slots plus allowed queue. Live state wins over the configured concurrency. */
export function selfHostedSlots(provider: ProviderConfig): number {
  const free = provider.free_slots ?? provider.max_concurrency ?? 1;
  return free + (provider.max_queue ?? 0);
}

/** The free workstation offer that runs the job, if any. */
function workstationFor(provider: ProviderConfig, job: JobConfig): WorkstationOffer | undefined {
  return platformOffers(provider, job).find((offer) => offer.free_slots + (provider.max_queue ?? 0) > 0);
}

function platformOffers(provider: ProviderConfig, job: JobConfig): WorkstationOffer[] {
  const arch = archFor(job.os, job.arch);
  return (provider.workstation_offers ?? []).filter((offer) =>
    offer.os === job.os && offer.arch === arch && (job.os_version === undefined || offer.os_version === job.os_version)
  );
}

function workstationSkipReason(provider: ProviderConfig, job: JobConfig): string | undefined {
  if (!provider.workstation_offers?.length) return "none of your workstations is online and free to take jobs";
  if (!platformOffers(provider, job).length) {
    return `none of your workstations runs ${job.os}${job.os_version ? ` ${job.os_version}` : ""} on ${archFor(job.os, job.arch)}`;
  }
  return workstationFor(provider, job) ? undefined : "your workstations are busy";
}

export function selfHostedRunner(
  providerId: string,
  provider: ProviderConfig,
  job: JobConfig,
  context?: RouteContext
): RunnerOption | undefined {
  if (selfHostedSkipReason(provider, job, context)) return undefined;
  // No skip reason means a free workstation offer exists.
  const labels = provider.workstations ? [workstationFor(provider, job)!.pool] : selfHostedLabels(provider);
  if (!labels.length) return undefined;
  return {
    provider: providerId,
    runner: labels,
    vcpu: provider.vcpu ?? job.min_vcpu ?? 2,
    quotaBurn: 0,
    quotaUnit: "unlimited"
  };
}

/** Take one slot after a job is planned onto the pool, or onto the workstation pool it was given. */
export function consumeSelfHostedSlot(provider: ProviderConfig, runner: string | string[]): void {
  if (provider.workstations) {
    const pool = Array.isArray(runner) ? runner[0] : runner;
    provider.workstation_offers = provider.workstation_offers?.map((offer) => offer.pool === pool ? { ...offer, free_slots: offer.free_slots - 1 } : offer);
    return;
  }
  provider.free_slots = (provider.free_slots ?? provider.max_concurrency ?? 1) - 1;
}

export interface CapacityOptions {
  repo: string;
  /** Mints the workflow's GitHub OIDC token for an audience. Freelane pools need it. */
  idToken?: (audience: string) => Promise<string>;
  /** Token that can read Actions jobs in the repository (github.token works). */
  token?: string;
  /** Token that can list self-hosted runners (GitHub App or PAT). Enables live runner state. */
  runnersToken?: string;
  apiUrl?: string;
  fetchImpl?: FetchLike;
}

interface Runner {
  status?: string;
  busy?: boolean;
  labels?: Array<{ name?: string }>;
}

interface Job {
  status?: string;
  labels?: string[];
}

/**
 * Sets free_slots on each self-hosted provider.
 * Freelane pools (freelane_url): the control plane's count, read with the workflow's OIDC token.
 * With runnersToken: idle online runners carrying the labels, minus this repository's queued jobs for them.
 * Without: max_concurrency minus this repository's queued and running jobs for the labels.
 */
export async function applySelfHostedCapacity(config: FreelaneConfig, options: CapacityOptions): Promise<FreelaneConfig> {
  const entries = Object.entries(config.providers).filter(([, provider]) => isSelfHosted(provider) && provider.enabled !== false);
  if (!entries.length) return config;

  const apiUrl = (options.apiUrl ?? "https://api.github.com").replace(/\/$/, "");
  const fetchImpl = options.fetchImpl ?? fetch;
  const [owner] = options.repo.split("/");
  let activeJobs: Job[] | undefined;

  const providers = { ...config.providers };
  for (const [id, provider] of entries) {
    if (provider.workstations) {
      providers[id] = { ...provider, workstation_offers: await freelaneWorkstations(provider, options, fetchImpl) };
      continue;
    }
    if (provider.freelane_url) {
      providers[id] = { ...provider, free_slots: await freelaneCapacity(provider, options, fetchImpl) };
      continue;
    }
    if (!options.runnersToken && provider.require_runner_state) {
      providers[id] = closed(provider);
      continue;
    }

    const labels = selfHostedLabels(provider);
    activeJobs ??= await listActiveJobs(apiUrl, options.repo, headers(options.token), fetchImpl);
    const matching = activeJobs.filter((job) => hasLabels(job.labels ?? [], labels));
    let free: number;
    if (options.runnersToken) {
      const path = provider.scope === "org" ? `orgs/${provider.owner ?? owner}` : `repos/${options.repo}`;
      const runners = await listRunners(apiUrl, path, headers(options.runnersToken), fetchImpl);
      const online = runners.filter((runner) =>
        runner.status === "online" && hasLabels((runner.labels ?? []).map((label) => label.name ?? ""), labels)
      );
      const queued = matching.filter((job) => job.status === "queued").length;
      free = online.filter((runner) => !runner.busy).length - queued;
    } else {
      free = (provider.max_concurrency ?? 1) - matching.length;
    }
    providers[id] = { ...provider, free_slots: free };
  }
  return { ...config, providers };
}

/** The pool's name on the control plane: its scale set, which is also its only runs-on label. */
export function freelanePool(provider: ProviderConfig): string | undefined {
  if (provider.pool) return provider.pool;
  const labels = selfHostedLabels(provider);
  return labels.length === 1 ? labels[0] : undefined;
}

/** Asks a Freelane control plane how many jobs the pool can take now. */
async function freelaneCapacity(provider: ProviderConfig, options: CapacityOptions, fetchImpl: FetchLike): Promise<number> {
  const pool = freelanePool(provider);
  if (!pool) throw new Error("a Freelane pool needs pool, or a single label naming it");
  const body = await callFreelane(provider, options, fetchImpl, "GetCapacity", { pool }, `pool ${pool}`);
  // Protobuf JSON leaves out zero.
  const free = body.freeSlots ?? 0;
  if (typeof free !== "number") throw new Error(`Freelane at ${provider.freelane_url} sent a malformed capacity`);
  return free;
}

// The control plane names architectures as Go does.
const GOARCH: Record<string, RunnerArch> = { amd64: "x64", arm64: "arm64" };

/** Asks a Freelane control plane what the workflow actor's own computers can run now. */
async function freelaneWorkstations(provider: ProviderConfig, options: CapacityOptions, fetchImpl: FetchLike): Promise<WorkstationOffer[]> {
  const body = await callFreelane(provider, options, fetchImpl, "ListWorkstations", {}, "workstations");
  const offers = Array.isArray(body.offers) ? body.offers : [];
  return offers.flatMap((offer: unknown) => {
    if (!isRecord(offer) || typeof offer.pool !== "string" || !["linux", "macos", "windows"].includes(String(offer.os))) return [];
    const arch = GOARCH[String(offer.arch)];
    if (!arch) return [];
    const version = typeof offer.osVersion === "string" && offer.osVersion ? offer.osVersion : undefined;
    return [{
      pool: offer.pool,
      os: offer.os as WorkstationOffer["os"],
      arch,
      ...(version ? { os_version: version } : {}),
      free_slots: typeof offer.freeSlots === "number" ? offer.freeSlots : 0
    }];
  });
}

async function callFreelane(
  provider: ProviderConfig,
  options: CapacityOptions,
  fetchImpl: FetchLike,
  method: string,
  request: Record<string, unknown>,
  what: string
): Promise<Record<string, unknown>> {
  if (!options.idToken) throw new Error(`reading Freelane ${what} needs the workflow permission id-token: write`);
  // The control plane only accepts tokens minted for its own address.
  const origin = new URL(provider.freelane_url ?? "").origin;
  const token = await options.idToken(origin);
  const response = await fetchImpl(`${origin}/freelane.v1.CapacityService/${method}`, {
    method: "POST",
    headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json", "Connect-Protocol-Version": "1" },
    body: JSON.stringify(request)
  });
  const body = await response.json().catch(() => undefined);
  if (!response.ok) {
    const message = isRecord(body) && typeof body.message === "string" ? body.message : response.statusText;
    throw new Error(`Freelane at ${origin} refused ${what}: ${response.status} ${message}`);
  }
  return isRecord(body) ? body : {};
}

/** Marks every self-hosted provider that needs live runner state as full. */
export function withoutRunnerState(config: FreelaneConfig): FreelaneConfig {
  return {
    ...config,
    providers: Object.fromEntries(Object.entries(config.providers).map(([id, provider]) =>
      [id, isSelfHosted(provider) && provider.require_runner_state ? closed(provider) : provider]
    ))
  };
}

function closed(provider: ProviderConfig): ProviderConfig {
  return { ...provider, free_slots: 0, max_queue: 0 };
}

/** Reads repository visibility and fork status from the workflow event payload. */
/** Who started a run, from the runner's GITHUB_EVENT_NAME, GITHUB_ACTOR and GITHUB_TRIGGERING_ACTOR. */
export interface RunStarter {
  eventName?: string;
  actor?: string;
  triggeringActor?: string;
}

export function routeContextFromEvent(event: unknown, run?: RunStarter): RouteContext {
  const payload = isRecord(event) ? event : {};
  const repository = isRecord(payload.repository) ? payload.repository : {};
  const pullRequest = isRecord(payload.pull_request) ? payload.pull_request : undefined;
  const head = pullRequest && isRecord(pullRequest.head) && isRecord(pullRequest.head.repo) ? pullRequest.head.repo : undefined;
  const fork = head ? head.fork === true || (typeof head.full_name === "string" && head.full_name !== repository.full_name) : false;
  const author = pullRequest && isRecord(pullRequest.user) && typeof pullRequest.user.login === "string" ? pullRequest.user.login : undefined;
  return {
    // Fail closed: anything but an explicit private: true counts as public.
    repositoryPrivate: repository.private === true,
    forkPullRequest: fork,
    ...(run && { workstationRefusal: workstationRefusal(run, author) })
  };
}

/**
 * Why a run isn't the actor's own work: workstations take only a push by the actor, or a pull
 * request they wrote, that no one else re-ran. The control plane refuses anything else too.
 */
function workstationRefusal(run: RunStarter, pullRequestAuthor: string | undefined): string | undefined {
  const actor = run.actor?.toLowerCase();
  if (run.eventName !== "push" && run.eventName !== "pull_request") {
    return `workstations take pushes and pull requests, not ${run.eventName ?? "unknown"} runs`;
  }
  if (!actor) return "GitHub named no actor for this run";
  if (run.triggeringActor?.toLowerCase() !== actor) return `${run.triggeringActor ?? "someone else"} re-ran ${run.actor}'s run`;
  if (run.eventName === "pull_request" && pullRequestAuthor?.toLowerCase() !== actor) {
    return `the pull request is ${pullRequestAuthor ?? "someone else"}'s`;
  }
  return undefined;
}

function hasLabels(have: string[], want: string[]): boolean {
  const lower = new Set(have.map((label) => label.toLowerCase()));
  return want.every((label) => lower.has(label.toLowerCase()));
}

async function listActiveJobs(apiUrl: string, repo: string, requestHeaders: Record<string, string>, fetchImpl: FetchLike): Promise<Job[]> {
  const jobs: Job[] = [];
  for (const status of ["queued", "in_progress"]) {
    const runs = await getJson<{ workflow_runs?: Array<{ id: number }> }>(
      fetchImpl,
      `${apiUrl}/repos/${repo}/actions/runs?status=${status}&per_page=100`,
      requestHeaders
    );
    for (const run of runs.workflow_runs ?? []) {
      const page = await getJson<{ jobs?: Job[] }>(fetchImpl, `${apiUrl}/repos/${repo}/actions/runs/${run.id}/jobs?per_page=100`, requestHeaders);
      jobs.push(...(page.jobs ?? []).filter((job) => job.status === "queued" || job.status === "in_progress"));
    }
  }
  return jobs;
}

async function listRunners(apiUrl: string, path: string, requestHeaders: Record<string, string>, fetchImpl: FetchLike): Promise<Runner[]> {
  const runners: Runner[] = [];
  for (let page = 1; ; page += 1) {
    const response = await getJson<{ runners?: Runner[] }>(fetchImpl, `${apiUrl}/${path}/actions/runners?per_page=100&page=${page}`, requestHeaders);
    const batch = response.runners ?? [];
    runners.push(...batch);
    if (batch.length < 100) return runners;
  }
}

async function getJson<T>(fetchImpl: FetchLike, url: string, requestHeaders: Record<string, string>): Promise<T> {
  const response = await fetchImpl(url, { headers: requestHeaders });
  if (!response.ok) throw new Error(`GitHub API request failed: ${response.status} ${response.statusText}`);
  return response.json() as Promise<T>;
}

function headers(token: string | undefined): Record<string, string> {
  const result: Record<string, string> = { Accept: "application/vnd.github+json", "User-Agent": "freelane-ci" };
  if (token) result.Authorization = `Bearer ${token}`;
  return result;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}
