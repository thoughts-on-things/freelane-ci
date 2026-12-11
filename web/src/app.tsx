import {
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  useNavigate,
} from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { signInPath } from "./api";
import { clock, jobState, jobTitle, ms, remedy, waitingJobs } from "./fleet/derive";
import { useFleet } from "./fleet/store";
import type { Problem } from "./gen/freelane/v1/fleet_pb";
import { LiveContext } from "./live";
import { AccessPage } from "./pages/Access";
import { JobPage } from "./pages/Job";
import { MachinesPage } from "./pages/Machines";
import { NowPage } from "./pages/Now";
import { useSession } from "./session";
import { Button } from "./ui/atoms";
import { type Command, CommandPalette, Shortcuts } from "./ui/CommandPalette";
import { type Key, moveFocus, useKeys } from "./ui/keys";
import { Page } from "./ui/Page";
import { TopBar } from "./ui/TopBar";
import { AddMachine } from "./views/AddMachine";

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
  const admin = session?.admin ?? false;
  const now = useTick() + skew;
  const navigate = useNavigate();
  const [palette, setPalette] = useState(false);
  const [shortcuts, setShortcuts] = useState(false);
  // Each opening mounts the sheet afresh; pool is the label it starts with.
  const [adding, setAdding] = useState<{ n: number; pool?: string }>();
  const addMachine = (pool?: string) => {
    if (admin) setAdding((a) => ({ n: (a?.n ?? 0) + 1, pool }));
  };

  const top = fleet?.problems[0];
  const fix = (problem: Problem) => {
    if (!fleet) return;
    const r = remedy(problem, fleet);
    if (r.kind === "add-machine") addMachine(r.pool);
    else if (r.kind === "open-job")
      navigate({ to: "/jobs/$jobId", params: { jobId: String(r.jobId) } });
    else if (r.kind === "docs") window.open(r.href, "_blank", "noreferrer");
    else navigate({ to: "/machines" });
  };

  const keys: Key[] = [
    {
      keys: "mod+k",
      label: "Search or run a command",
      group: "Anywhere",
      run: () => setPalette(true),
    },
    {
      keys: "?",
      label: "Show keyboard shortcuts",
      group: "Anywhere",
      run: () => setShortcuts(true),
    },
    { keys: "g n", label: "Go to Now", group: "Anywhere", run: () => navigate({ to: "/" }) },
    {
      keys: "g m",
      label: "Go to Machines",
      group: "Anywhere",
      run: () => navigate({ to: "/machines" }),
    },
    ...(admin
      ? [
          {
            keys: "g a",
            label: "Go to Access",
            group: "Anywhere",
            run: () => navigate({ to: "/access" }),
          } as const,
        ]
      : []),
    { keys: "j", label: "Next row", group: "Lists", run: () => moveFocus(1) },
    { keys: "k", label: "Previous row", group: "Lists", run: () => moveFocus(-1) },
    ...(top
      ? [
          {
            keys: "f",
            label: "Fix the top problem",
            group: "Actions",
            run: () => fix(top),
          } as const,
        ]
      : []),
    ...(admin
      ? [{ keys: "a", label: "Add a machine", group: "Actions", run: () => addMachine() } as const]
      : []),
  ];
  useKeys(keys);
  const commands = fleet ? paletteCommands() : [];
  function paletteCommands(): Command[] {
    if (!fleet) return [];
    const fixes: Command[] = fleet.problems.map((p, i) => {
      const r = remedy(p, fleet);
      return {
        id: `fix-${i}`,
        group: "Fix",
        label: r.label,
        hint: p.title,
        keys: i === 0 ? "f" : undefined,
        run: () => fix(p),
      };
    });
    const places: Command[] = [
      { id: "now", group: "Go to", label: "Now", keys: "g n", run: () => navigate({ to: "/" }) },
      {
        id: "machines",
        group: "Go to",
        label: "Machines",
        keys: "g m",
        run: () => navigate({ to: "/machines" }),
      },
      ...(admin
        ? [
            {
              id: "access",
              group: "Go to",
              label: "Access",
              keys: "g a",
              run: () => navigate({ to: "/access" }),
            } as const,
          ]
        : []),
      ...fleet.pools.map(
        (p): Command => ({
          id: `label-${p.name}`,
          group: "Go to",
          label: p.name,
          hint: `label · ${waitingJobs(fleet, p.name).length} waiting`,
          run: () => navigate({ to: "/machines" }),
        }),
      ),
      ...fleet.agents.map(
        (a): Command => ({
          id: `machine-${a.id}`,
          group: "Go to",
          label: a.name,
          hint: `machine · ${a.online ? "online" : "offline"}`,
          run: () => navigate({ to: "/machines" }),
        }),
      ),
    ];
    const actions: Command[] = admin
      ? [
          {
            id: "add",
            group: "Actions",
            label: "Add a machine",
            keys: "a",
            run: () => addMachine(),
          },
        ]
      : [];
    const jobs = fleet.jobs.map(
      (job): Command => ({
        id: `job-${job.id}`,
        group: "Jobs",
        label: jobTitle(job),
        hint: `${jobState(job)} · ${clock(ms(job.finishedAt ?? job.startedAt ?? job.assignedAt ?? job.queuedAt))}`,
        run: () => navigate({ to: "/jobs/$jobId", params: { jobId: String(job.id) } }),
      }),
    );
    return [...fixes, ...actions, ...places, ...jobs];
  }

  return (
    <div className="flex min-h-dvh flex-col">
      <TopBar
        problems={fleet?.problems.length ?? 0}
        state={status}
        login={session?.login}
        signOutPath={session?.signOutPath}
        admin={admin}
        onSearch={() => setPalette(true)}
      />
      <main className="mx-auto flex w-full max-w-[1200px] flex-1 flex-col gap-8 px-4 pt-10 pb-10 sm:px-8">
        {status === "signed-out" ? (
          <Page
            verdict={{
              tone: "attn",
              label: "Signed out",
              title: "Sign in to see your runners",
              sub: reason ?? "",
            }}
            actions={
              <a
                className="inline-flex h-9 items-center rounded-[9px] bg-attn px-3.5 font-medium text-[13.5px] text-on-attn"
                href={signInPath}
              >
                Sign in
              </a>
            }
          />
        ) : fleet ? (
          <LiveContext.Provider
            value={{ fleet, now, session, openPalette: () => setPalette(true), addMachine }}
          >
            <Outlet />
            {adding && (
              <AddMachine
                key={adding.n}
                pool={adding.pool}
                open
                onOpenChange={(open) => !open && setAdding(undefined)}
              />
            )}
          </LiveContext.Provider>
        ) : (
          <Page
            verdict={
              status === "offline"
                ? {
                    tone: "attn",
                    label: "Offline",
                    title: "Can't reach the control plane",
                    sub: "Retrying. Check that freelane-server is running.",
                  }
                : { tone: "run", label: "Connecting", title: "Connecting…", sub: "" }
            }
          />
        )}
      </main>
      <CommandPalette open={palette} onOpenChange={setPalette} commands={commands} />
      <Shortcuts open={shortcuts} onOpenChange={setShortcuts} keys={keys} />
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
      verdict={{ tone: "ok", label: "Not found", title: "Nothing here", sub: "" }}
      actions={<Button to="/">Go to Now</Button>}
    />
  ),
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}
