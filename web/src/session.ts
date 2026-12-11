import { useEffect, useState } from "react";
import { sessionClient } from "./api";
import type { GetSessionResponse } from "./gen/freelane/v1/console_pb";

// useSession reads who is signed in once the fleet is live, so the top bar can
// name them and offer sign-out.
export function useSession(live: boolean): GetSessionResponse | undefined {
  const [session, setSession] = useState<GetSessionResponse>();
  useEffect(() => {
    if (!live || session) return;
    let current = true;
    sessionClient.getSession({}).then(
      (resp) => current && setSession(resp),
      () => {
        // Only the name in the top bar is missing; the watch reports real trouble.
      },
    );
    return () => {
      current = false;
    };
  }, [live, session]);
  return session;
}
