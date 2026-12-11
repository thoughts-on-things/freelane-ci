import Ajv2020 from "ajv/dist/2020";
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { planFreelane } from "../src/plan";
import { resolveFreelane } from "../src/resolve";
import { applySelfHostedCapacity, routeContextFromEvent, withoutRunnerState } from "../src/self-hosted";
import type { FreelaneConfig, ProviderConfig, RouteContext } from "../src/types";

const privateRepo: RouteContext = { repositoryPrivate: true, forkPullRequest: false };
const labels = ["self-hosted", "linux", "x64", "freelane-homelab"];

function config(homelab: Partial<ProviderConfig> = {}): FreelaneConfig {
  return {
    version: 1,
    providers: {
      homelab: { kind: "self_hosted", labels, os: "linux", vcpu: 2, ...homelab },
      blacksmith: { enabled: true, free_minutes_per_month: 3000 },
      github: { enabled: true }
    },
    jobs: {
      test: { os: "linux", estimate_minutes: 5, providers: ["homelab", "blacksmith", "github"] },
      deploy: { os: "linux", estimate_minutes: 5, providers: ["homelab", "github"] }
    }
  };
}

describe("self_hosted routing", () => {
  it("routes to the pool while a runner is free", () => {
    const decision = resolveFreelane(config({ free_slots: 1 }), "test", privateRepo);

    expect(decision.provider).toBe("homelab");
    expect(decision.runner).toEqual(labels);
    expect(decision.runsOnJson).toBe(JSON.stringify(labels));
    expect(decision.reason).toBe("selected self-hosted homelab with a free runner");
  });

  it("falls through the chain when the pool is busy", () => {
    const decision = resolveFreelane(config({ free_slots: 0 }), "test", privateRepo);

    expect(decision.provider).toBe("blacksmith");
    expect(decision.reason).toContain("homelab skipped: no free runner");
  });

  it("lets jobs wait for a busy runner up to max_queue", () => {
    expect(resolveFreelane(config({ free_slots: 0, max_queue: 1 }), "test", privateRepo).provider).toBe("homelab");
  });

  it.each<[string, RouteContext, string]>([
    ["public repositories", { repositoryPrivate: false }, "public repository"],
    ["fork pull requests", { repositoryPrivate: true, forkPullRequest: true }, "pull request from a fork"]
  ])("never routes %s to the pool", (_name, context, reason) => {
    const decision = resolveFreelane(config({ free_slots: 3 }), "test", context);

    expect(decision.provider).toBe("blacksmith");
    expect(decision.reason).toContain(`homelab skipped: ${reason}`);
  });

  it("allows public repositories only when opted in", () => {
    expect(resolveFreelane(config({ free_slots: 1, allow_public: true }), "test", { repositoryPrivate: false }).provider).toBe("homelab");
  });

  it("skips the pool for Docker jobs and other platforms", () => {
    const base = config({ free_slots: 1 });
    base.jobs.docker = { os: "linux", needs_docker: true, providers: ["homelab", "github"] };
    base.jobs.windows = { os: "windows", providers: ["homelab", "github"] };
    base.jobs.big = { os: "linux", min_vcpu: 8, providers: ["homelab", "github"] };

    expect(resolveFreelane(base, "docker", privateRepo).reason).toContain("job needs Docker");
    expect(resolveFreelane(base, "windows", privateRepo).runner).toBe("windows-latest");
    expect(resolveFreelane(base, "big", privateRepo).reason).toContain("pool has 2 vCPU");
  });

  it("routes a pinned OS version only to a pool that serves it", () => {
    const base = config({ free_slots: 1, os: "macos", os_version: "27" });
    base.jobs.ios = { os: "macos", os_version: "27", providers: ["homelab", "github"] };
    base.jobs.old = { os: "macos", os_version: "26", providers: ["homelab", "github"] };
    const unpinned = config({ free_slots: 1, os: "macos", arch: "arm64" });
    unpinned.jobs.ios = base.jobs.ios;

    expect(resolveFreelane(base, "ios", privateRepo).provider).toBe("homelab");
    expect(resolveFreelane(base, "old", privateRepo).reason).toContain("homelab skipped: pool doesn't serve macos 26");
    expect(resolveFreelane(unpinned, "ios", privateRepo).reason).toContain("homelab skipped: pool doesn't serve macos 27");
  });

  it("uses one slot per planned job", () => {
    const plan = planFreelane(config({ free_slots: 1 }), ["test", "deploy"], privateRepo);

    expect(plan.decisions.map((decision) => decision.provider)).toEqual(["homelab", "github"]);
  });

  it("falls back to max_concurrency without live state", () => {
    expect(resolveFreelane(config({ max_concurrency: 0 }), "test", privateRepo).provider).toBe("blacksmith");
    expect(resolveFreelane(config(), "test", privateRepo).provider).toBe("homelab");
  });
});

describe("routeContextFromEvent", () => {
  it("treats anything but private: true as public", () => {
    expect(routeContextFromEvent(undefined).repositoryPrivate).toBe(false);
    expect(routeContextFromEvent({ repository: { private: true } }).repositoryPrivate).toBe(true);
  });

  it("detects fork pull requests", () => {
    const event = {
      repository: { private: true, full_name: "acme/app" },
      pull_request: { head: { repo: { full_name: "someone/app", fork: true } } }
    };
    expect(routeContextFromEvent(event).forkPullRequest).toBe(true);
    expect(routeContextFromEvent({ ...event, pull_request: { head: { repo: { full_name: "acme/app", fork: false } } } }).forkPullRequest).toBe(false);
  });
});

