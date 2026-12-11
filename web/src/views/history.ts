import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { ConnectError } from "@connectrpc/connect";
import { useEffect, useState } from "react";
import { fleetClient } from "../api";
import type { Job } from "../gen/freelane/v1/fleet_pb";

// The most jobs a history read pages through, so a busy day can't stall the browser.
const maxJobs = 5000;
const refresh = 60_000;

export interface History {
  jobs?: Job[];
  error?: string;
}

// useHistory reads every job active in the last span milliseconds, and again every minute.
export function useHistory(span: number): History {
  const [history, setHistory] = useState<History>({});
  useEffect(() => {
    let current = true;
    async function read() {
      const jobs: Job[] = [];
      let pageToken = "";
      const activeSince = timestampFromMs(Date.now() - span);
      do {
        const page = await fleetClient.listJobs({ activeSince, pageToken });
        jobs.push(...page.jobs);
        pageToken = page.nextPageToken;
      } while (pageToken && jobs.length < maxJobs);
      return jobs;
    }
    const load = () =>
      read().then(
        (jobs) => current && setHistory({ jobs }),
        (e) => current && setHistory((h) => ({ ...h, error: ConnectError.from(e).rawMessage })),
      );
    void load();
    const timer = setInterval(load, refresh);
    return () => {
      current = false;
      clearInterval(timer);
    };
  }, [span]);
  return history;
}
