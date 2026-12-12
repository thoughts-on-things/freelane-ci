import { Link } from "@tanstack/react-router";
import { jobTitle, ms, type Slot } from "../fleet/derive";
import { Elapsed } from "../live";

const slotLabel = {
  free: "Free slot",
  ready: "Ready",
  starting: "Starting a container",
  removing: "Removing container",
  busy: "Busy",
};

export function SlotList({
  slots,
  detail,
  highlight,
}: {
  slots: Slot[];
  detail?: boolean;
  highlight?: (index?: number) => void;
}) {
  return (
    <ol className="max-h-[255px] overflow-y-auto">
      {slots.map(({ kind, runner, job }, i) => (
        <li
          // biome-ignore lint/suspicious/noArrayIndexKey: Slot positions stay fixed.
          key={i}
          className="flex items-center gap-3 border-line border-t text-[13px] first:border-0"
          onMouseEnter={() => highlight?.(i)}
          onMouseLeave={() => highlight?.()}
          onFocus={() => highlight?.(i)}
          onBlur={() => highlight?.()}
        >
          <span className="num text-[11px] text-faint">{String(i + 1).padStart(2, "0")}</span>
          {job ? (
            <Link
              data-row
              to="/jobs/$jobId"
              params={{ jobId: String(job.id) }}
              aria-label={`${jobTitle(job)}, running on ${job.pool}`}
              className="group flex min-w-0 flex-1 items-center gap-2 py-2.5 focus-visible:-outline-offset-2"
            >
              <span className="flex min-w-0 flex-1 flex-col">
                <span className="truncate font-medium group-hover:text-run">{job.name}</span>
                <span className="truncate text-[12px] text-faint">
                  {job.repository}
                  {detail && runner ? ` · ${runner.name}` : ` · ${job.pool}`}
                </span>
              </span>
              <span className="num text-[12px] text-dim">
                <Elapsed since={ms(job.startedAt) ?? ms(runner?.since)} />
              </span>
            </Link>
          ) : (
            <span className="flex min-h-12 min-w-0 flex-1 items-center gap-2 text-faint">
              {slotLabel[kind]}
              {runner && <span className="num ml-auto truncate text-[11px]">{runner.name}</span>}
            </span>
          )}
        </li>
      ))}
    </ol>
  );
}