describe("applySelfHostedCapacity", () => {
  const runs = { workflow_runs: [{ id: 7 }] };
  const jobs = {
    jobs: [
      { status: "queued", labels },
      { status: "in_progress", labels: ["ubuntu-latest"] }
    ]
  };

  function fetchFor(runners: unknown, seen: string[] = []) {
    return async (url: string) => {
      seen.push(url);
      const body = url.includes("/actions/runners") ? runners : url.includes("/runs/7/jobs") ? jobs : url.includes("status=queued") ? runs : { workflow_runs: [] };
      return { ok: true, status: 200, statusText: "OK", json: async () => body };
    };
  }

  it("subtracts queued jobs from idle online runners", async () => {
    const seen: string[] = [];
    const runners = {
      runners: [
        { status: "online", busy: false, labels: labels.map((name) => ({ name })) },
        { status: "online", busy: false, labels: labels.map((name) => ({ name: name.toUpperCase() })) },
        { status: "online", busy: true, labels: labels.map((name) => ({ name })) },
        { status: "offline", busy: false, labels: labels.map((name) => ({ name })) }
      ]
    };

    const next = await applySelfHostedCapacity(config({ scope: "org" }), {
      repo: "acme/app",
      token: "t",
      runnersToken: "r",
      fetchImpl: fetchFor(runners, seen)
    });

    expect(next.providers.homelab.free_slots).toBe(1);
    expect(seen.some((url) => url.includes("/orgs/acme/actions/runners"))).toBe(true);
  });

  describe("Freelane pools", () => {
    const freelane = { labels: ["linux"], freelane_url: "https://ci.example.com/" };

    function controlPlane(status: number, body: unknown, seen: Array<{ url: string; init?: unknown }> = []) {
      return async (url: string, init?: unknown) => {
        seen.push({ url, init });
        return { ok: status < 300, status, statusText: "", json: async () => body };
      };
    }

    it("reads free slots from the control plane with an OIDC token for its address", async () => {
      const seen: Array<{ url: string; init?: unknown }> = [];
      const audiences: string[] = [];
      const next = await applySelfHostedCapacity(config(freelane), {
        repo: "acme/app",
        idToken: async (audience) => {
          audiences.push(audience);
          return "oidc";
        },
        fetchImpl: controlPlane(200, { freeSlots: 3 }, seen)
      });

      expect(next.providers.homelab.free_slots).toBe(3);
      expect(audiences).toEqual(["https://ci.example.com"]);
      expect(seen).toEqual([{
        url: "https://ci.example.com/freelane.v1.CapacityService/GetCapacity",
        init: {
          method: "POST",
          headers: { Authorization: "Bearer oidc", "Content-Type": "application/json", "Connect-Protocol-Version": "1" },
          body: JSON.stringify({ pool: "linux" })
        }
      }]);
    });

    it("reads a full pool as zero", async () => {
      const next = await applySelfHostedCapacity(config({ ...freelane, pool: "linux" }), {
        repo: "acme/app",
        idToken: async () => "oidc",
        fetchImpl: controlPlane(200, {})
      });
      expect(next.providers.homelab.free_slots).toBe(0);
      expect(resolveFreelane(next, "test", privateRepo).provider).toBe("blacksmith");
    });

    it.each([
      ["without an OIDC token", {}, controlPlane(200, {}), "id-token: write"],
      ["when the control plane refuses", { idToken: async () => "oidc" }, controlPlane(404, { code: "not_found", message: "no pool \"linux\" serves acme/app" }), "no pool"],
      ["without a pool name", { idToken: async () => "oidc" }, controlPlane(200, {}), "needs pool"]
    ])("fails %s", async (name, options, fetchImpl, message) => {
      const provider = name === "without a pool name" ? { ...freelane, labels: ["self-hosted", "linux"] } : freelane;
      await expect(applySelfHostedCapacity(config(provider), { repo: "acme/app", fetchImpl, ...options })).rejects.toThrow(message);
    });
  });

  it("closes pools that require live runner state when there is no runners token", async () => {
    const next = await applySelfHostedCapacity(config({ max_concurrency: 2, require_runner_state: true }), {
      repo: "acme/app",
      token: "t",
      fetchImpl: fetchFor({ runners: [] })
    });

    expect(next.providers.homelab.free_slots).toBe(0);
    expect(resolveFreelane(next, "test", privateRepo).provider).toBe("blacksmith");
    expect(withoutRunnerState(config({ require_runner_state: true })).providers.homelab.free_slots).toBe(0);
    expect(withoutRunnerState(config()).providers.homelab.free_slots).toBeUndefined();
  });

  it("uses max_concurrency minus active jobs without a runners token", async () => {
    const next = await applySelfHostedCapacity(config({ max_concurrency: 2 }), {
      repo: "acme/app",
      token: "t",
      fetchImpl: fetchFor({ runners: [] })
    });

    expect(next.providers.homelab.free_slots).toBe(1);
  });
});

describe("self_hosted schema", () => {
  const validate = new Ajv2020({ allErrors: true }).compile(JSON.parse(readFileSync("schemas/freelane.schema.json", "utf8")));

  it("requires labels or a runner", () => {
    const base = { version: 1, jobs: { test: { os: "linux" } } };
    expect(validate({ ...base, providers: { homelab: { kind: "self_hosted" } } })).toBe(false);
    expect(validate({ ...base, providers: { homelab: { kind: "self_hosted", labels, max_queue: 1 } } })).toBe(true);
    expect(validate({ ...base, providers: { homelab: { kind: "self_hosted", labels: ["linux"], freelane_url: "https://ci.example.com" } } })).toBe(true);
    expect(validate({ ...base, providers: { homelab: { kind: "self_hosted", labels: ["linux"], freelane_url: "http://ci.example.com" } } })).toBe(false);
  });
});
