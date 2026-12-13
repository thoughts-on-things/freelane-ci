import type { FreelaneConfig, JobConfig, ProviderConfig, RouteContext, RunnerOption } from "./types";
type FetchLike = (url: string, init?: {
    method?: string;
    headers?: Record<string, string>;
    body?: string;
}) => Promise<{
    ok: boolean;
    status: number;
    statusText: string;
    json(): Promise<unknown>;
}>;
export declare function isSelfHosted(provider: ProviderConfig | undefined): boolean;
export declare function selfHostedLabels(provider: ProviderConfig): string[];
/** Why a self-hosted pool can't take this job, or undefined when it can. */
export declare function selfHostedSkipReason(provider: ProviderConfig, job: JobConfig, context?: RouteContext): string | undefined;
/** Free slots plus allowed queue. Live state wins over the configured concurrency. */
export declare function selfHostedSlots(provider: ProviderConfig): number;
export declare function selfHostedRunner(providerId: string, provider: ProviderConfig, job: JobConfig, context?: RouteContext): RunnerOption | undefined;
/** Take one slot after a job is planned onto the pool, or onto the workstation pool it was given. */
export declare function consumeSelfHostedSlot(provider: ProviderConfig, runner: string | string[]): void;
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
/**
 * Sets free_slots on each self-hosted provider.
 * Freelane pools (freelane_url): the control plane's count, read with the workflow's OIDC token.
 * With runnersToken: idle online runners carrying the labels, minus this repository's queued jobs for them.
 * Without: max_concurrency minus this repository's queued and running jobs for the labels.
 */
export declare function applySelfHostedCapacity(config: FreelaneConfig, options: CapacityOptions): Promise<FreelaneConfig>;
/** The pool's name on the control plane: its scale set, which is also its only runs-on label. */
export declare function freelanePool(provider: ProviderConfig): string | undefined;
/** Marks every self-hosted provider that needs live runner state as full. */
export declare function withoutRunnerState(config: FreelaneConfig): FreelaneConfig;
/** Reads repository visibility and fork status from the workflow event payload. */
/** Who started a run, from the runner's GITHUB_EVENT_NAME, GITHUB_ACTOR and GITHUB_TRIGGERING_ACTOR. */
export interface RunStarter {
    eventName?: string;
    actor?: string;
    triggeringActor?: string;
}
export declare function routeContextFromEvent(event: unknown, run?: RunStarter): RouteContext;
export {};
