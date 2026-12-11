import { Link } from "@tanstack/react-router";
import type { Status } from "../fleet/store";
import { Dot, Kbd } from "./atoms";

const status: Record<Status, { label: string; tone: "ok" | "attn" | "off" }> = {
  connecting: { label: "Connecting", tone: "off" },
  live: { label: "Live", tone: "ok" },
  offline: { label: "Reconnecting", tone: "attn" },
  "signed-out": { label: "Signed out", tone: "off" },
};

function Logo() {
  return (
    <svg width="22" height="22" viewBox="0 0 22 22" fill="none" aria-hidden="true">
      <rect x="1" y="4" width="20" height="5" rx="2.5" stroke="currentColor" strokeWidth="1.5" />
      <rect x="1" y="13" width="20" height="5" rx="2.5" stroke="currentColor" strokeWidth="1.5" />
      <circle cx="15" cy="6.5" r="1.4" className="fill-run" />
      <circle cx="7" cy="15.5" r="1.4" className="fill-attn" />
    </svg>
  );
}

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
      <div className="mx-auto flex h-[60px] max-w-[1200px] items-center gap-3 px-4 sm:gap-5 sm:px-8">
        <Link to="/" className="flex items-center gap-2.5 font-semibold text-[15px]">
          <Logo />
          <span className="hidden sm:inline">Freelane</span>
        </Link>
        <nav aria-label="Main" className="flex gap-0.5">
          {tabs.map((tab) => (
            <Link
              key={tab.to}
              to={tab.to}
              activeOptions={{ exact: tab.to === "/" }}
              className="flex items-center gap-1.5 rounded-[8px] px-3 py-1.5 text-dim transition-colors hover:text-ink data-[status=active]:bg-ink/7 data-[status=active]:text-ink"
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
        <span className="flex-1" />
        <button
          type="button"
          onClick={onSearch}
          className="hidden h-[34px] w-[280px] items-center gap-2.5 rounded-[9px] border border-ink/10 bg-ink/3 px-3 text-[13px] text-faint transition-colors hover:border-ink/20 md:flex"
        >
          Search or run a command
          <span className="ml-auto">
            <Kbd>⌘K</Kbd>
          </span>
        </button>
        <span role="status" className="flex items-center gap-2 text-[12.5px] text-dim">
          <Dot tone={status[state].tone} quiet />
          {status[state].label}
        </span>
        {login && (
          <span className="hidden items-center gap-3 text-[12.5px] text-dim sm:flex">
            {login}
            {signOutPath && (
              // A form, so signing out is a same-origin POST the control plane can trust.
              <form method="post" action={signOutPath} className="contents">
                <button type="submit" className="transition-colors hover:text-ink">
                  Sign out
                </button>
              </form>
            )}
          </span>
        )}
      </div>
    </header>
  );
}
