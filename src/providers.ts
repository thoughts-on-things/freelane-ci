import type { JobConfig, ProviderConfig, QuotaUnit, RouteContext, RunnerArch, RunnerOption, RunnerOs } from "./types";
import { archFor } from "./platform";
import { quotaUnitForProvider } from "./quota";
import { isSelfHosted, selfHostedRunner } from "./self-hosted";

type ProviderFactory = (provider: ProviderConfig, job: JobConfig) => RunnerOption | undefined;

const VCPU_SIZES = [2, 4, 8, 16, 32];
const MAC_VCPU_SIZES = [6, 12];
const ZIPLINE_VCPU_SIZES = [2, 4, 8, 16, 24, 28, 32, 48, 64];

export const providerFactories: Record<string, ProviderFactory> = {
  github: githubRunner,
  blacksmith: blacksmithRunner,
  ubicloud: ubicloudRunner,
  warpbuild: warpbuildRunner,
  zipline: ziplineRunner,
  namespace: namespaceRunner
};

export function getRunnerOption(
  providerId: string,
  provider: ProviderConfig,
  job: JobConfig,
  context?: RouteContext
): RunnerOption | undefined {
  if (isSelfHosted(provider)) return selfHostedRunner(providerId, provider, job, context);

  if (provider.runner) {
    const vcpu = job.min_vcpu ?? 2;
    return option(providerId, provider.runner, vcpu, priceFor(providerId, job, vcpu), job, quotaUnitForProvider(provider));
  }

  const factory = providerFactories[providerId];
  return factory?.(provider, job);
}

// Each provider's OS images, by job platform. `latest` serves jobs without os_version; `versions` maps an
// os_version to the image that runs it. A platform or version missing here means the provider doesn't offer it.
interface PlatformImages {
  latest: string;
  versions: Record<string, string>;
}
type Images = Partial<Record<`${RunnerOs}-${RunnerArch}`, PlatformImages>>;

