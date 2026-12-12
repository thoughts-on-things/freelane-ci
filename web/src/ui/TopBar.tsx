import { Link } from "@tanstack/react-router";
import type { Status } from "../fleet/store";
import { Dot, Kbd } from "./atoms";
import { Icon } from "./Icon";

const status: Record<Status, { label: string; tone: "ok" | "attn" | "off" }> = {
  connecting: { label: "Connecting", tone: "off" },
  live: { label: "Live", tone: "ok" },
  offline: { label: "Reconnecting", tone: "attn" },
  "signed-out": { label: "Signed out", tone: "off" },
};

// TopBar holds the places, search, the live state and who is signed in.
export function TopBar({
  problems,
  state,
  login,
  signOutPath,
  admin,
  onSearch,
}: {
  problems: number;
  state: Status;
  login?: string;
  // Empty when a proxy signs users in and out.
  signOutPath?: string;
  // Only admins read the audit log, so only they get its tab.
  admin?: boolean;
  onSearch: () => void;
}) {
  const tabs = [
    { to: "/", label: "Now", badge: problems || undefined },
    { to: "/machines", label: "Machines" },
    ...(admin ? [{ to: "/access", label: "Access" } as const] : []),
  ] as const;
  return (
    <header className="glass sticky top-0 z-10 border-line border-b">
      <div className="shell flex h-16 items-center gap-3 sm:gap-6">
        <Link
          to="/"
          aria-label="Freelane"
          className="flex items-center gap-2.5 font-semibold text-[17px] tracking-tight"
        >
          <img width="24" height="24" src="/favicon.svg" alt="" />
          <span className="hidden sm:inline">Freelane</span>
        </Link>
        <span className="hidden h-5 w-px bg-ink/15 sm:block" />
        <nav aria-label="Main" className="flex h-full gap-3 sm:gap-6">
          {tabs.map((tab) => (
            <Link
              key={tab.to}
              to={tab.to}
              activeOptions={{ exact: tab.to === "/" }}
              className="flex items-center gap-1.5 border-transparent border-b-2 pt-0.5 font-medium text-[13px] text-dim transition-colors hover:text-ink data-[status=active]:border-ink data-[status=active]:text-ink"
            >
              {tab.label}
              {"badge" in tab && tab.badge && (
                <span className="rounded-full bg-attn px-1.5 font-semibold text-[11px] text-on-attn">
                  {tab.badge}
                </span>
              )}
            </Link>
          ))}
        </nav>
        <button
          type="button"
          onClick={onSearch}
          disabled={state === "signed-out" || state === "connecting"}
          aria-label="Search or run a command"
          className="ml-auto flex h-[34px] items-center gap-2.5 rounded-md text-[13px] text-faint transition-colors hover:border-ink/20 hover:text-ink lg:w-[204px] lg:border lg:border-ink/10 lg:px-3"
        >
          <Icon name="search" />
          <span className="hidden lg:inline">Search fleet</span>
          <span className="ml-auto hidden lg:inline">
            <Kbd>⌘K</Kbd>
          </span>
        </button>
        <span role="status" className="flex items-center gap-2 text-[12.5px] text-dim">
          <Dot tone={status[state].tone} />
          <span className="max-sm:sr-only">{status[state].label}</span>
        </span>
        {login && (
          <div className="hidden min-w-0 items-center gap-3 border-line border-l pl-5 text-[12.5px] text-dim sm:flex">
            <span className="truncate">{login}</span>
            {signOutPath && <SignOut path={signOutPath} />}
          </div>
        )}
      </div>
    </header>
  );
}

export function SignOut({ path }: { path: string }) {
  return (
    // A form, so signing out is a same-origin POST the control plane can trust.
    <form method="post" action={path} className="contents">
      <button type="submit" className="whitespace-nowrap transition-colors hover:text-ink">
        Sign out
      </button>
    </form>
  );
}
