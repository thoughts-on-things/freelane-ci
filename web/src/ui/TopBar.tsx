import { Link } from "@tanstack/react-router";
import type { Status } from "../fleet/store";

const status: Record<Status, { label: string; dot: string }> = {
  connecting: { label: "connecting", dot: "bg-dim" },
  live: { label: "live", dot: "bg-run" },
  offline: { label: "reconnecting", dot: "bg-attn text-attn animate-pulse" },
};

// TopBar holds the numbered places; the number is the key.
export function TopBar({
  scope,
  problems,
  state,
}: {
  scope?: string;
  problems: number;
  state: Status;
}) {
  const tabs = [
    { to: "/", n: "1", label: "now", badge: problems || undefined },
    { to: "/machines", n: "2", label: "machines" },
  ] as const;
  return (
    <nav
      aria-label="Main"
      className="glass relative flex h-[52px] items-center gap-1 rounded-[14px] pr-3.5 pl-4"
    >
      <span className="mr-2 font-semibold sm:mr-3.5">
        freelane{scope && <span className="hidden text-ink/45 sm:inline">@{scope}</span>}
      </span>
      {tabs.map((tab) => (
        <Link
          key={tab.to}
          to={tab.to}
          activeOptions={{ exact: true }}
          className="inline-flex h-8 items-center gap-2 rounded-[9px] px-2 sm:px-3 text-dim transition-colors duration-200 hover:text-ink data-[status=active]:bg-ink/9 data-[status=active]:text-ink data-[status=active]:shadow-[inset_0_1px_0_rgb(255_255_255/0.12)]"
        >
          <span className="text-[11px] text-ink/45">{tab.n}</span>
          {tab.label}
          {"badge" in tab && tab.badge && (
            <span className="text-[11px] text-attn">{tab.badge}</span>
          )}
        </Link>
      ))}
      <span className="flex-1" />
      <span role="status" className="inline-flex items-center gap-2 text-[12px] text-dim">
        <span className={`size-1.5 rounded-full ${status[state].dot}`} />
        {status[state].label}
      </span>
    </nav>
  );
}