const IMAGES: Record<string, Images> = {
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

function imageFor(provider: string, job: JobConfig): string | undefined {
  const platform = IMAGES[provider][`${job.os}-${archFor(job.os, job.arch)}`];
  if (!platform) return undefined;
  return job.os_version === undefined ? platform.latest : platform.versions[job.os_version];
}

/** The platform a provider's image runs, so a workflow's runs-on label can become a job config. */
export function platformOfImage(provider: string, image: string): Pick<JobConfig, "os" | "arch" | "os_version"> | undefined {
  for (const [key, platform] of Object.entries(IMAGES[provider] ?? {})) {
    const [os, arch] = key.split("-") as [RunnerOs, RunnerArch];
    if (platform.latest === image) return { os, arch };
    const version = Object.keys(platform.versions).find((candidate) => platform.versions[candidate] === image);
    if (version) return { os, arch, os_version: version };
  }
  return undefined;
}

function githubRunner(provider: ProviderConfig, job: JobConfig): RunnerOption | undefined {
  const image = imageFor("github", job);
  if (image === undefined) return undefined;
  return option("github", image, job.min_vcpu ?? 2, undefined, job, quotaUnitForProvider(provider));
}

function blacksmithRunner(provider: ProviderConfig, job: JobConfig): RunnerOption | undefined {
  const image = imageFor("blacksmith", job);
  if (image === undefined) return undefined;
  const vcpu = nearestVcpu(job.min_vcpu, job.os === "macos" ? MAC_VCPU_SIZES : VCPU_SIZES);
  return option("blacksmith", `blacksmith-${vcpu}vcpu-${image}`, vcpu, priceFor("blacksmith", job, vcpu), job, quotaUnitForProvider(provider));
}

function ubicloudRunner(provider: ProviderConfig, job: JobConfig): RunnerOption | undefined {
  const image = imageFor("ubicloud", job);
  if (image === undefined) return undefined;
  const vcpu = nearestVcpu(job.min_vcpu, [2, 4, 8, 16, 30]);
  return option("ubicloud", `ubicloud-standard-${vcpu}${image}`, vcpu, priceFor("ubicloud", job, vcpu), job, quotaUnitForProvider(provider));
}

function warpbuildRunner(provider: ProviderConfig, job: JobConfig): RunnerOption | undefined {
  const image = imageFor("warpbuild", job);
  if (image === undefined) return undefined;
  const sizes = job.os === "macos" ? MAC_VCPU_SIZES : job.os === "windows" ? [4, 8, 16, 32] : VCPU_SIZES;
  const vcpu = nearestVcpu(job.min_vcpu, sizes);
  return option("warpbuild", `warp-${image}-${vcpu}x`, vcpu, priceFor("warpbuild", job, vcpu), job, quotaUnitForProvider(provider));
}

function ziplineRunner(provider: ProviderConfig, job: JobConfig): RunnerOption | undefined {
  const image = imageFor("zipline", job);
  if (image === undefined) return undefined;
  const vcpu = nearestVcpu(job.min_vcpu, ZIPLINE_VCPU_SIZES);
  return option("zipline", `zipline-${vcpu}vcpu${image}`, vcpu, priceFor("zipline", job, vcpu), job, quotaUnitForProvider(provider, "unit_minutes"));
}

function namespaceRunner(provider: ProviderConfig, job: JobConfig): RunnerOption | undefined {
  if (provider.profile) {
    return option("namespace", `namespace-profile-${provider.profile}`, job.min_vcpu ?? 4, undefined, job, quotaUnitForProvider(provider));
  }

  const image = imageFor("namespace", job);
  if (image === undefined) return undefined;
  const vcpu = nearestVcpu(job.min_vcpu, job.os === "macos" ? MAC_VCPU_SIZES : VCPU_SIZES);
  const memory = job.os === "macos" ? (vcpu === 12 ? 28 : 14) : vcpu * 2;
  return option("namespace", `nscloud-${image}-${vcpu}x${memory}`, vcpu, undefined, job, quotaUnitForProvider(provider, "unit_minutes"));
}

function option(
  provider: string,
  runner: string | string[],
  vcpu: number,
  unitPriceUsd: number | undefined,
  job: JobConfig,
  quotaUnit: QuotaUnit
): RunnerOption {
  const minutes = job.estimate_minutes ?? 10;
  const quotaBurn = quotaUnit === "unlimited" ? 0 : quotaUnit === "usd" ? minutes * (unitPriceUsd ?? 0) : unitBurn(provider, job.os, archFor(job.os, job.arch), vcpu, minutes);
  return { provider, runner, vcpu, unitPriceUsd, quotaBurn, quotaUnit };
}

function unitBurn(provider: string, os: RunnerOs, arch: string, vcpu: number, minutes: number): number {
  if (provider === "zipline") return vcpu * minutes;
  if (provider === "namespace") return vcpu * minutes * platformMultiplier(os);
  if (provider === "blacksmith") return Math.max(1, vcpu / 2) * minutes * blacksmithMultiplier(os, arch);
  if (provider === "github") return Math.max(1, vcpu / 2) * minutes * platformMultiplier(os);
  return minutes;
}

function blacksmithMultiplier(os: RunnerOs, arch: string): number {
  if (os === "windows") return 2;
  if (os === "macos") return 20 / 3;
  if (arch === "arm64") return 0.625;
  return 1;
}

function platformMultiplier(os: RunnerOs): number {
  if (os === "windows") return 2;
  if (os === "macos") return 10;
  return 1;
}

// USD per minute. Base rates are for 2 vCPU (6 vCPU on macOS); larger sizes scale linearly.
function priceFor(provider: string, job: JobConfig, vcpu: number): number | undefined {
  const base = basePriceFor(provider, job.os, archFor(job.os, job.arch));
  return base === undefined ? undefined : base * vcpu / (job.os === "macos" ? 6 : 2);
}

function basePriceFor(provider: string, os: RunnerOs, arch: string): number | undefined {
  if (provider === "blacksmith") {
    if (os === "linux" && arch === "arm64") return 0.0025;
    if (os === "windows") return 0.008;
    if (os === "macos") return 0.08;
    return 0.004;
  }
  if (provider === "ubicloud") {
    return 0.00125;
  }
  if (provider === "zipline") {
    return 0.002;
  }
  if (provider === "warpbuild") {
    if (os === "linux" && arch === "arm64") return 0.003;
    if (os === "windows") return 0.008;
    if (os === "macos") return 0.08;
    return 0.004;
  }
  return undefined;
}

function nearestVcpu(min = 2, sizes = VCPU_SIZES): number {
  return sizes.find((size) => size >= min) ?? sizes[sizes.length - 1];
}
