import {
  createRootRoute,
  createRoute,
  createRouter,
  lazyRouteComponent,
  Outlet,
  useNavigate,
} from "@tanstack/react-router";
import {
  type ReactNode,
  Suspense,
  startTransition,
  useCallback,
  useEffect,
  useMemo,
  useState,
} from "react";
import { signInPath } from "./api";
import { clock, jobState, jobTitle, ms, remedy, waitingJobs } from "./fleet/derive";
import { useFleet } from "./fleet/store";
import type { Problem } from "./gen/freelane/v1/fleet_pb";
import { ClockContext, LiveContext } from "./live";
import { NowPage } from "./pages/Now";
import { useSession } from "./session";
import { Button, buttonClass } from "./ui/atoms";
import type { Command } from "./ui/CommandPalette";
import { type Key, moveFocus, useKeys } from "./ui/keys";
import { Page } from "./ui/Page";
import { TopBar } from "./ui/TopBar";
import { Hardware } from "./views/Chassis";

const AddMachine = lazyRouteComponent(() => import("./views/AddMachine"), "AddMachine");
const CommandPalette = lazyRouteComponent(() => import("./ui/CommandPalette"), "CommandPalette");
const Shortcuts = lazyRouteComponent(() => import("./ui/CommandPalette"), "Shortcuts");
type Dialog = { kind: "palette" | "shortcuts" } | { kind: "add"; pool?: string };

function Clock({ skew, children }: { skew: number; children: ReactNode }) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  return <ClockContext.Provider value={now + skew}>{children}</ClockContext.Provider>;
}

function Root() {
  const { fleet, status, skew, reason } = useFleet();
  const viewer = useSession(status === "live");
  const session = fleet ? viewer : undefined;
  const admin = session?.admin ?? false;
  const canAdd = admin || (session?.addWorkstations ?? false);
  const navigate = useNavigate();
  const [dialog, setDialog] = useState<Dialog>();
  const openDialog = useCallback((next: Dialog) => {
    startTransition(() => setDialog(next));
  }, []);
  const close = () => setDialog(undefined);
  const search = () => fleet && openDialog({ kind: "palette" });
  const addMachine = useCallback(
    (pool?: string) => {
      if (canAdd) openDialog({ kind: "add", pool });
    },
    [canAdd, openDialog],
  );
  const live = useMemo(
    () => fleet && { fleet, session, skew, addMachine },
    [fleet, session, skew, addMachine],
  );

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
      run: search,
    },
    {
      keys: "?",
      label: "Show keyboard shortcuts",
      group: "Anywhere",
      run: () => openDialog({ kind: "shortcuts" }),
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
    ...(canAdd
      ? [{ keys: "a", label: "Add a machine", group: "Actions", run: () => addMachine() } as const]
      : []),
  ];
  useKeys(keys);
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
          run: () => navigate({ to: "/machines", search: { label: p.name } }),
        }),
      ),
      ...fleet.agents.map(
        (a): Command => ({
          id: `machine-${a.id}`,
          group: "Go to",
          label: a.name,
          hint: `machine · ${a.online ? "online" : "offline"}`,
          run: () => navigate({ to: "/machines", search: { machine: a.id } }),
        }),
      ),
    ];
    const actions: Command[] = canAdd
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
      <Hardware />
      <TopBar
        problems={fleet?.problems.length ?? 0}
        state={status}
        login={session?.login}
        signOutPath={session?.signOutPath}
        admin={admin}
        onSearch={search}
      />
      <LiveContext.Provider value={live}>
        <main className="shell flex flex-1 flex-col gap-6 py-7 sm:py-9">
          {status === "signed-out" ? (
            <Page
              verdict={{
                tone: "attn",
                label: "Signed out",
                title: "Sign in to see your runners",
                sub: reason ?? "",
              }}
              actions={
                <a className={buttonClass("primary")} href={signInPath}>
                  Sign in
                </a>
              }
            />
          ) : live ? (
            <Clock skew={skew}>
              <Outlet />
            </Clock>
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
        <Suspense fallback={null}>
          {dialog?.kind === "palette" && fleet && (
            <CommandPalette commands={paletteCommands()} onClose={close} />
          )}
          {dialog?.kind === "shortcuts" && <Shortcuts keys={keys} onClose={close} />}
          {dialog?.kind === "add" && canAdd && <AddMachine pool={dialog.pool} onClose={close} />}
        </Suspense>
      </LiveContext.Provider>
    </div>
  );
}

const root = createRootRoute({ component: Root });

export const router = createRouter({
  routeTree: root.addChildren([
    createRoute({ getParentRoute: () => root, path: "/", component: NowPage }),
    createRoute({
      getParentRoute: () => root,
      path: "/machines",
      component: lazyRouteComponent(() => import("./pages/Machines"), "MachinesPage"),
      validateSearch: (search): { machine?: string; label?: string } => ({
        machine: typeof search.machine === "string" ? search.machine : undefined,
        label: typeof search.label === "string" ? search.label : undefined,
      }),
    }),
    createRoute({
      getParentRoute: () => root,
      path: "/jobs/$jobId",
      component: lazyRouteComponent(() => import("./pages/Job"), "JobPage"),
    }),
    createRoute({
      getParentRoute: () => root,
      path: "/device",
      component: lazyRouteComponent(() => import("./pages/Device"), "DevicePage"),
      validateSearch: (search): { code?: string } => ({
        code: typeof search.code === "string" ? search.code : undefined,
      }),
    }),
    createRoute({
      getParentRoute: () => root,
      path: "/access",
      component: lazyRouteComponent(() => import("./pages/Access"), "AccessPage"),
    }),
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
