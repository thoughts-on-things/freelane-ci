"use strict";
var __create = Object.create;
var __defProp = Object.defineProperty;
var __getOwnPropDesc = Object.getOwnPropertyDescriptor;
var __getOwnPropNames = Object.getOwnPropertyNames;
var __getProtoOf = Object.getPrototypeOf;
var __hasOwnProp = Object.prototype.hasOwnProperty;
var __export = (target, all) => {
  for (var name in all)
    __defProp(target, name, { get: all[name], enumerable: true });
};
var __copyProps = (to, from, except, desc) => {
  if (from && typeof from === "object" || typeof from === "function") {
    for (let key of __getOwnPropNames(from))
      if (!__hasOwnProp.call(to, key) && key !== except)
        __defProp(to, key, { get: () => from[key], enumerable: !(desc = __getOwnPropDesc(from, key)) || desc.enumerable });
  }
  return to;
};
var __toESM = (mod, isNodeMode, target) => (target = mod != null ? __create(__getProtoOf(mod)) : {}, __copyProps(
  // If the importer is in node compatibility mode or this is not an ESM
  // file that has been converted to a CommonJS file using a Babel-
  // compatible transform (i.e. "__esModule" has not been set), then set
  // "default" to the CommonJS "module.exports" for node compatibility.
  isNodeMode || !mod || !mod.__esModule ? __defProp(target, "default", { value: mod, enumerable: true }) : target,
  mod
));
var __toCommonJS = (mod) => __copyProps(__defProp({}, "__esModule", { value: true }), mod);

// src/index.ts
var index_exports = {};
__export(index_exports, {
  CONFIG_SCHEMA_URL: () => CONFIG_SCHEMA_URL,
  DEFAULT_ACTION_REF: () => DEFAULT_ACTION_REF,
  DEFAULT_USAGE_STATE: () => DEFAULT_USAGE_STATE,
  DEFAULT_WORKFLOW_OUTPUT: () => DEFAULT_WORKFLOW_OUTPUT,
  applySelfHostedCapacity: () => applySelfHostedCapacity,
  applyUsageState: () => applyUsageState,
  applyUsageStateIfPresent: () => applyUsageStateIfPresent,
  collectGitHubUsage: () => collectGitHubUsage,
  displayUnit: () => displayUnit,
  doctorConfig: () => doctorConfig,
  findConfigPath: () => findConfigPath,
  formatDecision: () => formatDecision,
  formatDoctor: () => formatDoctor,
  formatGitHubUsageState: () => formatGitHubUsageState,
  formatPlan: () => formatPlan,
  formatProviderList: () => formatProviderList,
  formatUsageReport: () => formatUsageReport,
  formatValidation: () => formatValidation,
  freelanePool: () => freelanePool,
  generateGitHubActionsWorkflow: () => generateGitHubActionsWorkflow,
  getRunnerOption: () => getRunnerOption,
  githubActionsAliases: () => githubActionsAliases,
  inferProvider: () => inferProvider,
  isSelfHosted: () => isSelfHosted,
  learnedEstimateMinutes: () => learnedEstimateMinutes,
  listProviders: () => listProviders,
  loadConfig: () => loadConfig,
  loadUsageState: () => loadUsageState,
  migrateGitHubActionsWorkflow: () => migrateGitHubActionsWorkflow,
  migrateGitHubActionsWorkflowContent: () => migrateGitHubActionsWorkflowContent,
  planFreelane: () => planFreelane,
  providerFactories: () => providerFactories,
  quotaFor: () => quotaFor,
  resolveFreelane: () => resolveFreelane,
  roundQuota: () => roundQuota,
  routeContextFromEvent: () => routeContextFromEvent,
  sanitizeOutputName: () => sanitizeOutputName,
  selfHostedSlots: () => selfHostedSlots,
  setupGitHubActions: () => setupGitHubActions,
  starterConfig: () => starterConfig,
  usageReport: () => usageReport,
  validateConfigFile: () => validateConfigFile,
  withoutRunnerState: () => withoutRunnerState,
  writeGitHubActionsWorkflow: () => writeGitHubActionsWorkflow,
  writeGitHubUsageState: () => writeGitHubUsageState,
  writeStarterConfig: () => writeStarterConfig
});
module.exports = __toCommonJS(index_exports);

// src/platform.ts
function archFor(os, arch) {
  return arch ?? (os === "macos" ? "arm64" : "x64");
}

// src/quota.ts
function quotaFor(provider, unit, reserve = 0) {
  const quota = rawQuotaFor(provider, unit);
  return {
    ...quota,
    available: quota.total - quota.used - reserve
  };
}
function rawQuotaFor(provider, unit) {
  if (provider.free_credit_usd_per_month !== void 0) {
    return { total: provider.free_credit_usd_per_month, used: provider.used_credit_usd ?? 0 };
  }
  if (provider.free_minutes_per_month !== void 0) {
    return { total: provider.free_minutes_per_month, used: provider.used_minutes ?? 0 };
  }
  if (provider.unit_minutes_per_month !== void 0 || unit === "unit_minutes") {
    return { total: provider.unit_minutes_per_month ?? 0, used: provider.used_unit_minutes ?? 0 };
  }
  return { total: Number.POSITIVE_INFINITY, used: 0 };
}
function quotaUnitForProvider(provider, fallback = "unlimited") {
  if (provider.free_credit_usd_per_month !== void 0) return "usd";
  if (provider.free_minutes_per_month !== void 0) return "minutes";
  if (provider.unit_minutes_per_month !== void 0) return "unit_minutes";
  return fallback;
}
function displayUnit(unit) {
  if (unit === "usd") return "usd";
  if (unit === "unit_minutes") return "unit-min";
  if (unit === "minutes") return "min";
  return "unlimited";
}
function roundQuota(value) {
  if (!Number.isFinite(value)) return value;
  return Math.round(value * 1e4) / 1e4;
}

