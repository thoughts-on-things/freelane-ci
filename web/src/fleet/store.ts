// A live view of the fleet: one Watch stream shared by every component, with
// reconnects, exposed for useSyncExternalStore.
import { type Client, Code, ConnectError } from "@connectrpc/connect";
import { useSyncExternalStore } from "react";
import { fleetClient } from "../api";
import type { Fleet, FleetService } from "../gen/freelane/v1/fleet_pb";
import { ms } from "./derive";

// signed-out ends the watch: only signing in again helps.
export type Status = "connecting" | "live" | "offline" | "signed-out";

export interface FleetState {
  fleet?: Fleet;
  status: Status;
  // The control plane's clock minus ours, in milliseconds.
  skew: number;
  // Why the control plane refused the viewer, once signed out.
  reason?: string;
}

interface Options {
  now: () => number;
  sleep: (delay: number, signal: AbortSignal) => Promise<void>;
}

const maxBackoff = 15_000;

export function createFleetStore(client: Client<typeof FleetService>, { now, sleep }: Options) {
  let state: FleetState = { status: "connecting", skew: 0 };
  const listeners = new Set<() => void>();
  let abort: AbortController | undefined;

  const set = (next: Partial<FleetState>) => {
    state = { ...state, ...next };
    for (const listener of listeners) listener();
  };

  async function watch(signal: AbortSignal) {
    let failures = 0;
    while (!signal.aborted) {
      try {
        for await (const { fleet } of client.watch({}, { signal })) {
          failures = 0;
          set({ fleet, status: "live", skew: (ms(fleet?.now) ?? now()) - now() });
        }
      } catch (error) {
        const refused = ConnectError.from(error);
        if (refused.code === Code.Unauthenticated) {
          set({ fleet: undefined, status: "signed-out", reason: refused.rawMessage });
          return;
        }
        // Every other failure looks the same to a viewer: the control plane is unreachable for now.
      }
      if (signal.aborted) return;
      set({ status: "offline" });
      await sleep(Math.min(1000 * 2 ** failures++, maxBackoff), signal);
    }
  }

  return {
    getSnapshot: () => state,
    subscribe(listener: () => void) {
      listeners.add(listener);
      if (!abort) {
        abort = new AbortController();
        void watch(abort.signal);
      }
      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          abort?.abort();
          abort = undefined;
        }
      };
    },
  };
}

const sleep = (delay: number, signal: AbortSignal) =>
  new Promise<void>((resolve) => {
    const timer = setTimeout(resolve, delay);
    signal.addEventListener("abort", () => {
      clearTimeout(timer);
      resolve();
    });
  });

const store = createFleetStore(fleetClient, { now: Date.now, sleep });

export function useFleet(): FleetState {
  return useSyncExternalStore(store.subscribe, store.getSnapshot);
}
