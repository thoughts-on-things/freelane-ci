import { useEffect, useState } from "react";
import { sessionClient } from "./api";
import type { GetSessionResponse } from "./gen/freelane/v1/console_pb";

// useSession reads who is signed in once the fleet is live, so the top bar can
// name them and pages show admins their controls. The answer is kept even if
// the stream drops meanwhile: who is signed in doesn't change with it.
export function useSession(live: boolean): GetSessionResponse | undefined {
  const [session, setSession] = useState<GetSessionResponse>();
  useEffect(() => {
    if (!live || session) return;
    sessionClient.getSession({}).then(setSession, () => {
      // Only the name and admin controls are missing; the watch reports real trouble.
    });
  }, [live, session]);
  return session;
}
