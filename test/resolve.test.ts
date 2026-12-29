import { describe, expect, it } from "vitest";
import type { FreelaneConfig, JobConfig } from "../src/types";
import { resolveFreelane } from "../src/resolve";

const baseConfig: FreelaneConfig = {
  version: 1,
  defaults: {
    paid: "avoid",
    fallback: {
      mode: "pre_schedule",
      providers: ["github"]
    }
  },
  providers: {
    github: { enabled: true },
    blacksmith: { enabled: true, free_minutes_per_month: 3000 },
    ubicloud: { enabled: true, free_credit_usd_per_month: 2 },
    warpbuild: { enabled: true, free_credit_usd_per_month: 10 },
    zipline: { enabled: true, unit_minutes_per_month: 12000 },
    namespace: { enabled: true, unit_minutes_per_month: 100000 }
  },
  jobs: {
    test: {
      os: "linux",
      arch: "x64",
      min_vcpu: 2,
      estimate_minutes: 8,
      providers: ["blacksmith", "ubicloud", "github"]
    }
  }
};

describe("resolveFreelane", () => {
  it("selects the first provider with configured free quota", () => {
    const decision = resolveFreelane(baseConfig, "test");

    expect(decision.provider).toBe("blacksmith");
    expect(decision.runner).toBe("blacksmith-2vcpu-ubuntu-2404");
    expect(decision.runsOnJson).toBe('"blacksmith-2vcpu-ubuntu-2404"');
    expect(decision.paidRequired).toBe(false);
  });

  it("falls back when earlier providers are out of quota", () => {
    const config: FreelaneConfig = {
      ...baseConfig,
      providers: {
        ...baseConfig.providers,
        blacksmith: {
          enabled: true,
          free_minutes_per_month: 3000,
          used_minutes: 3000
        }
      }
    };

    const decision = resolveFreelane(config, "test");

    expect(decision.provider).toBe("ubicloud");
    expect(decision.runner).toBe("ubicloud-standard-2");
  });

  it("uses configured fallback providers when free quota is gone", () => {
    const config: FreelaneConfig = {
      ...baseConfig,
      providers: {
        ...baseConfig.providers,
        blacksmith: { enabled: true, free_minutes_per_month: 1, used_minutes: 1 },
        ubicloud: { enabled: true, free_credit_usd_per_month: 0, used_credit_usd: 0 }
      }
    };

    const decision = resolveFreelane(config, "test");

    expect(decision.provider).toBe("github");
    expect(decision.runner).toBe("ubuntu-latest");
  });

  it("supports Namespace unit-minute labels", () => {
    const config: FreelaneConfig = {
      ...baseConfig,
      jobs: {
        test: {
          os: "linux",
          arch: "arm64",
          min_vcpu: 4,
          estimate_minutes: 10,
          providers: ["namespace"]
        }
      }
    };

    const decision = resolveFreelane(config, "test");

    expect(decision.provider).toBe("namespace");
    expect(decision.runner).toBe("nscloud-ubuntu-24.04-arm64-4x8");
    expect(decision.quotaBurn).toBe(40);
  });

  it("burns Zipline quota per vCPU-minute", () => {
    const jobs: FreelaneConfig["jobs"] = { test: { os: "linux", min_vcpu: 8, estimate_minutes: 10, providers: ["zipline"] } };
    const usd = { ...baseConfig.providers, zipline: { enabled: true, free_credit_usd_per_month: 12 } };

    expect(resolveFreelane({ ...baseConfig, jobs }, "test").quotaBurn).toBe(80);
    expect(resolveFreelane({ ...baseConfig, jobs, providers: usd }, "test").quotaBurn).toBe(0.08);
  });

  it.each<JobConfig>([
    { os: "linux", arch: "arm64" },
    { os: "macos" },
    { os: "linux", os_version: "22.04" }
  ])("skips Zipline for %j", (job) => {
    const config: FreelaneConfig = { ...baseConfig, jobs: { test: { ...job, providers: ["zipline", "github"] } } };

    expect(resolveFreelane(config, "test").provider).toBe("github");
  });

  it("supports Namespace macOS labels", () => {
    const config: FreelaneConfig = {
      ...baseConfig,
      jobs: {
        test: {
          os: "macos",
          arch: "arm64",
          min_vcpu: 6,
          estimate_minutes: 10,
          providers: ["namespace"]
        }
      }
    };

    const decision = resolveFreelane(config, "test");

    expect(decision.runner).toBe("nscloud-macos-sequoia-arm64-6x14");
  });

  it("uses Blacksmith normalized free-minute rates", () => {
    const jobs: FreelaneConfig["jobs"] = {
      arm: { os: "linux", arch: "arm64", min_vcpu: 2, estimate_minutes: 10, providers: ["blacksmith"] },
      windows: { os: "windows", arch: "x64", min_vcpu: 2, estimate_minutes: 10, providers: ["blacksmith"] },
      macos: { os: "macos", arch: "arm64", min_vcpu: 6, estimate_minutes: 10, providers: ["blacksmith"] }
    };
    const config: FreelaneConfig = { ...baseConfig, jobs };

    expect(resolveFreelane(config, "arm").quotaBurn).toBe(6.25);
    expect(resolveFreelane(config, "windows").quotaBurn).toBe(20);
    expect(resolveFreelane(config, "macos").quotaBurn).toBe(200);
  });

  it("scales USD credit burn with runner size", () => {
    const jobs: FreelaneConfig["jobs"] = {
      small: { os: "linux", arch: "x64", min_vcpu: 2, estimate_minutes: 10, providers: ["ubicloud"] },
      large: { os: "linux", arch: "arm64", min_vcpu: 8, estimate_minutes: 10, providers: ["ubicloud"] },
      windows: { os: "windows", arch: "x64", min_vcpu: 2, estimate_minutes: 10, providers: ["warpbuild"] },
      macos: { os: "macos", arch: "arm64", min_vcpu: 12, estimate_minutes: 10, providers: ["warpbuild"] }
    };
    const config: FreelaneConfig = { ...baseConfig, jobs };

    expect(resolveFreelane(config, "small").quotaBurn).toBe(0.0125);
    expect(resolveFreelane(config, "large").quotaBurn).toBe(0.05);
    expect(resolveFreelane(config, "windows").quotaBurn).toBe(0.16);
    expect(resolveFreelane(config, "macos").quotaBurn).toBe(1.6);
  });

  it.each<[string, JobConfig, string]>([
    ["blacksmith", { os: "macos", os_version: "27" }, "blacksmith-6vcpu-macos-27"],
    ["blacksmith", { os: "macos", os_version: "26", min_vcpu: 12 }, "blacksmith-12vcpu-macos-26"],
    ["blacksmith", { os: "linux", arch: "arm64", os_version: "22.04" }, "blacksmith-2vcpu-ubuntu-2204-arm"],
    ["github", { os: "macos", os_version: "27" }, "xcode-27"],
    ["github", { os: "macos", os_version: "15" }, "macos-15"],
    ["github", { os: "macos", arch: "x64", os_version: "15" }, "macos-15-intel"],
    ["github", { os: "windows", os_version: "2022" }, "windows-2022"],
    ["ubicloud", { os: "linux", arch: "arm64", os_version: "22.04" }, "ubicloud-standard-2-arm-ubuntu-2204"],
    ["warpbuild", { os: "macos", os_version: "26" }, "warp-macos-26-arm64-6x"],
    ["warpbuild", { os: "windows", os_version: "2025" }, "warp-windows-2025-x64-4x"],
    ["zipline", { os: "linux" }, "zipline-2vcpu"],
    ["zipline", { os: "linux", os_version: "26.04", min_vcpu: 20 }, "zipline-24vcpu-ubuntu-2604"],
    ["namespace", { os: "macos", os_version: "26" }, "nscloud-macos-tahoe-arm64-6x14"],
    ["namespace", { os: "linux", os_version: "26.04" }, "nscloud-ubuntu-26.04-amd64-2x4"]
  ])("picks the %s image for %j", (provider, job, runner) => {
    const config: FreelaneConfig = { ...baseConfig, jobs: { test: { ...job, providers: [provider] } } };

    expect(resolveFreelane(config, "test").runner).toBe(runner);
  });

  it("skips providers without the job's OS version", () => {
    const config: FreelaneConfig = {
      ...baseConfig,
      jobs: { ios: { os: "macos", os_version: "27", providers: ["warpbuild", "namespace", "blacksmith"] } }
    };

    expect(resolveFreelane(config, "ios").runner).toBe("blacksmith-6vcpu-macos-27");
    expect(() => resolveFreelane({ ...config, jobs: { ios: { os: "macos", os_version: "14", providers: ["blacksmith"] } } }, "ios"))
      .toThrow("no enabled provider can satisfy job: ios");
  });

  it("guards macOS 27 jobs with the paid policy", () => {
    const config: FreelaneConfig = {
      version: 1,
      defaults: { paid: "forbid" },
      providers: { blacksmith: { enabled: true, free_minutes_per_month: 3000, used_minutes: 2900 } },
      jobs: { ios: { os: "macos", os_version: "27", estimate_minutes: 10, providers: ["blacksmith"] } }
    };

    expect(() => resolveFreelane(config, "ios")).toThrow("free quota unavailable for job: ios");
  });

  it("runs macOS jobs on Apple silicon unless arch says otherwise", () => {
    const jobs: FreelaneConfig["jobs"] = {
      blacksmith: { os: "macos", providers: ["blacksmith"] },
      namespace: { os: "macos", providers: ["namespace"] },
      intel: { os: "macos", arch: "x64", providers: ["blacksmith", "github"] }
    };
    const config: FreelaneConfig = { ...baseConfig, jobs };

    expect(resolveFreelane(config, "blacksmith").runner).toBe("blacksmith-6vcpu-macos-latest");
    expect(resolveFreelane(config, "namespace").runner).toBe("nscloud-macos-sequoia-arm64-6x14");
    expect(resolveFreelane(config, "intel").runner).toBe("macos-26-intel");
  });

  it("honors job-level runner overrides", () => {
    const config: FreelaneConfig = {
      ...baseConfig,
      jobs: {
        test: {
          os: "linux",
          runner: ["self-hosted", "linux", "x64", "gpu"]
        }
      }
    };

    const decision = resolveFreelane(config, "test");

    expect(decision.provider).toBe("manual");
    expect(decision.runsOnJson).toBe('["self-hosted","linux","x64","gpu"]');
  });
});
