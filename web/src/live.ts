import { createContext, useContext } from "react";
import { duration } from "./fleet/derive";
import type { GetSessionResponse } from "./gen/freelane/v1/console_pb";
import type { Fleet } from "./gen/freelane/v1/fleet_pb";

export interface Live {
  fleet: Fleet;
  // Who is signed in, once known. Only admins see controls that change things.
  session?: GetSessionResponse;
  skew: number;
  // Opens the add-machine sheet for admins, with a label picked.
  addMachine: (pool?: string) => void;
}

export const LiveContext = createContext<Live | undefined>(undefined);

// useLive is for pages, which only render once the first fleet has arrived.
export function useLive(): Live {
  const live = useContext(LiveContext);
  if (!live) throw new Error("useLive outside a loaded app");
  return live;
}

// Only components that display elapsed time subscribe to the one-second tick.
export const ClockContext = createContext(0);
export const useNow = () => useContext(ClockContext);

export function Elapsed({ since }: { since?: number }) {
  const now = useNow();
  return since === undefined ? "—" : duration(now - since);
}
