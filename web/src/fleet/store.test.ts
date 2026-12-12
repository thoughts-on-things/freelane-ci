import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import {
  type Client,
  Code,
  ConnectError,
  createClient,
  createRouterTransport,
} from "@connectrpc/connect";
import { describe, expect, it, vi } from "vitest";
import {
  FleetSchema,
  FleetService,
  PoolSchema,
  WatchResponseSchema,
} from "../gen/freelane/v1/fleet_pb";
import { createFleetStore, type FleetState } from "./store";

function watching(stream: (signal: AbortSignal) => AsyncIterable<number>) {
  const transport = createRouterTransport(({ service }) => {
    service(FleetService, {
      async *watch(_req, ctx) {
        for await (const waiting of stream(ctx.signal)) {
          yield create(WatchResponseSchema, {
            fleet: create(FleetSchema, {
              pools: [create(PoolSchema, { waiting })],
              now: timestampFromMs(10_000),
            }),
          });
        }
      },
    });
  });
  return createClient(FleetService, transport);
}

function next(store: ReturnType<typeof createFleetStore>, test: (s: FleetState) => boolean) {
  return new Promise<FleetState>((resolve) => {
    const stop = store.subscribe(() => {
      const s = store.getSnapshot();
      if (test(s)) {
        stop();
        resolve(s);
      }
    });
  });
}

describe("createFleetStore", () => {
  it("goes live with each fleet the control plane sends and measures clock skew", async () => {
    const client = watching(async function* () {
      yield 1;
      yield 2;
      await new Promise(() => {});
    });
    const store = createFleetStore(client, {
      now: () => 4_000,
      sleep: () => new Promise(() => {}),
    });
    const state = await next(store, (s) => s.fleet?.pools[0]?.waiting === 2);
    expect(state.status).toBe("live");
    expect(state.skew).toBe(6_000);
  });

  it("keeps the last fleet while it reconnects", async () => {
    let calls = 0;
    const client = watching(async function* () {
      calls++;
      yield calls;
      if (calls === 1) throw new Error("control plane restarted");
      await new Promise(() => {});
    });
    const sleeps: number[] = [];
    const store = createFleetStore(client, {
      now: () => 0,
      sleep: async (delay) => {
        sleeps.push(delay);
      },
    });
    const offline = next(store, (s) => s.status === "offline");
    const back = next(store, (s) => s.fleet?.pools[0]?.waiting === 2);
    expect((await offline).fleet?.pools[0]?.waiting).toBe(1);
    expect((await back).status).toBe("live");
    expect(sleeps).toEqual([1000]);
  });

  it("stops at a refused sign-in and says why", async () => {
    const client = watching(async function* () {
      yield* [];
      throw new ConnectError("sign in first", Code.Unauthenticated);
    });
    const sleeps: number[] = [];
    const store = createFleetStore(client, {
      now: () => 0,
      sleep: async (delay) => {
        sleeps.push(delay);
      },
    });
    const state = await next(store, (s) => s.status === "signed-out");
    expect(state.reason).toBe("sign in first");
    expect(sleeps).toEqual([]);
  });

  it("clears the last fleet when a session expires", async () => {
    const client = watching(async function* () {
      yield 1;
      throw new ConnectError("expired", Code.Unauthenticated);
    });
    const store = createFleetStore(client, { now: Date.now, sleep: async () => {} });
    const state = await next(store, (s) => s.status === "signed-out");
    expect(state.fleet).toBeUndefined();
  });

  it("stops watching when the last subscriber leaves", async () => {
    let signal: AbortSignal | undefined;
    const client = {
      async *watch(_req: unknown, options?: { signal?: AbortSignal }) {
        signal = options?.signal;
        yield create(WatchResponseSchema, {});
        await new Promise(() => {});
      },
    } as unknown as Client<typeof FleetService>;
    const store = createFleetStore(client, { now: () => 0, sleep: () => new Promise(() => {}) });
    const stop = store.subscribe(() => {});
    await vi.waitFor(() => expect(signal).toBeDefined());
    stop();
    expect(signal?.aborted).toBe(true);
  });
});
