import { type Server } from "node:http";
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
export interface BrokerOptions {
    appId: string;
    privateKey: string;
    /** Organization login for org runners. Set this or repo. */
    org?: string;
    /** owner/name for repository runners. */
    repo?: string;
    labels: string[];
    runnerGroupId?: number;
    namePrefix?: string;
    apiUrl?: string;
    fetchImpl?: FetchLike;
    now?: () => number;
}
export interface BrokerEnv {
    options: BrokerOptions;
    token: string;
    port: number;
}
/** Hands out single-use JIT runner configs so runners never hold the App key. */
export declare class JitBroker {
    private readonly options;
    private readonly apiUrl;
    private readonly fetchImpl;
    private readonly now;
    private cached?;
    constructor(options: BrokerOptions);
    jitConfig(): Promise<{
        name: string;
        encodedJitConfig: string;
    }>;
    private scopePath;
    private installationToken;
    private request;
}
export declare function appJwt(appId: string, privateKey: string, nowMs: number): string;
export declare function customLabels(labels: string[]): string[];
/** POST /jitconfig with the bearer token returns {name, encoded_jit_config}. GET /healthz returns ok. */
export declare function startBroker(broker: JitBroker, token: string, port: number, log?: (line: string) => void): Server;
/** Reads broker settings from FREELANE_* environment variables. */
export declare function brokerEnv(env?: NodeJS.ProcessEnv): BrokerEnv;
export {};
