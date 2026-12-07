import type { FreelaneConfig, JobConfig, ProviderConfig, RouteContext, RunnerOption } from "./types";
type FetchLike = (url: string, init?: {
    headers?: Record<string, string>;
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
/** Take one slot after a job is planned onto the pool. */
export declare function consumeSelfHostedSlot(provider: ProviderConfig): void;
export interface CapacityOptions {
    repo: string;
    /** Token that can read Actions jobs in the repository (github.token works). */
    token?: string;
    /** Token that can list self-hosted runners (GitHub App or PAT). Enables live runner state. */
    runnersToken?: string;
    apiUrl?: string;
    fetchImpl?: FetchLike;
}
/**
 * Sets free_slots on each self-hosted provider.
 * With runnersToken: idle online runners carrying the labels, minus this repository's queued jobs for them.
 * Autoscaled pools start runners on demand, so they get max_concurrency minus busy runners instead of idle ones.
 * Without: max_concurrency minus this repository's queued and running jobs for the labels.
 */
export declare function applySelfHostedCapacity(config: FreelaneConfig, options: CapacityOptions): Promise<FreelaneConfig>;
/** Marks every self-hosted provider that needs live runner state as full. */
export declare function withoutRunnerState(config: FreelaneConfig): FreelaneConfig;
/** Reads repository visibility and fork status from the workflow event payload. */
export declare function routeContextFromEvent(event: unknown): RouteContext;
export {};
