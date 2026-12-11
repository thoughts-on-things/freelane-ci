export type RunnerOs = "linux" | "windows" | "macos";
export type RunnerArch = "x64" | "arm64";
export type PaidPolicy = "avoid" | "allow" | "forbid";
export type QuotaUnit = "minutes" | "usd" | "unit_minutes" | "unlimited";
export interface FreelaneConfig {
    version: 1;
    defaults?: DefaultsConfig;
    providers: Record<string, ProviderConfig>;
    jobs: Record<string, JobConfig>;
}
export interface DefaultsConfig {
    paid?: PaidPolicy;
    reserve?: Record<string, number>;
    fallback?: {
        mode?: "pre_schedule";
        providers?: string[];
    };
    alerts?: {
        github_summary?: boolean;
        github_warning?: boolean;
        webhook_url?: string;
    };
}
export type ProviderKind = "self_hosted";
export interface ProviderConfig {
    enabled?: boolean;
    kind?: ProviderKind;
    free_minutes_per_month?: number;
    free_credit_usd_per_month?: number;
    unit_minutes_per_month?: number;
    used_minutes?: number;
    used_credit_usd?: number;
    used_unit_minutes?: number;
    runner?: string | string[];
    profile?: string;
    owner?: string;
    scope?: "user" | "org" | "enterprise" | "repo";
    /** Self-hosted: every label a runner must carry. Becomes the runs-on array. */
    labels?: string[];
    /** Self-hosted: platform the pool serves. */
    os?: RunnerOs;
    arch?: RunnerArch;
    vcpu?: number;
    /** Self-hosted: slots assumed when live runner state is unavailable. */
    max_concurrency?: number;
    /** Self-hosted: a Freelane deployment's public URL. Its control plane counts the pool's free slots. */
    freelane_url?: string;
    /** Self-hosted: the Freelane pool's name. Defaults to the provider's single label. */
    pool?: string;
    /** Self-hosted: jobs allowed to wait for a busy runner before falling through. */
    max_queue?: number;
    /** Self-hosted: route here only with live runner state (runners_token), so a pool that's down or not set up is never picked. */
    require_runner_state?: boolean;
    /** Self-hosted: allow routing from public repositories. Off by default. */
    allow_public?: boolean;
    /** Self-hosted runtime state: free runner slots, set by live capacity sync. */
    free_slots?: number;
}
export interface JobConfig {
    os: RunnerOs;
    arch?: RunnerArch;
    min_vcpu?: number;
    estimate_minutes?: number;
    providers?: string[];
    runner?: string | string[];
    /** Job needs a Docker daemon (services:, container:, docker run); skips self-hosted pools. */
    needs_docker?: boolean;
}
export interface RouteContext {
    /** False when routing for a public repository. Undefined means unknown (local preview). */
    repositoryPrivate?: boolean;
    /** True for pull_request events whose head lives in a fork. */
    forkPullRequest?: boolean;
}
export interface RunnerOption {
    provider: string;
    runner: string | string[];
    vcpu: number;
    unitPriceUsd?: number;
    quotaBurn: number;
    quotaUnit: QuotaUnit;
}
export interface Candidate {
    option: RunnerOption;
    available: number;
    paidRequired: boolean;
}
export interface RoutingDecision {
    job: string;
    provider: string;
    runner: string | string[];
    label?: string;
    runsOnJson: string;
    reason: string;
    paidRequired: boolean;
    quotaUnit: QuotaUnit;
    quotaBurn: number;
    available: number;
}