// src/self-hosted.ts
function isSelfHosted(provider) {
  return provider?.kind === "self_hosted";
}
function selfHostedLabels(provider) {
  if (provider.labels?.length) return provider.labels;
  if (Array.isArray(provider.runner)) return provider.runner;
  if (typeof provider.runner === "string") return [provider.runner];
  return [];
}
function selfHostedSkipReason(provider, job, context = {}) {
  if (context.repositoryPrivate === false && !provider.allow_public) return "public repository";
  if (context.forkPullRequest) return "pull request from a fork";
  if (job.needs_docker) return "job needs Docker";
  if (provider.workstations) return context.workstationRefusal ?? workstationSkipReason(provider, job);
  if (provider.os && provider.os !== job.os) return `pool serves ${provider.os}`;
  const poolArch = archFor(provider.os, provider.arch);
  if (poolArch !== archFor(job.os, job.arch)) return `pool serves ${poolArch}`;
  if (job.os_version !== void 0 && provider.os_version !== job.os_version) return `pool doesn't serve ${job.os} ${job.os_version}`;
  if (provider.vcpu !== void 0 && (job.min_vcpu ?? 0) > provider.vcpu) return `pool has ${provider.vcpu} vCPU`;
  if (selfHostedSlots(provider) <= 0) return "no free runner";
  return void 0;
}
function selfHostedSlots(provider) {
  const free = provider.free_slots ?? provider.max_concurrency ?? 1;
  return free + (provider.max_queue ?? 0);
}
function workstationFor(provider, job) {
  return platformOffers(provider, job).find((offer) => offer.free_slots + (provider.max_queue ?? 0) > 0);
}
function platformOffers(provider, job) {
  const arch = archFor(job.os, job.arch);
  return (provider.workstation_offers ?? []).filter(
    (offer) => offer.os === job.os && offer.arch === arch && (job.os_version === void 0 || offer.os_version === job.os_version)
  );
}
function workstationSkipReason(provider, job) {
  if (!provider.workstation_offers?.length) return "none of your workstations is online and free to take jobs";
  if (!platformOffers(provider, job).length) {
    return `none of your workstations runs ${job.os}${job.os_version ? ` ${job.os_version}` : ""} on ${archFor(job.os, job.arch)}`;
  }
  return workstationFor(provider, job) ? void 0 : "your workstations are busy";
}
function selfHostedRunner(providerId, provider, job, context) {
  if (selfHostedSkipReason(provider, job, context)) return void 0;
  const labels = provider.workstations ? [workstationFor(provider, job).pool] : selfHostedLabels(provider);
  if (!labels.length) return void 0;
  return {
    provider: providerId,
    runner: labels,
    vcpu: provider.vcpu ?? job.min_vcpu ?? 2,
    quotaBurn: 0,
    quotaUnit: "unlimited"
  };
}
function consumeSelfHostedSlot(provider, runner) {
  if (provider.workstations) {
    const pool = Array.isArray(runner) ? runner[0] : runner;
    provider.workstation_offers = provider.workstation_offers?.map((offer) => offer.pool === pool ? { ...offer, free_slots: offer.free_slots - 1 } : offer);
    return;
  }
  provider.free_slots = (provider.free_slots ?? provider.max_concurrency ?? 1) - 1;
}
async function applySelfHostedCapacity(config, options) {
  const entries = Object.entries(config.providers).filter(([, provider]) => isSelfHosted(provider) && provider.enabled !== false);
  if (!entries.length) return config;
  const apiUrl = (options.apiUrl ?? "https://api.github.com").replace(/\/$/, "");
  const fetchImpl = options.fetchImpl ?? fetch;
  const [owner] = options.repo.split("/");
  let activeJobs;
  const providers2 = { ...config.providers };
  for (const [id, provider] of entries) {
    if (provider.workstations) {
      providers2[id] = { ...provider, workstation_offers: await freelaneWorkstations(provider, options, fetchImpl) };
      continue;
    }
    if (provider.freelane_url) {
      providers2[id] = { ...provider, free_slots: await freelaneCapacity(provider, options, fetchImpl) };
      continue;
    }
    if (!options.runnersToken && provider.require_runner_state) {
      providers2[id] = closed(provider);
      continue;
    }
    const labels = selfHostedLabels(provider);
    activeJobs ??= await listActiveJobs(apiUrl, options.repo, headers(options.token), fetchImpl);
    const matching = activeJobs.filter((job) => hasLabels(job.labels ?? [], labels));
    let free;
    if (options.runnersToken) {
      const path = provider.scope === "org" ? `orgs/${provider.owner ?? owner}` : `repos/${options.repo}`;
      const runners = await listRunners(apiUrl, path, headers(options.runnersToken), fetchImpl);
      const online = runners.filter(
        (runner) => runner.status === "online" && hasLabels((runner.labels ?? []).map((label) => label.name ?? ""), labels)
      );
      const queued = matching.filter((job) => job.status === "queued").length;
      free = online.filter((runner) => !runner.busy).length - queued;
    } else {
      free = (provider.max_concurrency ?? 1) - matching.length;
    }
    providers2[id] = { ...provider, free_slots: free };
  }
  return { ...config, providers: providers2 };
}
function freelanePool(provider) {
  if (provider.pool) return provider.pool;
  const labels = selfHostedLabels(provider);
  return labels.length === 1 ? labels[0] : void 0;
}
async function freelaneCapacity(provider, options, fetchImpl) {
  const pool = freelanePool(provider);
  if (!pool) throw new Error("a Freelane pool needs pool, or a single label naming it");
  const body = await callFreelane(provider, options, fetchImpl, "GetCapacity", { pool }, `pool ${pool}`);
  const free = body.freeSlots ?? 0;
  if (typeof free !== "number") throw new Error(`Freelane at ${provider.freelane_url} sent a malformed capacity`);
  return free;
}
var GOARCH = { amd64: "x64", arm64: "arm64" };
async function freelaneWorkstations(provider, options, fetchImpl) {
  const body = await callFreelane(provider, options, fetchImpl, "ListWorkstations", {}, "workstations");
  const offers = Array.isArray(body.offers) ? body.offers : [];
  return offers.flatMap((offer) => {
    if (!isRecord(offer) || typeof offer.pool !== "string" || !["linux", "macos", "windows"].includes(String(offer.os))) return [];
    const arch = GOARCH[String(offer.arch)];
    if (!arch) return [];
    const version = typeof offer.osVersion === "string" && offer.osVersion ? offer.osVersion : void 0;
    return [{
      pool: offer.pool,
      os: offer.os,
      arch,
      ...version ? { os_version: version } : {},
      free_slots: typeof offer.freeSlots === "number" ? offer.freeSlots : 0
    }];
  });
}
async function callFreelane(provider, options, fetchImpl, method, request, what) {
  if (!options.idToken) throw new Error(`reading Freelane ${what} needs the workflow permission id-token: write`);
  const origin = new URL(provider.freelane_url ?? "").origin;
  const token = await options.idToken(origin);
  const response = await fetchImpl(`${origin}/freelane.v1.CapacityService/${method}`, {
    method: "POST",
    headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json", "Connect-Protocol-Version": "1" },
    body: JSON.stringify(request)
  });
  const body = await response.json().catch(() => void 0);
  if (!response.ok) {
    const message = isRecord(body) && typeof body.message === "string" ? body.message : response.statusText;
    throw new Error(`Freelane at ${origin} refused ${what}: ${response.status} ${message}`);
  }
  return isRecord(body) ? body : {};
}
function withoutRunnerState(config) {
  return {
    ...config,
    providers: Object.fromEntries(Object.entries(config.providers).map(
      ([id, provider]) => [id, isSelfHosted(provider) && provider.require_runner_state ? closed(provider) : provider]
    ))
  };
}
function closed(provider) {
  return { ...provider, free_slots: 0, max_queue: 0 };
}
function routeContextFromEvent(event, run) {
  const payload = isRecord(event) ? event : {};
  const repository = isRecord(payload.repository) ? payload.repository : {};
  const pullRequest = isRecord(payload.pull_request) ? payload.pull_request : void 0;
  const head = pullRequest && isRecord(pullRequest.head) && isRecord(pullRequest.head.repo) ? pullRequest.head.repo : void 0;
  const fork = head ? head.fork === true || typeof head.full_name === "string" && head.full_name !== repository.full_name : false;
  const author = pullRequest && isRecord(pullRequest.user) && typeof pullRequest.user.login === "string" ? pullRequest.user.login : void 0;
  return {
    // Fail closed: anything but an explicit private: true counts as public.
    repositoryPrivate: repository.private === true,
    forkPullRequest: fork,
    ...run && { workstationRefusal: workstationRefusal(run, author) }
  };
}
function workstationRefusal(run, pullRequestAuthor) {
  const actor = run.actor?.toLowerCase();
  if (run.eventName !== "push" && run.eventName !== "pull_request") {
    return `workstations take pushes and pull requests, not ${run.eventName ?? "unknown"} runs`;
  }
  if (!actor) return "GitHub named no actor for this run";
  if (run.triggeringActor?.toLowerCase() !== actor) return `${run.triggeringActor ?? "someone else"} re-ran ${run.actor}'s run`;
  if (run.eventName === "pull_request" && pullRequestAuthor?.toLowerCase() !== actor) {
    return `the pull request is ${pullRequestAuthor ?? "someone else"}'s`;
  }
  return void 0;
}
function hasLabels(have, want) {
  const lower = new Set(have.map((label) => label.toLowerCase()));
  return want.every((label) => lower.has(label.toLowerCase()));
}
async function listActiveJobs(apiUrl, repo, requestHeaders, fetchImpl) {
  const jobs = [];
  for (const status of ["queued", "in_progress"]) {
    const runs = await getJson(
      fetchImpl,
      `${apiUrl}/repos/${repo}/actions/runs?status=${status}&per_page=100`,
      requestHeaders
    );
    for (const run of runs.workflow_runs ?? []) {
      const page = await getJson(fetchImpl, `${apiUrl}/repos/${repo}/actions/runs/${run.id}/jobs?per_page=100`, requestHeaders);
      jobs.push(...(page.jobs ?? []).filter((job) => job.status === "queued" || job.status === "in_progress"));
    }
  }
  return jobs;
}
async function listRunners(apiUrl, path, requestHeaders, fetchImpl) {
  const runners = [];
  for (let page = 1; ; page += 1) {
    const response = await getJson(fetchImpl, `${apiUrl}/${path}/actions/runners?per_page=100&page=${page}`, requestHeaders);
    const batch = response.runners ?? [];
    runners.push(...batch);
    if (batch.length < 100) return runners;
  }
}
async function getJson(fetchImpl, url, requestHeaders) {
  const response = await fetchImpl(url, { headers: requestHeaders });
  if (!response.ok) throw new Error(`GitHub API request failed: ${response.status} ${response.statusText}`);
  return response.json();
}
function headers(token) {
  const result = { Accept: "application/vnd.github+json", "User-Agent": "freelane-ci" };
  if (token) result.Authorization = `Bearer ${token}`;
  return result;
}
function isRecord(value) {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

// src/providers.ts
var VCPU_SIZES = [2, 4, 8, 16, 32];
var MAC_VCPU_SIZES = [6, 12];
var ZIPLINE_VCPU_SIZES = [2, 4, 8, 16, 24, 28, 32, 48, 64];
var providerFactories = {
  github: githubRunner,
  blacksmith: blacksmithRunner,
  ubicloud: ubicloudRunner,
  warpbuild: warpbuildRunner,
  zipline: ziplineRunner,
  namespace: namespaceRunner
};
function getRunnerOption(providerId, provider, job, context) {
  if (isSelfHosted(provider)) return selfHostedRunner(providerId, provider, job, context);
  if (provider.runner) {
    const vcpu = job.min_vcpu ?? 2;
    return option(providerId, provider.runner, vcpu, priceFor(providerId, job, vcpu), job, quotaUnitForProvider(provider));
  }
  const factory = providerFactories[providerId];
  return factory?.(provider, job);
}
var IMAGES = {
  github: {
    "linux-x64": { latest: "ubuntu-latest", versions: { "22.04": "ubuntu-22.04", "24.04": "ubuntu-24.04", "26.04": "ubuntu-26.04" } },
    "linux-arm64": { latest: "ubuntu-24.04-arm", versions: { "22.04": "ubuntu-22.04-arm", "24.04": "ubuntu-24.04-arm", "26.04": "ubuntu-26.04-arm" } },
    "windows-x64": { latest: "windows-latest", versions: { "2022": "windows-2022", "2025": "windows-2025" } },
    "macos-arm64": { latest: "macos-latest", versions: { "15": "macos-15", "26": "macos-26", "27": "xcode-27" } },
    "macos-x64": { latest: "macos-26-intel", versions: { "15": "macos-15-intel", "26": "macos-26-intel" } }
  },
  blacksmith: {
    "linux-x64": { latest: "ubuntu-2404", versions: { "22.04": "ubuntu-2204", "24.04": "ubuntu-2404", "26.04": "ubuntu-2604" } },
    "linux-arm64": { latest: "ubuntu-2404-arm", versions: { "22.04": "ubuntu-2204-arm", "24.04": "ubuntu-2404-arm", "26.04": "ubuntu-2604-arm" } },
    "windows-x64": { latest: "windows-2025", versions: { "2025": "windows-2025" } },
    "macos-arm64": { latest: "macos-latest", versions: { "15": "macos-15", "26": "macos-26", "27": "macos-27" } }
  },
  // Ubicloud puts the vCPU count first, so its images are label suffixes.
  ubicloud: {
    "linux-x64": { latest: "", versions: { "22.04": "-ubuntu-2204", "24.04": "-ubuntu-2404", "26.04": "-ubuntu-2604" } },
    "linux-arm64": { latest: "-arm", versions: { "22.04": "-arm-ubuntu-2204", "24.04": "-arm-ubuntu-2404", "26.04": "-arm-ubuntu-2604" } }
  },
  warpbuild: {
    "linux-x64": { latest: "ubuntu-latest-x64", versions: { "22.04": "ubuntu-2204-x64", "24.04": "ubuntu-2404-x64", "26.04": "ubuntu-2604-x64" } },
    "linux-arm64": { latest: "ubuntu-latest-arm64", versions: { "24.04": "ubuntu-2404-arm64", "26.04": "ubuntu-2604-arm64" } },
    "windows-x64": { latest: "windows-latest-x64", versions: { "2022": "windows-2022-x64", "2025": "windows-2025-x64" } },
    "macos-arm64": { latest: "macos-latest-arm64", versions: { "15": "macos-15-arm64", "26": "macos-26-arm64" } }
  },
  // Like Ubicloud, Zipline puts the vCPU count first. It has no Ubuntu 22.04 image.
  zipline: {
    "linux-x64": { latest: "", versions: { "24.04": "-ubuntu-2404", "26.04": "-ubuntu-2604" } }
  },
  namespace: {
    "linux-x64": { latest: "ubuntu-24.04-amd64", versions: { "22.04": "ubuntu-22.04-amd64", "24.04": "ubuntu-24.04-amd64", "26.04": "ubuntu-26.04-amd64" } },
    "linux-arm64": { latest: "ubuntu-24.04-arm64", versions: { "22.04": "ubuntu-22.04-arm64", "24.04": "ubuntu-24.04-arm64", "26.04": "ubuntu-26.04-arm64" } },
    "windows-x64": { latest: "windows-2022-amd64", versions: { "2022": "windows-2022-amd64" } },
    "macos-arm64": { latest: "macos-sequoia-arm64", versions: { "15": "macos-sequoia-arm64", "26": "macos-tahoe-arm64" } }
  }
};
function imageFor(provider, job) {
  const platform = IMAGES[provider][`${job.os}-${archFor(job.os, job.arch)}`];
  if (!platform) return void 0;
  return job.os_version === void 0 ? platform.latest : platform.versions[job.os_version];
}
function platformOfImage(provider, image) {
  for (const [key, platform] of Object.entries(IMAGES[provider] ?? {})) {
    const [os, arch] = key.split("-");
    if (platform.latest === image) return { os, arch };
    const version = Object.keys(platform.versions).find((candidate) => platform.versions[candidate] === image);
    if (version) return { os, arch, os_version: version };
  }
  return void 0;
}
function githubRunner(provider, job) {
  const image = imageFor("github", job);
  if (image === void 0) return void 0;
  return option("github", image, job.min_vcpu ?? 2, void 0, job, quotaUnitForProvider(provider));
}
function blacksmithRunner(provider, job) {
  const image = imageFor("blacksmith", job);
  if (image === void 0) return void 0;
  const vcpu = nearestVcpu(job.min_vcpu, job.os === "macos" ? MAC_VCPU_SIZES : VCPU_SIZES);
  return option("blacksmith", `blacksmith-${vcpu}vcpu-${image}`, vcpu, priceFor("blacksmith", job, vcpu), job, quotaUnitForProvider(provider));
}
function ubicloudRunner(provider, job) {
  const image = imageFor("ubicloud", job);
  if (image === void 0) return void 0;
  const vcpu = nearestVcpu(job.min_vcpu, [2, 4, 8, 16, 30]);
  return option("ubicloud", `ubicloud-standard-${vcpu}${image}`, vcpu, priceFor("ubicloud", job, vcpu), job, quotaUnitForProvider(provider));
}
function warpbuildRunner(provider, job) {
  const image = imageFor("warpbuild", job);
  if (image === void 0) return void 0;
  const sizes = job.os === "macos" ? MAC_VCPU_SIZES : job.os === "windows" ? [4, 8, 16, 32] : VCPU_SIZES;
  const vcpu = nearestVcpu(job.min_vcpu, sizes);
  return option("warpbuild", `warp-${image}-${vcpu}x`, vcpu, priceFor("warpbuild", job, vcpu), job, quotaUnitForProvider(provider));
}
function ziplineRunner(provider, job) {
  const image = imageFor("zipline", job);
  if (image === void 0) return void 0;
  const vcpu = nearestVcpu(job.min_vcpu, ZIPLINE_VCPU_SIZES);
  return option("zipline", `zipline-${vcpu}vcpu${image}`, vcpu, priceFor("zipline", job, vcpu), job, quotaUnitForProvider(provider, "unit_minutes"));
}
function namespaceRunner(provider, job) {
  if (provider.profile) {
    return option("namespace", `namespace-profile-${provider.profile}`, job.min_vcpu ?? 4, void 0, job, quotaUnitForProvider(provider));
  }
  const image = imageFor("namespace", job);
  if (image === void 0) return void 0;
  const vcpu = nearestVcpu(job.min_vcpu, job.os === "macos" ? MAC_VCPU_SIZES : VCPU_SIZES);
  const memory = job.os === "macos" ? vcpu === 12 ? 28 : 14 : vcpu * 2;
  return option("namespace", `nscloud-${image}-${vcpu}x${memory}`, vcpu, void 0, job, quotaUnitForProvider(provider, "unit_minutes"));
}
function option(provider, runner, vcpu, unitPriceUsd, job, quotaUnit) {
  const minutes = job.estimate_minutes ?? 10;
  const quotaBurn = quotaUnit === "unlimited" ? 0 : quotaUnit === "usd" ? minutes * (unitPriceUsd ?? 0) : unitBurn(provider, job.os, archFor(job.os, job.arch), vcpu, minutes);
  return { provider, runner, vcpu, unitPriceUsd, quotaBurn, quotaUnit };
}
function unitBurn(provider, os, arch, vcpu, minutes) {
  if (provider === "zipline") return vcpu * minutes;
  if (provider === "namespace") return vcpu * minutes * platformMultiplier(os);
  if (provider === "blacksmith") return Math.max(1, vcpu / 2) * minutes * blacksmithMultiplier(os, arch);
  if (provider === "github") return Math.max(1, vcpu / 2) * minutes * platformMultiplier(os);
  return minutes;
}
function blacksmithMultiplier(os, arch) {
  if (os === "windows") return 2;
  if (os === "macos") return 20 / 3;
  if (arch === "arm64") return 0.625;
  return 1;
}
function platformMultiplier(os) {
  if (os === "windows") return 2;
  if (os === "macos") return 10;
  return 1;
}
function priceFor(provider, job, vcpu) {
  const base = basePriceFor(provider, job.os, archFor(job.os, job.arch));
  return base === void 0 ? void 0 : base * vcpu / (job.os === "macos" ? 6 : 2);
}
function basePriceFor(provider, os, arch) {
  if (provider === "blacksmith") {
    if (os === "linux" && arch === "arm64") return 25e-4;
    if (os === "windows") return 8e-3;
    if (os === "macos") return 0.08;
    return 4e-3;
  }
  if (provider === "ubicloud") {
    return 125e-5;
  }
  if (provider === "zipline") {
    return 2e-3;
  }
  if (provider === "warpbuild") {
    if (os === "linux" && arch === "arm64") return 3e-3;
    if (os === "windows") return 8e-3;
    if (os === "macos") return 0.08;
    return 4e-3;
  }
  return void 0;
}
function nearestVcpu(min = 2, sizes = VCPU_SIZES) {
  return sizes.find((size) => size >= min) ?? sizes[sizes.length - 1];
}

// src/doctor.ts
function doctorConfig(config) {
  const entries = [];
  for (const [jobId, job] of Object.entries(config.jobs)) {
    const providerIds = job.providers ?? Object.keys(config.providers);
    for (const providerId of providerIds) {
      const provider = config.providers[providerId];
      if (!provider) {
        entries.push({ job: jobId, provider: providerId, status: "missing", message: "provider is not configured" });
        continue;
      }
      if (provider.enabled === false) {
        entries.push({ job: jobId, provider: providerId, status: "disabled", message: "provider is disabled" });
        continue;
      }
      const option2 = getRunnerOption(providerId, provider, job);
      if (isSelfHosted(provider)) {
        const reason = selfHostedSkipReason(provider, job);
        entries.push(option2 ? { job: jobId, provider: providerId, status: "ok", runner: option2.runner, message: `self-hosted; ${selfHostedSlots(provider)} slot(s) without live state` } : { job: jobId, provider: providerId, status: "unsupported", message: reason ?? "self-hosted provider needs labels" });
        continue;
      }
      if (!option2) {
        entries.push({ job: jobId, provider: providerId, status: "unsupported", message: "no runner matches job requirements" });
        continue;
      }
      const reserve = config.defaults?.reserve?.[providerId] ?? 0;
      const quota = quotaFor(provider, option2.quotaUnit, reserve);
      const quotaBurn = roundQuota(option2.quotaBurn);
      const available = roundQuota(quota.available);
      const status = quota.total !== Number.POSITIVE_INFINITY && quota.available < option2.quotaBurn ? "quota-low" : "ok";
      const unit = displayUnit(option2.quotaUnit);
      entries.push({
        job: jobId,
        provider: providerId,
        status,
        runner: option2.runner,
        quotaUnit: option2.quotaUnit,
        quotaBurn,
        available,
        message: status === "ok" ? `burns ${quotaBurn} ${unit}; ${available} available` : `needs ${quotaBurn} ${unit}; ${available} available`
      });
    }
  }
  return { entries };
}
function formatDoctor(report, format) {
  if (format === "json") return `${JSON.stringify(report, null, 2)}
`;
  return report.entries.map((entry) => {
    const runner = entry.runner ? JSON.stringify(entry.runner) : "-";
    return `${entry.status}	${entry.job}	${entry.provider}	${runner}	${entry.message}`;
  }).join("\n") + "\n";
}

// src/config.ts
var import_node_fs = require("fs");
var import_node_path = require("path");
var import_yaml = require("yaml");
var DEFAULT_CONFIGS = [".freelane.yml", ".freelane.yaml", "freelane.yml", "freelane.yaml"];
function findConfigPath(cwd = process.cwd()) {
  for (const name of DEFAULT_CONFIGS) {
    const candidate = (0, import_node_path.resolve)(cwd, name);
    if ((0, import_node_fs.existsSync)(candidate)) return candidate;
  }
  return (0, import_node_path.resolve)(cwd, ".freelane.yml");
}
function loadConfig(path = findConfigPath()) {
  const raw = (0, import_node_fs.readFileSync)(path, "utf8");
  const config = (0, import_yaml.parse)(raw);
  validateConfig(config, path);
  return config;
}
function validateConfig(config, path) {
  if (!config || config.version !== 1) {
    throw new Error(`${path}: expected version: 1`);
  }
  if (!isRecord2(config.providers)) {
    throw new Error(`${path}: providers must be an object`);
  }
  if (!isRecord2(config.jobs)) {
    throw new Error(`${path}: jobs must be an object`);
  }
  for (const [id, provider] of Object.entries(config.providers)) {
    validateProvider(path, id, provider);
  }
  for (const [id, job] of Object.entries(config.jobs)) {
    validateJob(path, id, job);
  }
}
function validateProvider(path, id, provider) {
  if (!isRecord2(provider)) {
    throw new Error(`${path}: providers.${id} must be an object`);
  }
  if (provider.kind !== void 0 && provider.kind !== "self_hosted") {
    throw new Error(`${path}: providers.${id}.kind must be self_hosted`);
  }
  if (provider.workstations !== void 0 && (provider.kind !== "self_hosted" || provider.freelane_url === void 0)) {
    throw new Error(`${path}: providers.${id}.workstations needs kind: self_hosted and freelane_url`);
  }
  if (provider.kind === "self_hosted" && !provider.workstations && !(Array.isArray(provider.labels) && provider.labels.length) && !provider.runner) {
    throw new Error(`${path}: providers.${id} is self_hosted and needs labels`);
  }
  validateOsVersion(path, `providers.${id}`, provider.os_version);
  if (provider.freelane_url !== void 0 && !isHttpsUrl(provider.freelane_url)) {
    throw new Error(`${path}: providers.${id}.freelane_url must be an https:// URL`);
  }
}
function isHttpsUrl(value) {
  if (typeof value !== "string") return false;
  try {
    return new URL(value).protocol === "https:";
  } catch {
    return false;
  }
}
function validateJob(path, id, job) {
  if (!isRecord2(job)) {
    throw new Error(`${path}: jobs.${id} must be an object`);
  }
  if (!["linux", "windows", "macos"].includes(job.os)) {
    throw new Error(`${path}: jobs.${id}.os must be linux, windows, or macos`);
  }
  if (job.arch && !["x64", "arm64"].includes(job.arch)) {
    throw new Error(`${path}: jobs.${id}.arch must be x64 or arm64`);
  }
  validateOsVersion(path, `jobs.${id}`, job.os_version);
}
function validateOsVersion(path, key, value) {
  if (value !== void 0 && !(typeof value === "string" && /^\d+(\.\d+)?$/.test(value))) {
    throw new Error(`${path}: ${key}.os_version must be a quoted version like "27" or "24.04"`);
  }
}
function isRecord2(value) {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

// src/constants.ts
var CONFIG_SCHEMA_URL = "https://raw.githubusercontent.com/thoughts-on-things/freelane-ci/main/schemas/freelane.schema.json";

// src/format.ts
function formatDecision(decision2, format) {
  if (format === "json") return `${JSON.stringify(decision2, null, 2)}
`;
  if (format === "github-output") {
    return [
      `runs_on=${decision2.runsOnJson}`,
      `label=${decision2.label ?? ""}`,
      `provider=${decision2.provider}`,
      `runner=${JSON.stringify(decision2.runner)}`,
      `reason=${decision2.reason}`
    ].join("\n") + "\n";
  }
  return `${decision2.provider} ${decision2.runsOnJson} - ${decision2.reason}
`;
}

// src/github-actions.ts
var import_node_fs2 = require("fs");
var import_node_path2 = require("path");
var import_yaml2 = require("yaml");

// src/resolve.ts
function resolveFreelane(config, jobId, context = {}) {
  const job = config.jobs[jobId];
  if (!job) throw new Error(`unknown job: ${jobId}`);
  if (job.runner) {
    return directDecision(jobId, job);
  }
  const providerIds = job.providers ?? Object.keys(config.providers);
  const skipped = skippedSelfHosted(config, providerIds, job, context);
  const candidates = providerIds.map((id) => candidateFor(config, id, job, context)).filter((candidate) => Boolean(candidate));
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
function selectedReason(config, candidate) {
  const id = candidate.option.provider;
  if (config.providers[id]?.workstations) return `selected ${id}: your own computer is free`;
  if (isSelfHosted(config.providers[id])) return `selected self-hosted ${id} with a free runner`;
  return `selected ${id} within configured free quota`;
}
function skippedSelfHosted(config, providerIds, job, context) {
  const notes = providerIds.flatMap((id) => {
    const provider = config.providers[id];
    if (!provider || provider.enabled === false || !isSelfHosted(provider)) return [];
    const reason = selfHostedLabels(provider).length || provider.workstations ? selfHostedSkipReason(provider, job, context) : "no labels configured";
    return reason ? [`${id} skipped: ${reason}`] : [];
  });
  return notes.length ? ` (${notes.join("; ")})` : "";
}
function candidateFor(config, providerId, job, context) {
  const provider = config.providers[providerId];
  if (!provider || provider.enabled === false) return void 0;
  const option2 = getRunnerOption(providerId, provider, job, context);
  if (!option2) return void 0;
  const reserve = config.defaults?.reserve?.[providerId] ?? 0;
  const quota = quotaFor(provider, option2.quotaUnit, reserve);
  const available = quota.available;
  const paidRequired = quota.total !== Number.POSITIVE_INFINITY && available < option2.quotaBurn;
  return { option: option2, available, paidRequired };
}
function fallbackCandidate(config, job, candidates, context) {
  const fallbackIds = config.defaults?.fallback?.providers ?? [];
  for (const id of fallbackIds) {
    const existing = candidates.find((candidate) => candidate.option.provider === id);
    if (existing) return existing;
    const fallback = candidateFor(config, id, job, context);
    if (fallback) return fallback;
  }
  return void 0;
}
function decision(jobId, candidate, reason) {
  const runner = candidate.option.runner;
  return {
    job: jobId,
    provider: candidate.option.provider,
    runner,
    label: typeof runner === "string" ? runner : void 0,
    runsOnJson: JSON.stringify(runner),
    reason,
    paidRequired: candidate.paidRequired,
    quotaUnit: candidate.option.quotaUnit,
    quotaBurn: roundQuota(candidate.option.quotaBurn),
    available: roundQuota(candidate.available)
  };
}
function directDecision(jobId, job) {
  const runner = job.runner ?? "ubuntu-latest";
  return {
    job: jobId,
    provider: "manual",
    runner,
    label: typeof runner === "string" ? runner : void 0,
    runsOnJson: JSON.stringify(runner),
    reason: "selected job-specific runner",
    paidRequired: false,
    quotaUnit: "unlimited",
    quotaBurn: 0,
    available: Number.POSITIVE_INFINITY
  };
}

// src/github-actions.ts
var DEFAULT_WORKFLOW_OUTPUT = ".github/workflows/freelane-ci.yml";
var DEFAULT_ACTION_REF = "thoughts-on-things/freelane-ci@v0";
function githubActionsAliases(config) {
  const seen = /* @__PURE__ */ new Map();
  return Object.keys(config.jobs).map((job) => {
    const base = sanitizeOutputName(job);
    const count = seen.get(base) ?? 0;
    seen.set(base, count + 1);
    return {
      job,
      alias: count === 0 ? base : `${base}_${count + 1}`
    };
  });
}
function generateGitHubActionsWorkflow(config, options = {}) {
  const aliases = githubActionsAliases(config);
  const configPath = options.configPath ?? ".freelane.yml";
  const uses = options.uses ?? DEFAULT_ACTION_REF;
  const workflowName = options.workflowName ?? "Freelane CI";
  const lines = [
    `name: ${yamlString(workflowName)}`,
    "",
    "on:",
    "  pull_request:",
    "  push:",
    "    branches:",
    "      - main",
    "",
    "permissions:",
    "  contents: read",
    ...routerPermissions(config).map((need) => `  ${need}`),
    "",
    "jobs:",
    "  freelane:",
    "    name: Choose runners",
    "    runs-on: ubuntu-latest",
    "    outputs:"
  ];
  for (const alias of aliases) {
    lines.push(`      ${alias.alias}: \${{ steps.route.outputs.${alias.alias} }}`);
    if (usesRunnerArray(config, alias.job)) {
      lines.push(`      ${alias.alias}_runs_on: \${{ steps.route.outputs.${alias.alias}_runs_on }}`);
    }
  }
  lines.push(
    "    steps:",
    "      - uses: actions/checkout@v7"
  );
  lines.push(
    "      - id: route",
    "        name: Route workflow jobs",
    `        uses: ${yamlString(uses)}`,
    "        with:",
    `          config: ${yamlString(configPath)}`,
    `          jobs: ${yamlString(JSON.stringify(aliases))}`,
    "          token: ${{ github.token }}",
    "          repository: ${{ github.repository }}",
    "          validate: true"
  );
  for (const alias of aliases) {
    const runsOn = workflowRunsOn(config, alias.job, alias.alias);
    lines.push(
      "",
      `  ${alias.alias}:`,
      `    name: ${yamlString(alias.job)}`,
      "    needs: freelane",
      `    runs-on: ${runsOn}`,
      "    steps:",
      "      - uses: actions/checkout@v7",
      `      - run: echo "Replace this with the ${shellSafe(alias.job)} CI command"`
    );
  }
  return lines.join("\n") + "\n";
}
function writeGitHubActionsWorkflow(config, options = {}) {
  const output = (0, import_node_path2.resolve)(options.cwd ?? process.cwd(), options.output ?? DEFAULT_WORKFLOW_OUTPUT);
  if ((0, import_node_fs2.existsSync)(output) && !options.force) {
    throw new Error(`${output} already exists; pass --force to overwrite`);
  }
  (0, import_node_fs2.mkdirSync)((0, import_node_path2.dirname)(output), { recursive: true });
  (0, import_node_fs2.writeFileSync)(output, generateGitHubActionsWorkflow(config, options), "utf8");
  return output;
}
function migrateGitHubActionsWorkflow(config, options) {
  const workflow = (0, import_node_path2.resolve)(options.cwd ?? process.cwd(), options.workflow);
  const raw = (0, import_node_fs2.readFileSync)(workflow, "utf8");
  const migrated = migrateGitHubActionsWorkflowContent(config, raw, options);
  if (migrated.changed && !options.dryRun) {
    (0, import_node_fs2.writeFileSync)(workflow, migrated.content, "utf8");
  }
  return { ...migrated, workflow };
}
function migrateGitHubActionsWorkflowContent(config, raw, options = {}) {
  const document = (0, import_yaml2.parseDocument)(raw, { keepSourceTokens: true });
  if (document.errors.length) throw new Error(`invalid workflow YAML: ${document.errors[0]?.message}`);
  const workflow = document.toJS();
  if (!isRecord3(workflow.jobs)) throw new Error("workflow must define jobs");
  if (workflow.jobs.freelane && !options.force) {
    throw new Error("workflow already has a freelane job; pass --force to replace it");
  }
  const configPath = options.configPath ?? ".freelane.yml";
  const newline = newlineFor(raw);
  const aliases = githubActionsAliases(config);
  const aliasByJob = new Map(aliases.map((alias) => [alias.job, alias.alias]));
  const jobByAlias = new Map(aliases.map((alias) => [alias.alias, alias.job]));
  const jobByRunner = uniqueRunnerMatches(config, aliases);
  const routed = [];
  const skipped = [];
  const routedAliases = /* @__PURE__ */ new Set();
  const edits = [];
  const jobsNode = document.get("jobs", true);
  if (!(0, import_yaml2.isMap)(jobsNode)) throw new Error("workflow jobs must be a mapping");
  for (const [workflowJob, freelaneJob] of Object.entries(options.jobMap ?? {})) {
    if (!config.jobs[freelaneJob]) {
      throw new Error(`--job-map ${workflowJob} references unknown Freelane job: ${freelaneJob}`);
    }
  }
  for (const [workflowJob, job] of Object.entries(workflow.jobs)) {
    if (workflowJob === "freelane") continue;
    if (!isRecord3(job)) {
      skipped.push({ workflowJob, reason: "job is not an object" });
      continue;
    }
    const runner = job["runs-on"];
    if (typeof runner !== "string") {
      skipped.push({ workflowJob, reason: "runs-on is not a single string" });
      continue;
    }
    const freelaneJob = matchFreelaneJob(config, workflowJob, runner, options.jobMap ?? {}, jobByAlias, jobByRunner);
    if (!freelaneJob) {
      skipped.push({ workflowJob, reason: "no matching Freelane job" });
      continue;
    }
    const alias = aliasByJob.get(freelaneJob);
    if (!alias) {
      skipped.push({ workflowJob, reason: "matching Freelane job has no alias" });
      continue;
    }
    let needs;
    try {
      needs = addNeed(job.needs, "freelane");
    } catch (error) {
      skipped.push({ workflowJob, reason: error instanceof Error ? error.message : String(error) });
      continue;
    }
    const jobPair = findMapPair(jobsNode, workflowJob);
    if (!jobPair || !(0, import_yaml2.isMap)(jobPair.value)) {
      skipped.push({ workflowJob, reason: "cannot locate job in YAML source" });
      continue;
    }
    const runsOnPair = findMapPair(jobPair.value, "runs-on");
    const runsOnRange = sourceRange(runsOnPair?.value);
    if (!runsOnPair || !runsOnRange) {
      skipped.push({ workflowJob, reason: "cannot locate runs-on in YAML source" });
      continue;
    }
    edits.push({
      start: runsOnRange[0],
      end: runsOnRange[1],
      text: workflowRunsOn(config, freelaneJob, alias)
    });
    const needsPair = findMapPair(jobPair.value, "needs");
    const needsRange = sourceRange(needsPair?.value);
    if (needsRange) {
      edits.push({
        start: needsRange[0],
        end: needsRange[1],
        text: yamlInline(needs)
      });
    } else if (sourceRange(runsOnPair.key)) {
      const keyStart = sourceRange(runsOnPair.key)[0];
      const start = lineStart(raw, keyStart);
      const indent = raw.slice(start, keyStart);
      edits.push({ start, end: start, text: `${indent}needs: freelane${newline}` });
    }
    routed.push({ workflowJob, freelaneJob, alias, runner });
    routedAliases.add(alias);
  }
  if (routed.length === 0) {
    return {
      changed: false,
      content: raw,
      routed,
      skipped,
      workflow: ""
    };
  }
  const routedAliasList = aliases.filter((alias) => routedAliases.has(alias.alias));
  addPermissionsEdit(document, raw, edits, newline, routerPermissions(config));
  const router = routerJobYaml(config, routedAliasList, configPath, options.uses, newline);
  const existingRouter = findMapPair(jobsNode, "freelane");
  const existingRouterKeyRange = sourceRange(existingRouter?.key);
  const existingRouterValueRange = sourceRange(existingRouter?.value);
  if (existingRouterKeyRange && existingRouterValueRange) {
    const start = lineStart(raw, existingRouterKeyRange[0]);
    edits.push({ start, end: existingRouterValueRange[2] ?? existingRouterValueRange[1], text: router });
  } else {
    const first = jobsNode.items[0];
    const firstKeyRange = sourceRange(first?.key);
    if (!firstKeyRange) throw new Error("workflow jobs mapping is empty");
    const start = lineStart(raw, firstKeyRange[0]);
    edits.push({ start, end: start, text: `${router}${newline}` });
  }
  return {
    changed: true,
    content: applyTextEdits(raw, edits),
    routed,
    skipped,
    workflow: ""
  };
}
function routerJobYaml(config, aliases, configPath, uses = DEFAULT_ACTION_REF, newline = "\n") {
  const lines = [
    "  freelane:",
    "    name: Choose runners",
    "    runs-on: ubuntu-latest",
    "    outputs:"
  ];
  for (const alias of aliases) {
    lines.push(`      ${alias.alias}: \${{ steps.route.outputs.${alias.alias} }}`);
    if (usesRunnerArray(config, alias.job)) {
      lines.push(`      ${alias.alias}_runs_on: \${{ steps.route.outputs.${alias.alias}_runs_on }}`);
    }
  }
  lines.push(
    "    steps:",
    "      - uses: actions/checkout@v7",
    "      - id: route",
    "        name: Route workflow jobs",
    `        uses: ${yamlString(uses)}`,
    "        with:",
    `          config: ${yamlString(configPath)}`,
    `          jobs: ${yamlString(JSON.stringify(aliases))}`,
    "          token: ${{ github.token }}",
    "          repository: ${{ github.repository }}",
    "          validate: true",
    ""
  );
  return lines.join(newline);
}
function findMapPair(map, key) {
  return map.items.find((item) => {
    const pair = item;
    return (0, import_yaml2.isScalar)(pair.key) && String(pair.key.value) === key;
  });
}
function sourceRange(value) {
  if (!value || typeof value !== "object" || !("range" in value)) return void 0;
  return value.range;
}
function routerPermissions(config) {
  const needs = ["actions: read"];
  if (Object.values(config.providers).some((provider) => provider.enabled !== false && provider.freelane_url)) needs.push("id-token: write");
  return needs;
}
function addPermissionsEdit(document, raw, edits, newline, needs) {
  const permissions = document.get("permissions", true);
  if ((0, import_yaml2.isMap)(permissions)) {
    const missing = needs.filter((need) => !findMapPair(permissions, need.split(":")[0]));
    if (!missing.length) return;
    if (permissions.flow) {
      const range = sourceRange(permissions);
      if (!range) return;
      const close = raw.lastIndexOf("}", range[1]);
      let insert = close;
      while (insert > range[0] && /\s/.test(raw[insert - 1])) insert -= 1;
      if (close >= range[0]) edits.push({ start: insert, end: insert, text: `${permissions.items.length ? ", " : ""}${missing.join(", ")}` });
      return;
    }
    const last = permissions.items.at(-1);
    const valueRange = sourceRange(last?.value);
    const keyRange = sourceRange(last?.key);
    if (!valueRange || !keyRange) return;
    const end = valueRange[2] ?? valueRange[1];
    const start2 = lineStart(raw, keyRange[0]);
    const indent = raw.slice(start2, keyRange[0]);
    edits.push({ start: end, end, text: missing.map((need) => `${indent}${need}${newline}`).join("") });
    return;
  }
  if (permissions !== void 0) return;
  const root = document.contents;
  if (!(0, import_yaml2.isMap)(root)) return;
  const jobsPair = findMapPair(root, "jobs");
  const jobsKeyRange = sourceRange(jobsPair?.key);
  if (!jobsKeyRange) return;
  const start = lineStart(raw, jobsKeyRange[0]);
  edits.push({
    start,
    end: start,
    text: `permissions:${newline}  contents: read${newline}${needs.map((need) => `  ${need}${newline}`).join("")}${newline}`
  });
}
function applyTextEdits(raw, edits) {
  const sorted = [...edits].sort((left, right) => right.start - left.start || right.end - left.end);
  let output = raw;
  let boundary = raw.length + 1;
  for (const edit of sorted) {
    if (edit.end > boundary) throw new Error("overlapping workflow edits");
    output = output.slice(0, edit.start) + edit.text + output.slice(edit.end);
    boundary = edit.start;
  }
  return output;
}
function lineStart(raw, offset) {
  return raw.lastIndexOf("\n", offset - 1) + 1;
}
function newlineFor(raw) {
  return raw.includes("\r\n") ? "\r\n" : "\n";
}
function yamlInline(value) {
  return typeof value === "string" ? yamlString(value) : JSON.stringify(value);
}
function matchFreelaneJob(config, workflowJob, runner, explicitMap, jobByAlias, jobByRunner) {
  const mapped = explicitMap[workflowJob];
  if (mapped && config.jobs[mapped]) return mapped;
  if (config.jobs[workflowJob]) return workflowJob;
  const aliasMatch = jobByAlias.get(sanitizeOutputName(workflowJob));
  if (aliasMatch) return aliasMatch;
  return jobByRunner.get(runner);
}
function uniqueRunnerMatches(config, aliases) {
  const matches = /* @__PURE__ */ new Map();
  for (const alias of aliases) {
    const decision2 = resolveFreelane(config, alias.job);
    if (!decision2.label) continue;
    const jobs = matches.get(decision2.label) ?? [];
    jobs.push(alias.job);
    matches.set(decision2.label, jobs);
  }
  const unique = /* @__PURE__ */ new Map();
  for (const [runner, jobs] of matches) {
    if (jobs.length === 1) unique.set(runner, jobs[0]);
  }
  return unique;
}
function addNeed(existing, required) {
  if (existing === void 0) return required;
  if (typeof existing === "string") return existing === required ? existing : [required, existing];
  if (Array.isArray(existing) && existing.every((item) => typeof item === "string")) {
    return existing.includes(required) ? existing : [required, ...existing];
  }
  throw new Error("cannot migrate job with non-string needs");
}
function workflowRunsOn(config, job, alias) {
  if (usesRunnerArray(config, job)) {
    return `\${{ fromJSON(needs.freelane.outputs.${alias}_runs_on) }}`;
  }
  return `\${{ needs.freelane.outputs.${alias} }}`;
}
function usesRunnerArray(config, job) {
  const jobConfig = config.jobs[job];
  const providerIds = jobConfig.providers ?? Object.keys(config.providers);
  return Array.isArray(jobConfig.runner) || providerIds.some((provider) => Array.isArray(config.providers[provider]?.runner) || isSelfHosted(config.providers[provider]));
}
function sanitizeOutputName(value) {
  const sanitized = value.toLowerCase().replace(/[^a-z0-9]+/g, "_").replace(/^_/, "").replace(/_$/, "");
  const fallback = sanitized || "job";
  return /^[0-9]/.test(fallback) ? `job_${fallback}` : fallback;
}
function yamlString(value) {
  if (/^[A-Za-z0-9_./@ -]+$/.test(value)) return value;
  return JSON.stringify(value);
}
function shellSafe(value) {
  return value.replace(/["`$\\]/g, "");
}
function isRecord3(value) {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

// src/github-usage.ts
var import_node_fs3 = require("fs");
var import_node_path3 = require("path");
var DEFAULT_DAYS = 30;
var DEFAULT_LIMIT = 50;
var MACOS_LABEL = /macos|xcode-/;
async function collectGitHubUsage(options) {
  const repository = normalizeRepo(options.repo);
  const [owner, repo] = repository.split("/");
  const apiUrl = (options.apiUrl ?? "https://api.github.com").replace(/\/$/, "");
  const fetchImpl = options.fetchImpl ?? fetch;
  const now = options.now ?? /* @__PURE__ */ new Date();
  const days = options.days ?? DEFAULT_DAYS;
  const limit = options.limit ?? DEFAULT_LIMIT;
  const since = options.since ?? new Date(now.getTime() - days * 24 * 60 * 60 * 1e3);
  const headers2 = githubHeaders(options.token);
  const runs = await listRuns({ apiUrl, owner, repo, since, limit, headers: headers2, fetchImpl });
  const jobs = [];
  for (const run of runs) {
    const runJobs = await listJobs({ apiUrl, owner, repo, runId: run.id, headers: headers2, fetchImpl });
    for (const job of runJobs) {
      const usageJob = usageJobFromWorkflowJob(job);
      if (usageJob) jobs.push(usageJob);
    }
  }
  return {
    source: "github-actions",
    repository,
    generatedAt: now.toISOString(),
    since: since.toISOString(),
    runCount: runs.length,
    jobCount: jobs.length,
    providers: providerTotals(jobs),
    jobs,
    estimates: durationEstimates(jobs)
  };
}
function learnedEstimateMinutes(jobId, job, state) {
  const estimates = state.estimates ?? durationEstimates(state.jobs);
  const normalized = normalizeJobName(jobId);
  const exact = Object.entries(estimates.names).filter(([name]) => name === normalized || name.startsWith(`${normalized} (`) || name.startsWith(`${normalized} /`)).map(([, estimate2]) => estimate2);
  if (exact.length) return Math.max(...exact.map((estimate2) => estimate2.p75));
  return estimates.platforms[platformForJob(job)]?.p75;
}
function writeGitHubUsageState(state, output = ".freelane-usage.json") {
  const path = (0, import_node_path3.resolve)(output);
  (0, import_node_fs3.writeFileSync)(path, `${JSON.stringify(state, null, 2)}
`, "utf8");
  return path;
}
function formatGitHubUsageState(state, format) {
  if (format === "json") return `${JSON.stringify(state, null, 2)}
`;
  const rows = Object.entries(state.providers).sort(([left], [right]) => left.localeCompare(right)).map(([provider, total]) => `${provider}	${total.jobs}	${total.minutes}`);
  return [
    `repository	${state.repository}`,
    `since	${state.since}`,
    `runs	${state.runCount}`,
    `jobs	${state.jobCount}`,
    "",
    "provider	jobs	minutes",
    ...rows
  ].join("\n") + "\n";
}
function inferProvider(labels, runnerName = "", runnerGroupName = "") {
  const haystack = [...labels, runnerName, runnerGroupName].join(" ").toLowerCase();
  if (haystack.includes("blacksmith")) return "blacksmith";
  if (haystack.includes("ubicloud")) return "ubicloud";
  if (haystack.includes("warpbuild") || /\bwarp-/.test(haystack)) return "warpbuild";
  if (haystack.includes("zipline")) return "zipline";
  if (haystack.includes("namespace") || haystack.includes("nscloud")) return "namespace";
  if (labels.some((label) => isGitHubHostedLabel(label))) return "github";
  return "unknown";
}
function usageJobFromWorkflowJob(job) {
  if (!job.started_at || !job.completed_at) return void 0;
  const started = Date.parse(job.started_at);
  const completed = Date.parse(job.completed_at);
  if (!Number.isFinite(started) || !Number.isFinite(completed) || completed < started) return void 0;
  const labels = job.labels ?? [];
  const durationMinutes = roundQuota((completed - started) / 6e4);
  return {
    runId: job.run_id,
    jobId: job.id,
    name: job.name,
    workflowName: job.workflow_name,
    conclusion: job.conclusion,
    provider: inferProvider(labels, job.runner_name, job.runner_group_name),
    labels,
    startedAt: job.started_at,
    completedAt: job.completed_at,
    durationMinutes
  };
}
function providerTotals(jobs) {
  const totals = {};
  for (const job of jobs) {
    const total = totals[job.provider] ?? { jobs: 0, minutes: 0 };
    total.jobs += 1;
    total.minutes = roundQuota(total.minutes + quotaMinutes(job));
    totals[job.provider] = total;
  }
  return totals;
}
function durationEstimates(jobs) {
  const names = /* @__PURE__ */ new Map();
  const platforms = /* @__PURE__ */ new Map();
  for (const job of jobs) {
    if (job.conclusion && job.conclusion !== "success") continue;
    if (/^(choose runners|freelane|route workflow jobs)$/i.test(job.name)) continue;
    addSample(names, normalizeJobName(job.name), job.durationMinutes);
    const platform = platformForLabels(job.labels);
    if (platform) addSample(platforms, platform, job.durationMinutes);
  }
  return {
    names: Object.fromEntries([...names].map(([key, values]) => [key, estimate(values)])),
    platforms: Object.fromEntries([...platforms].map(([key, values]) => [key, estimate(values)]))
  };
}
function addSample(groups, key, value) {
  if (!key || value <= 0) return;
  const values = groups.get(key) ?? [];
  values.push(value);
  groups.set(key, values);
}
function estimate(values) {
  const sorted = [...values].sort((left, right) => left - right);
  return {
    samples: sorted.length,
    p50: percentile(sorted, 0.5),
    p75: percentile(sorted, 0.75),
    p90: percentile(sorted, 0.9)
  };
}
function percentile(sorted, quantile) {
  return roundQuota(sorted[Math.max(0, Math.ceil(sorted.length * quantile) - 1)] ?? 0);
}
function normalizeJobName(value) {
  return value.trim().toLowerCase().replace(/\s+/g, " ");
}
function platformForJob(job) {
  return `${job.os}:${archFor(job.os, job.arch)}`;
}
function platformForLabels(labels) {
  const value = labels.join(" ").toLowerCase();
  const os = /windows/.test(value) ? "windows" : MACOS_LABEL.test(value) ? "macos" : /ubuntu|linux/.test(value) ? "linux" : void 0;
  if (!os) return void 0;
  const arch = /(?:arm64|ubuntu-(?:2204|2404|24\.04)-arm|ubuntu-\d+-arm)/.test(value) || os === "macos" && !/intel/.test(value) ? "arm64" : "x64";
  return `${os}:${arch}`;
}
function quotaMinutes(job) {
  if (job.provider === "github") {
    const labels = job.labels.join(" ").toLowerCase();
    const multiplier = labels.includes("windows") ? 2 : MACOS_LABEL.test(labels) ? 10 : 1;
    return roundQuota(job.durationMinutes * multiplier);
  }
  if (job.provider !== "blacksmith") return job.durationMinutes;
  const label = job.labels.find((value) => value.startsWith("blacksmith-"));
  const match = label && /^blacksmith-(\d+)vcpu-(ubuntu-[^-]+(?:-arm)?|windows-|macos-)/.exec(label);
  if (!match) return job.durationMinutes;
  const vcpuRatio = Math.max(1, Number(match[1]) / 2);
  const platform = match[2];
  const priceRatio = platform.endsWith("-arm") ? 0.625 : platform.startsWith("windows-") ? 2 : platform.startsWith("macos-") ? 20 / 3 : 1;
  return roundQuota(job.durationMinutes * vcpuRatio * priceRatio);
}
async function listRuns(options) {
  const runs = [];
  let page = 1;
  while (runs.length < options.limit) {
    const perPage = Math.min(100, options.limit - runs.length);
    const url = new URL(`${options.apiUrl}/repos/${options.owner}/${options.repo}/actions/runs`);
    url.searchParams.set("status", "completed");
    url.searchParams.set("created", `>=${options.since.toISOString()}`);
    url.searchParams.set("per_page", String(perPage));
    url.searchParams.set("page", String(page));
    const response = await requestJson(options.fetchImpl, url.toString(), options.headers);
    const pageRuns = response.workflow_runs ?? [];
    runs.push(...pageRuns);
    if (pageRuns.length < perPage) break;
    page += 1;
  }
  return runs;
}
async function listJobs(options) {
  const jobs = [];
  let page = 1;
  while (true) {
    const url = new URL(`${options.apiUrl}/repos/${options.owner}/${options.repo}/actions/runs/${options.runId}/jobs`);
    url.searchParams.set("per_page", "100");
    url.searchParams.set("page", String(page));
    const response = await requestJson(options.fetchImpl, url.toString(), options.headers);
    const pageJobs = response.jobs ?? [];
    jobs.push(...pageJobs);
    if (pageJobs.length < 100) break;
    page += 1;
  }
  return jobs;
}
async function requestJson(fetchImpl, url, headers2) {
  const response = await fetchImpl(url, { headers: headers2 });
  if (!response.ok) {
    throw new Error(`GitHub API request failed: ${response.status} ${response.statusText}`);
  }
  return response.json();
}
function githubHeaders(token) {
  const headers2 = {
    Accept: "application/vnd.github+json",
    "User-Agent": "freelane-ci"
  };
  if (token) headers2.Authorization = `Bearer ${token}`;
  return headers2;
}
function normalizeRepo(repo) {
  if (!/^[^/]+\/[^/]+$/.test(repo)) {
    throw new Error("--repo must use owner/repo");
  }
  return repo;
}
function isGitHubHostedLabel(label) {
  return /^(ubuntu|windows|macos|xcode)-/.test(label.toLowerCase());
}

// src/init.ts
var import_node_fs4 = require("fs");
var import_node_path4 = require("path");
function starterConfig() {
  return [
    `$schema: ${CONFIG_SCHEMA_URL}`,
    "version: 1",
    "",
    "defaults:",
    "  paid: avoid",
    "  fallback:",
    "    mode: pre_schedule",
    "    providers: [github]",
    "",
    "providers:",
    "  github:",
    "    enabled: true",
    "  blacksmith:",
    "    enabled: false",
    "    free_minutes_per_month: 3000",
    "  ubicloud:",
    "    enabled: false",
    "    free_credit_usd_per_month: 2.5",
    "  warpbuild:",
    "    enabled: false",
    "    free_credit_usd_per_month: 0",
    "  namespace:",
    "    enabled: false",
    "    unit_minutes_per_month: 100000",
    "",
    "jobs:",
    "  test-linux:",
    "    os: linux",
    "    arch: x64",
    "    min_vcpu: 2",
    "    providers: [github, blacksmith, ubicloud, warpbuild]",
    ""
  ].join("\n");
}
function writeStarterConfig(options = {}) {
  const output = (0, import_node_path4.resolve)(options.cwd ?? process.cwd(), options.output ?? ".freelane.yml");
  if ((0, import_node_fs4.existsSync)(output) && !options.force) {
    throw new Error(`${output} already exists; pass --force to overwrite`);
  }
  (0, import_node_fs4.writeFileSync)(output, starterConfig(), "utf8");
  return output;
}

// src/plan.ts
function planFreelane(config, jobIds = Object.keys(config.jobs), context = {}) {
  const working = copyConfig(config);
  const decisions = jobIds.map((jobId) => {
    const decision2 = resolveFreelane(working, jobId, context);
    const planned = {
      ...decision2,
      remaining: remainingAfter(decision2.available, decision2.quotaBurn)
    };
    const provider = working.providers[decision2.provider];
    if (isSelfHosted(provider)) consumeSelfHostedSlot(provider, decision2.runner);
    else consumeQuota(provider, decision2.quotaUnit, decision2.quotaBurn);
    return planned;
  });
  return { decisions };
}
function formatPlan(plan, format) {
  if (format === "json") return `${JSON.stringify(plan, null, 2)}
`;
  return [
    "job	provider	runner	burn	remaining	reason",
    ...plan.decisions.map((decision2) => [
      decision2.job,
      decision2.provider,
      decision2.runsOnJson,
      formatAmount(decision2.quotaBurn, decision2.quotaUnit),
      formatAmount(decision2.remaining, decision2.quotaUnit),
      decision2.reason
    ].join("	"))
  ].join("\n") + "\n";
}
function copyConfig(config) {
  return {
    ...config,
    defaults: config.defaults ? { ...config.defaults } : void 0,
    providers: Object.fromEntries(
      Object.entries(config.providers).map(([id, provider]) => [id, { ...provider }])
    ),
    jobs: Object.fromEntries(
      Object.entries(config.jobs).map(([id, job]) => [id, { ...job }])
    )
  };
}
function consumeQuota(provider, unit, burn) {
  if (!provider || unit === "unlimited" || burn <= 0 || !Number.isFinite(burn)) return;
  if (unit === "usd") {
    provider.used_credit_usd = roundQuota((provider.used_credit_usd ?? 0) + burn);
  } else if (unit === "unit_minutes") {
    provider.used_unit_minutes = roundQuota((provider.used_unit_minutes ?? 0) + burn);
  } else {
    provider.used_minutes = roundQuota((provider.used_minutes ?? 0) + burn);
  }
}
function remainingAfter(available, burn) {
  if (!Number.isFinite(available)) return available;
  return roundQuota(available - burn);
}
function formatAmount(value, unit) {
  if (!Number.isFinite(value)) return "unlimited";
  if (unit === "unlimited") return String(value);
  return `${value} ${displayUnit(unit)}`;
}

// src/provider-list.ts
var providers = [
  {
    id: "github",
    name: "GitHub",
    adapter: "hosted runner labels",
    quota: "minutes or unlimited",
    notes: "default fallback"
  },
  {
    id: "blacksmith",
    name: "Blacksmith",
    adapter: "GitHub-compatible runner labels",
    quota: "minutes or usd",
    notes: "linux, windows, macos"
  },
  {
    id: "ubicloud",
    name: "Ubicloud",
    adapter: "GitHub-compatible runner labels",
    quota: "usd",
    notes: "linux"
  },
  {
    id: "warpbuild",
    name: "WarpBuild",
    adapter: "GitHub-compatible runner labels",
    quota: "usd",
    notes: "linux, windows, macos"
  },
  {
    id: "zipline",
    name: "Zipline",
    adapter: "GitHub-compatible runner labels",
    quota: "unit minutes or usd",
    notes: "linux x64"
  },
  {
    id: "namespace",
    name: "Namespace",
    adapter: "GitHub-compatible runner labels",
    quota: "unit minutes",
    notes: "supports profiles"
  }
];
function listProviders() {
  return providers.map((provider) => ({ ...provider }));
}
function formatProviderList(items, format) {
  if (format === "json") return `${JSON.stringify({ providers: items }, null, 2)}
`;
  return [
    "id	name	quota	notes",
    ...items.map((provider) => `${provider.id}	${provider.name}	${provider.quota}	${provider.notes}`)
  ].join("\n") + "\n";
}

// src/setup.ts
var import_node_fs5 = require("fs");
var import_node_path5 = require("path");
var import_yaml3 = require("yaml");
var SUPPORTED_PROVIDERS = ["github", "blacksmith"];
function setupGitHubActions(options) {
  if (options.workflows.length === 0) throw new Error("at least one --workflow is required");
  if (options.githubMinutes !== void 0 && options.githubPlan !== void 0) {
    throw new Error("use either --github-plan or --github-minutes, not both");
  }
  const cwd = options.cwd ?? process.cwd();
  const configPath = (0, import_node_path5.resolve)(cwd, options.configPath ?? ".freelane.yml");
  if ((0, import_node_fs5.existsSync)(configPath) && !options.force) {
    throw new Error(`${configPath} already exists; use migrate for an existing config or pass --force to replace it`);
  }
  const providers2 = normalizeProviders(options.providers);
  const discovered = options.workflows.map((workflow) => discoverWorkflow((0, import_node_path5.resolve)(cwd, workflow)));
  if (options.workstations !== void 0 && !/^https:\/\/[^/]+\/?$/.test(options.workstations)) {
    throw new Error("--workstations must be your Freelane's https address, such as https://ci.example.com");
  }
  const config = buildDiscoveredConfig(discovered, providers2, githubMinutesFor(options), options.workstations);
  const migrations = discovered.map((workflow) => {
    const jobMap = Object.fromEntries(workflow.jobs.map((job) => [job.id, configKey(workflow.path, job.id, discovered)]));
    const migration = migrateGitHubActionsWorkflowContent(config, workflow.raw, {
      configPath: relativeConfigPath(cwd, configPath),
      force: options.force,
      jobMap,
      uses: options.uses
    });
    return { workflow, migration };
  });
  if (migrations.every(({ migration }) => !migration.changed)) {
    throw new Error("no routable jobs found; setup supports literal GitHub or Blacksmith runs-on labels");
  }
  (0, import_node_fs5.mkdirSync)((0, import_node_path5.dirname)(configPath), { recursive: true });
  (0, import_node_fs5.writeFileSync)(configPath, (0, import_yaml3.stringify)({ $schema: CONFIG_SCHEMA_URL, ...config }, { lineWidth: 0 }), "utf8");
  for (const { workflow, migration } of migrations) {
    if (migration.changed) (0, import_node_fs5.writeFileSync)(workflow.path, migration.content, "utf8");
  }
  return {
    config: configPath,
    jobs: Object.keys(config.jobs).length,
    skipped: discovered.flatMap((workflow) => workflow.skipped.map((job) => ({ ...job, workflow: workflow.path }))),
    workflows: migrations.map(({ workflow, migration }) => ({ path: workflow.path, routed: migration.routed.length }))
  };
}
function discoverWorkflow(path) {
  const raw = (0, import_node_fs5.readFileSync)(path, "utf8");
  const workflow = (0, import_yaml3.parse)(raw);
  if (!isRecord4(workflow.jobs)) throw new Error(`${path} must define jobs`);
  const jobs = [];
  const skipped = [];
  for (const [id, value] of Object.entries(workflow.jobs)) {
    if (id === "freelane") continue;
    if (!isRecord4(value) || typeof value["runs-on"] !== "string") {
      skipped.push({ workflowJob: id, reason: "runs-on is not a literal string" });
      continue;
    }
    const config = jobConfigFromRunner(value["runs-on"]);
    if (!config) {
      skipped.push({ workflowJob: id, reason: `unsupported runner: ${value["runs-on"]}` });
      continue;
    }
    jobs.push({ id, config });
  }
  return { path, raw, jobs, skipped };
}
function buildDiscoveredConfig(workflows, hostedIds, githubMinutes, workstations) {
  const providers2 = {};
  for (const provider of hostedIds) {
    providers2[provider] = provider === "blacksmith" ? { enabled: true, free_minutes_per_month: 3e3 } : githubMinutes === void 0 ? { enabled: true } : { enabled: true, free_minutes_per_month: githubMinutes };
  }
  const providerIds = [...hostedIds];
  if (workstations !== void 0) {
    providers2.workstations = { kind: "self_hosted", workstations: true, freelane_url: workstations.replace(/\/$/, "") };
    providerIds.push("workstations");
  }
  const jobs = {};
  for (const workflow of workflows) {
    for (const job of workflow.jobs) {
      const key = configKey(workflow.path, job.id, workflows);
      jobs[key] = { ...job.config, providers: [...providerIds] };
    }
  }
  return {
    version: 1,
    defaults: {
      paid: "avoid",
      fallback: { mode: "pre_schedule", providers: paidFallbackProviders(hostedIds) }
    },
    providers: providers2,
    jobs
  };
}
function githubMinutesFor(options) {
  if (options.githubMinutes !== void 0) return options.githubMinutes;
  if (options.githubPlan === "public") return void 0;
  if (options.githubPlan === "free") return 2e3;
  if (options.githubPlan === "pro" || options.githubPlan === "team") return 3e3;
  if (options.githubPlan === "enterprise") return 5e4;
  return 0;
}
function paidFallbackProviders(providerIds) {
  return providerIds.includes("github") ? ["github"] : providerIds;
}
function configKey(path, id, workflows) {
  const duplicates = workflows.filter((workflow) => workflow.jobs.some((job) => job.id === id));
  if (duplicates.length <= 1) return id;
  const stem = (0, import_node_path5.basename)(path, (0, import_node_path5.extname)(path));
  return `${sanitizeOutputName(stem)}-${id}`;
}
function jobConfigFromRunner(runner) {
  const blacksmith = /^blacksmith-(\d+)vcpu-(.+)$/.exec(runner);
  const platform = blacksmith ? platformOfImage("blacksmith", blacksmith[2]) : platformOfImage("github", runner);
  if (!platform) return void 0;
  return { ...platform, min_vcpu: blacksmith ? Number(blacksmith[1]) : 2 };
}
function normalizeProviders(values) {
  const providers2 = values?.length ? [...new Set(values.flatMap((value) => value.split(",")).filter(Boolean))] : [...SUPPORTED_PROVIDERS];
  if (providers2.length === 0) throw new Error("at least one provider is required");
  const unsupported = providers2.filter((provider) => !SUPPORTED_PROVIDERS.includes(provider));
  if (unsupported.length) throw new Error(`setup currently supports providers: ${SUPPORTED_PROVIDERS.join(", ")}; unsupported: ${unsupported.join(", ")}`);
  return providers2;
}
function relativeConfigPath(cwd, configPath) {
  return (0, import_node_path5.relative)(cwd, configPath).replace(/\\/g, "/");
}
function isRecord4(value) {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

// src/schema.ts
var import__ = __toESM(require("ajv/dist/2020"));
var import_node_fs6 = require("fs");
var import_yaml4 = require("yaml");

// schemas/freelane.schema.json
var freelane_schema_default = {
  $schema: "https://json-schema.org/draft/2020-12/schema",
  $id: "https://raw.githubusercontent.com/thoughts-on-things/freelane-ci/main/schemas/freelane.schema.json",
  title: "Freelane CI config",
  type: "object",
  required: ["version", "providers", "jobs"],
  additionalProperties: false,
  properties: {
    $schema: {
      type: "string"
    },
    version: {
      const: 1
    },
    defaults: {
      type: "object",
      additionalProperties: false,
      properties: {
        paid: {
          enum: ["avoid", "allow", "forbid"]
        },
        reserve: {
          type: "object",
          additionalProperties: {
            type: "number",
            minimum: 0
          }
        },
        fallback: {
          type: "object",
          additionalProperties: false,
          properties: {
            mode: {
              const: "pre_schedule"
            },
            providers: {
              type: "array",
              items: {
                type: "string",
                minLength: 1
              }
            }
          }
        },
        alerts: {
          type: "object",
          additionalProperties: false,
          properties: {
            github_summary: {
              type: "boolean"
            },
            github_warning: {
              type: "boolean"
            },
            webhook_url: {
              type: "string"
            }
          }
        }
      }
    },
    providers: {
      type: "object",
      minProperties: 1,
      additionalProperties: {
        $ref: "#/$defs/provider"
      }
    },
    jobs: {
      type: "object",
      minProperties: 1,
      additionalProperties: {
        $ref: "#/$defs/job"
      }
    }
  },
  $defs: {
    runner: {
      oneOf: [
        {
          type: "string",
          minLength: 1
        },
        {
          type: "array",
          items: {
            type: "string",
            minLength: 1
          },
          minItems: 1
        }
      ]
    },
    os_version: {
      type: "string",
      pattern: "^[0-9]+(\\.[0-9]+)?$"
    },
    provider: {
      type: "object",
      additionalProperties: false,
      properties: {
        enabled: {
          type: "boolean"
        },
        free_minutes_per_month: {
          type: "number",
          minimum: 0
        },
        free_credit_usd_per_month: {
          type: "number",
          minimum: 0
        },
        unit_minutes_per_month: {
          type: "number",
          minimum: 0
        },
        used_minutes: {
          type: "number",
          minimum: 0
        },
        used_credit_usd: {
          type: "number",
          minimum: 0
        },
        used_unit_minutes: {
          type: "number",
          minimum: 0
        },
        runner: {
          $ref: "#/$defs/runner"
        },
        profile: {
          type: "string",
          minLength: 1
        },
        owner: {
          type: "string",
          minLength: 1
        },
        scope: {
          enum: ["user", "org", "enterprise", "repo"]
        },
        kind: {
          description: "self_hosted routes to your own runners while one is free.",
          const: "self_hosted"
        },
        labels: {
          description: "Self-hosted: labels every runner in the pool carries; used as the runs-on array.",
          type: "array",
          items: {
            type: "string",
            minLength: 1
          },
          minItems: 1
        },
        os: {
          enum: ["linux", "windows", "macos"]
        },
        arch: {
          enum: ["x64", "arm64"]
        },
        os_version: {
          description: "Self-hosted: OS version the pool runs. Jobs that set os_version route only to a pool with the same one.",
          $ref: "#/$defs/os_version"
        },
        vcpu: {
          type: "number",
          minimum: 1
        },
        max_concurrency: {
          description: "Self-hosted: slots assumed without live runner state.",
          type: "integer",
          minimum: 0
        },
        freelane_url: {
          description: "Self-hosted: a Freelane deployment's public URL. Its control plane counts the pool's free slots; the workflow needs permission id-token: write.",
          type: "string",
          pattern: "^https://"
        },
        pool: {
          description: "Self-hosted: the Freelane pool's name. Defaults to the provider's single label.",
          type: "string",
          pattern: "^[a-z0-9][a-z0-9-]{0,39}$"
        },
        workstations: {
          description: "Self-hosted: route to the workflow actor's own computers that the Freelane at freelane_url lists, each job to one that runs its platform. Needs no labels.",
          type: "boolean"
        },
        max_queue: {
          description: "Self-hosted: jobs allowed to wait for a busy runner before falling through.",
          type: "integer",
          minimum: 0
        },
        require_runner_state: {
          description: "Self-hosted: route here only with live runner state from runners_token.",
          type: "boolean"
        },
        allow_public: {
          description: "Self-hosted: allow routing from public repositories. Default false.",
          type: "boolean"
        },
        free_slots: {
          description: "Self-hosted runtime state, normally set by live capacity sync.",
          type: "integer"
        }
      },
      if: {
        required: ["kind"],
        properties: {
          kind: {
            const: "self_hosted"
          }
        }
      },
      then: {
        anyOf: [
          {
            required: ["labels"]
          },
          {
            required: ["runner"]
          },
          {
            required: ["workstations"],
            properties: { workstations: { const: true } }
          }
        ]
      },
      dependentRequired: {
        workstations: ["kind", "freelane_url"]
      }
    },
    job: {
      type: "object",
      required: ["os"],
      additionalProperties: false,
      properties: {
        os: {
          enum: ["linux", "windows", "macos"]
        },
        arch: {
          description: "Defaults to arm64 on macOS and x64 elsewhere.",
          enum: ["x64", "arm64"]
        },
        os_version: {
          description: `OS image version the job needs, such as "27" (macOS), "24.04" (Ubuntu) or "2025" (Windows). Providers without it are skipped; unset uses each provider's latest image.`,
          $ref: "#/$defs/os_version"
        },
        min_vcpu: {
          type: "number",
          minimum: 1
        },
        estimate_minutes: {
          type: "number",
          minimum: 0
        },
        providers: {
          type: "array",
          items: {
            type: "string",
            minLength: 1
          },
          minItems: 1
        },
        runner: {
          $ref: "#/$defs/runner"
        },
        needs_docker: {
          description: "Job needs a Docker daemon (services, container, docker run); never routed to self-hosted pools.",
          type: "boolean"
        }
      }
    }
  }
};

// src/schema.ts
function validateConfigFile(path = findConfigPath()) {
  const config = (0, import_yaml4.parse)((0, import_node_fs6.readFileSync)(path, "utf8"));
  const ajv = new import__.default({ allErrors: true });
  const validate = ajv.compile(freelane_schema_default);
  const schemaValid = validate(config);
  const issues = [
    ...(validate.errors ?? []).map((error) => ({
      path: error.instancePath || "/",
      message: error.message ?? "invalid value"
    })),
    ...semanticIssues(config)
  ];
  return {
    valid: schemaValid && issues.length === 0,
    path,
    issues
  };
}
function formatValidation(result, format) {
  if (format === "json") return `${JSON.stringify(result, null, 2)}
`;
  if (result.valid) return `valid ${result.path}
`;
  return [
    `invalid ${result.path}`,
    ...result.issues.map((issue) => `- ${issue.path} ${issue.message}`)
  ].join("\n") + "\n";
}
function semanticIssues(config) {
  if (!isRecord5(config) || !isRecord5(config.providers) || !isRecord5(config.jobs)) return [];
  const issues = [];
  const providerIds = new Set(Object.keys(config.providers));
  if (isRecord5(config.defaults)) {
    if (isRecord5(config.defaults.reserve)) {
      for (const providerId of Object.keys(config.defaults.reserve)) {
        if (!providerIds.has(providerId)) {
          issues.push({
            path: pointer("defaults", "reserve", providerId),
            message: `references unknown provider "${providerId}"`
          });
        }
      }
    }
    if (isRecord5(config.defaults.fallback)) {
      issues.push(...providerReferenceIssues(config.defaults.fallback.providers, pointer("defaults", "fallback", "providers"), providerIds));
    }
  }
  for (const [jobId, job] of Object.entries(config.jobs)) {
    if (isRecord5(job)) {
      issues.push(...providerReferenceIssues(job.providers, pointer("jobs", jobId, "providers"), providerIds));
    }
  }
  return issues;
}
function providerReferenceIssues(value, path, providerIds) {
  if (!Array.isArray(value)) return [];
  return value.flatMap((providerId, index) => {
    if (typeof providerId !== "string" || providerIds.has(providerId)) return [];
    return [{
      path: `${path}/${index}`,
      message: `references unknown provider "${providerId}"`
    }];
  });
}
function pointer(...segments) {
  return `/${segments.map((segment) => segment.replace(/~/g, "~0").replace(/\//g, "~1")).join("/")}`;
}
function isRecord5(value) {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

// src/usage.ts
function usageReport(config) {
  const entries = Object.entries(config.providers).map(([providerId, provider]) => {
    const quotaUnit = quotaUnitForProvider(provider);
    const reserve = config.defaults?.reserve?.[providerId] ?? 0;
    const quota = quotaFor(provider, quotaUnit, reserve);
    return {
      provider: providerId,
      enabled: provider.enabled !== false,
      quotaUnit,
      total: usageAmount(quota.total),
      used: roundQuota(quota.used),
      reserve: roundQuota(reserve),
      available: usageAmount(quota.available)
    };
  });
  return { entries };
}
function formatUsageReport(report, format) {
  if (format === "json") return `${JSON.stringify(report, null, 2)}
`;
  return [
    "provider	enabled	total	used	reserve	available",
    ...report.entries.map((entry) => [
      entry.provider,
      String(entry.enabled),
      formatAmount2(entry.total, entry.quotaUnit),
      formatAmount2(entry.used, entry.quotaUnit),
      formatAmount2(entry.reserve, entry.quotaUnit),
      formatAmount2(entry.available, entry.quotaUnit)
    ].join("	"))
  ].join("\n") + "\n";
}
function usageAmount(value) {
  if (!Number.isFinite(value)) return "unlimited";
  return roundQuota(value);
}
function formatAmount2(value, unit) {
  if (value === "unlimited") return value;
  if (unit === "unlimited") return String(value);
  return `${value} ${displayUnit(unit)}`;
}

// src/usage-state.ts
var import_node_fs7 = require("fs");
var import_node_path6 = require("path");
var DEFAULT_USAGE_STATE = ".freelane-usage.json";
function loadUsageState(path = DEFAULT_USAGE_STATE) {
  const parsed = JSON.parse((0, import_node_fs7.readFileSync)(path, "utf8"));
  if (parsed.source !== "github-actions" || !parsed.providers) {
    throw new Error(`${path}: unsupported usage state`);
  }
  return parsed;
}
function applyUsageState(config, state) {
  const next = copyConfig2(config);
  for (const [providerId, total] of Object.entries(state.providers)) {
    const provider = next.providers[providerId];
    if (!provider || quotaUnitForProvider(provider) !== "minutes") continue;
    provider.used_minutes = roundQuota(Math.max(provider.used_minutes ?? 0, total.minutes));
  }
  for (const [jobId, job] of Object.entries(next.jobs)) {
    if (job.estimate_minutes !== void 0) continue;
    const learned = learnedEstimateMinutes(jobId, job, state);
    if (learned !== void 0) job.estimate_minutes = learned;
  }
  return next;
}
function applyUsageStateIfPresent(config, options = {}) {
  if (options.disabled) return config;
  const path = (0, import_node_path6.resolve)(options.path ?? DEFAULT_USAGE_STATE);
  if (!options.path && !(0, import_node_fs7.existsSync)(path)) return config;
  return applyUsageState(config, loadUsageState(path));
}
function copyConfig2(config) {
  return {
    ...config,
    defaults: config.defaults ? { ...config.defaults } : void 0,
    providers: Object.fromEntries(
      Object.entries(config.providers).map(([id, provider]) => [id, { ...provider }])
    ),
    jobs: Object.fromEntries(
      Object.entries(config.jobs).map(([id, job]) => [id, { ...job }])
    )
  };
}
// Annotate the CommonJS export names for ESM import in node:
0 && (module.exports = {
  CONFIG_SCHEMA_URL,
  DEFAULT_ACTION_REF,
  DEFAULT_USAGE_STATE,
  DEFAULT_WORKFLOW_OUTPUT,
  applySelfHostedCapacity,
  applyUsageState,
  applyUsageStateIfPresent,
  collectGitHubUsage,
  displayUnit,
  doctorConfig,
  findConfigPath,
  formatDecision,
  formatDoctor,
  formatGitHubUsageState,
  formatPlan,
  formatProviderList,
  formatUsageReport,
  formatValidation,
  freelanePool,
  generateGitHubActionsWorkflow,
  getRunnerOption,
  githubActionsAliases,
  inferProvider,
  isSelfHosted,
  learnedEstimateMinutes,
  listProviders,
  loadConfig,
  loadUsageState,
  migrateGitHubActionsWorkflow,
  migrateGitHubActionsWorkflowContent,
  planFreelane,
  providerFactories,
  quotaFor,
  resolveFreelane,
  roundQuota,
  routeContextFromEvent,
  sanitizeOutputName,
  selfHostedSlots,
  setupGitHubActions,
  starterConfig,
  usageReport,
  validateConfigFile,
  withoutRunnerState,
  writeGitHubActionsWorkflow,
  writeGitHubUsageState,
  writeStarterConfig
});
