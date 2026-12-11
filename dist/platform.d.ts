import type { RunnerArch, RunnerOs } from "./types";
/** Architecture for a job or pool: macOS defaults to Apple silicon, every other OS to x64. */
export declare function archFor(os: RunnerOs | undefined, arch: RunnerArch | undefined): RunnerArch;
