import type { JobConfig, ProviderConfig, RouteContext, RunnerOption } from "./types";
type ProviderFactory = (provider: ProviderConfig, job: JobConfig) => RunnerOption | undefined;
export declare const providerFactories: Record<string, ProviderFactory>;
export declare function getRunnerOption(providerId: string, provider: ProviderConfig, job: JobConfig, context?: RouteContext): RunnerOption | undefined;
/** The platform a provider's image runs, so a workflow's runs-on label can become a job config. */
export declare function platformOfImage(provider: string, image: string): Pick<JobConfig, "os" | "arch" | "os_version"> | undefined;
export {};
