import { Link } from "@tanstack/react-router";
import type { Status } from "../fleet/store";

const status: Record<Status, { label: string; dot: string }> = {
  connecting: { label: "connecting", dot: "bg-dim" },
  live: { label: "live", dot: "bg-run" },
  offline: { label: "reconnecting", dot: "bg-attn text-attn animate-pulse" },
  "signed-out": { label: "signed out", dot: "bg-dim" },
};

// TopBar holds the numbered places; the number is the key.
export function TopBar({
  problems,
  state,
  login,
  signOutPath,
  admin,
}: {
  problems: number;
  state: Status;
  login?: string;
  // Empty when a proxy signs users in and out.
  signOutPath?: string;
  // Only admins read the audit log, so only they get its tab.
  admin?: boolean;
}) {
  const tabs = [
    { to: "/", n: "1", label: "now", badge: problems || undefined },
    { to: "/machines", n: "2", label: "machines" },
    ...(admin ? [{ to: "/access", n: "3", label: "access" } as const] : []),
  ] as const;
  return (
    <header className="glass sticky top-0 z-10 border-ink/8 border-b">
      <nav
        aria-label="Main"
        className="mx-auto flex h-12 max-w-[1080px] items-stretch gap-1 px-4 sm:px-6"
      >
        <span className="mr-3 flex items-center font-semibold sm:mr-5">freelane</span>
        {tabs.map((tab) => (
          <Link
            key={tab.to}
            to={tab.to}
            activeOptions={{ exact: true }}
            className="relative flex items-center gap-2 px-2 text-dim transition-colors duration-150 after:absolute after:inset-x-2 after:-bottom-px after:h-px after:bg-ink after:opacity-0 after:transition-opacity hover:text-ink data-[status=active]:text-ink data-[status=active]:after:opacity-100 sm:px-3 sm:after:inset-x-3"
          >
            <span className="text-[11px] text-ink/45">{tab.n}</span>
            {tab.label}
            {"badge" in tab && tab.badge && (
              <span className="text-[11px] text-attn">{tab.badge}</span>
            )}
          </Link>
        ))}
        <span className="flex-1" />
        <span role="status" className="flex items-center gap-2 text-[12px] text-dim">
          <span className={`size-1.5 rounded-full ${status[state].dot}`} />
          {status[state].label}
        </span>
        {login && (
          <span className="ml-4 hidden items-center gap-3 text-[12px] text-dim sm:flex">
            {login}
            {signOutPath && (
              // A form, so signing out is a same-origin POST the control plane can trust.
              <form method="post" action={signOutPath} className="contents">
                <button type="submit" className="transition-colors hover:text-ink">
                  sign out
                </button>
              </form>
            )}
          </span>
        )}
      </nav>
    </header>
  );
}
