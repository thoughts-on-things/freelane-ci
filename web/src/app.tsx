import {
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  useNavigate,
} from "@tanstack/react-router";
import { useEffect, useMemo, useState } from "react";
import { signInPath } from "./api";
import { jobState, ms } from "./fleet/derive";
import { useFleet } from "./fleet/store";
import { LiveContext } from "./live";
import { AccessPage } from "./pages/Access";
import { JobPage } from "./pages/Job";
import { MachinesPage } from "./pages/Machines";
import { NowPage } from "./pages/Now";
import { clock } from "./pages/rows";
import { useSession } from "./session";
import { buttonClass } from "./ui/atoms";
import { type Command, CommandPalette } from "./ui/CommandPalette";
import { moveFocus, useKeys } from "./ui/keys";
import { Page } from "./ui/Page";
import { TopBar } from "./ui/TopBar";

function useTick(): number {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  return now;
}

function Root() {
  const { fleet, status, skew, reason } = useFleet();
  const session = useSession(status === "live");
  const now = useTick() + skew;
  const navigate = useNavigate();
  const [palette, setPalette] = useState(false);

  useKeys([
    { keys: ["1"], label: "now", run: () => navigate({ to: "/" }) },
    { keys: ["2"], label: "machines", run: () => navigate({ to: "/machines" }) },
    { keys: ["3"], label: "access", run: () => navigate({ to: "/access" }) },
    { keys: ["mod+k"], label: "command", run: () => setPalette(true) },
    { keys: ["j"], label: "next", run: () => moveFocus(1) },
    { keys: ["k"], label: "previous", run: () => moveFocus(-1) },
  ]);

  const commands = useMemo<Command[]>(
    () => [
      { id: "now", label: "go to now", hint: "1", run: () => navigate({ to: "/" }) },
      {
        id: "machines",
        label: "go to machines",
        hint: "2",
        run: () => navigate({ to: "/machines" }),
      },
      ...(session?.admin
        ? [
            {
              id: "enroll",
              label: "enroll an agent",
              hint: "machines · e",
              run: () => navigate({ to: "/machines" }),
            },
            {
              id: "access",
              label: "go to access",
              hint: "3",
              run: () => navigate({ to: "/access" }),
            },
          ]
        : []),
      ...(fleet?.jobs ?? []).map((job) => ({
        id: `job-${job.id}`,
        label: `${job.repository} · ${job.name}`,
        hint: `${jobState(job)} · ${clock(ms(job.finishedAt ?? job.startedAt ?? job.assignedAt ?? job.queuedAt))}`,
        run: () => navigate({ to: "/jobs/$jobId", params: { jobId: String(job.id) } }),
      })),
    ],
    [fleet, navigate, session?.admin],
  );

  return (
    <div className="min-h-dvh">
      <TopBar
        problems={fleet?.problems.length ?? 0}
        state={status}
        login={session?.login}
        signOutPath={session?.signOutPath}
        admin={session?.admin}
      />
      <main className="mx-auto flex max-w-[1080px] flex-col gap-8 px-4 pt-9 pb-24 sm:px-6">
        {status === "signed-out" ? (
          <Page
            mode="sign in"
            verdict={{
              tone: "attn",
              title: "sign in",
              tail: " to see the fleet.",
              sub: reason ?? "",
            }}
            actions={
              <a className={buttonClass(true)} href={signInPath}>
                sign in
              </a>
            }
          />
        ) : fleet ? (
          <LiveContext.Provider
            value={{ fleet, now, session, openPalette: () => setPalette(true) }}
          >
            <Outlet />
          </LiveContext.Provider>
        ) : (
          <Page
            mode="freelane"
            verdict={
              status === "offline"
                ? {
                    tone: "attn",
                    title: "can't reach the control plane",
                    tail: ".",
                    sub: "retrying. check that freelane-server is running.",
                  }
                : { tone: "run", title: "connecting", tail: "…", sub: "" }
            }
          />
        )}
      </main>
      <CommandPalette open={palette} onOpenChange={setPalette} commands={commands} />
    </div>
  );
}

const root = createRootRoute({ component: Root });

export const router = createRouter({
  routeTree: root.addChildren([
    createRoute({ getParentRoute: () => root, path: "/", component: NowPage }),
    createRoute({ getParentRoute: () => root, path: "/machines", component: MachinesPage }),
    createRoute({ getParentRoute: () => root, path: "/jobs/$jobId", component: JobPage }),
    createRoute({ getParentRoute: () => root, path: "/access", component: AccessPage }),
  ]),
  defaultNotFoundComponent: () => (
    <Page
      mode="404"
      verdict={{ tone: "ok", title: "nothing here", tail: ".", sub: "press 1 for now." }}
    />
  ),
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}
