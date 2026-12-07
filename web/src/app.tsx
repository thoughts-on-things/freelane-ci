import {
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  useNavigate,
} from "@tanstack/react-router";
import { useEffect, useMemo, useState } from "react";
import { jobState, ms } from "./fleet/derive";
import { useFleet } from "./fleet/store";
import { LiveContext } from "./live";
import { JobPage } from "./pages/Job";
import { MachinesPage } from "./pages/Machines";
import { NowPage } from "./pages/Now";
import { clock } from "./pages/rows";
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
  const { fleet, status, skew } = useFleet();
  const now = useTick() + skew;
  const navigate = useNavigate();
  const [palette, setPalette] = useState(false);

  useKeys([
    { keys: ["1"], label: "now", run: () => navigate({ to: "/" }) },
    { keys: ["2"], label: "machines", run: () => navigate({ to: "/machines" }) },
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
      ...(fleet?.jobs ?? []).map((job) => ({
        id: `job-${job.id}`,
        label: `${job.repository} · ${job.name}`,
        hint: `${jobState(job)} · ${clock(ms(job.finishedAt ?? job.startedAt ?? job.assignedAt ?? job.queuedAt))}`,
        run: () => navigate({ to: "/jobs/$jobId", params: { jobId: String(job.id) } }),
      })),
    ],
    [fleet, navigate],
  );

  return (
    <div className="relative min-h-dvh overflow-hidden">
      <div aria-hidden className="pointer-events-none fixed inset-0">
        <span className="absolute -top-[260px] -left-[160px] size-[620px] animate-drift rounded-full bg-[#2e4bff] opacity-50 blur-[90px]" />
        <span className="absolute -right-[140px] -bottom-[220px] size-[520px] animate-drift rounded-full bg-[#00b3a1] opacity-50 blur-[90px] [animation-delay:-9s]" />
      </div>
      <main className="relative mx-auto flex max-w-[1080px] flex-col gap-[30px] px-4 pt-5 pb-7 sm:px-6">
        <TopBar scope={fleet?.pool?.scope} problems={fleet?.problems.length ?? 0} state={status} />
        {fleet ? (
          <LiveContext.Provider value={{ fleet, now, openPalette: () => setPalette(true) }}>
            <Outlet />
          </LiveContext.Provider>
        ) : (
          <Page
            verdict={
              status === "offline"
                ? {
                    tone: "attn",
                    title: "can't reach freelaned",
                    tail: ".",
                    sub: "retrying. check that the daemon is running.",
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
  ]),
  defaultNotFoundComponent: () => (
    <Page verdict={{ tone: "ok", title: "nothing here", tail: ".", sub: "press 1 for now." }} />
  ),
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}
