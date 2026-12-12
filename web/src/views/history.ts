import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { ConnectError } from "@connectrpc/connect";
import { useEffect, useEffectEvent, useMemo, useState } from "react";
import { fleetClient } from "../api";
import { mergeJobs } from "../fleet/derive";
import type { Job } from "../gen/freelane/v1/fleet_pb";
import { useLive } from "../live";

const maxJobs = 5000;
const refresh = 60_000;

// Sample the charts on fleet snapshots and history reads. A ticking job timer
// shouldn't sort and lay out thousands of historical jobs every second.
export function useHistory(span: number) {
  const { fleet, skew } = useLive();
  const [history, setHistory] = useState<Job[]>();
  const [error, setError] = useState("");
  const serverTime = useEffectEvent(() => Date.now() + skew);
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    let timer: ReturnType<typeof setTimeout>;
    async function load() {
      const jobs: Job[] = [];
      let pageToken = "";
      const activeSince = timestampFromMs(serverTime() - span);
      try {
        do {
          const page = await fleetClient.listJobs({ activeSince, pageToken }, { signal });
          jobs.push(...page.jobs);
          pageToken = page.nextPageToken;
        } while (pageToken && jobs.length < maxJobs);
        if (signal.aborted) return;
        setHistory(jobs.slice(0, maxJobs));
        setError("");
      } catch (e) {
        if (signal.aborted) return;
        setError(ConnectError.from(e).rawMessage);
      }
      timer = setTimeout(load, refresh);
    }
    setHistory(undefined);
    setError("");
    void load();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [span]);
  const jobs = useMemo(() => mergeJobs(history ?? [], fleet.jobs), [history, fleet.jobs]);
  return { jobs, error, loaded: history !== undefined, now: Date.now() + skew };
}
