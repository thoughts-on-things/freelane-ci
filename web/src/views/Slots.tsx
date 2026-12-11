import { Link } from "@tanstack/react-router";
import { duration, jobTitle, ms, type Slot } from "../fleet/derive";

// SlotCell is one slot of a machine: the job in it, a container getting ready, or room.
export function SlotCell({
  slot,
  now,
  pool,
  detail,
}: {
  slot: Slot;
  now: number;
  // The label the cell is shown under; a slot busy with another label says which.
  pool?: string;
  // Adds the container's name, for the machines page.
  detail?: boolean;
}) {
  const other = pool && slot.runner && slot.runner.pool !== pool ? slot.runner.pool : "";
  const since = duration(now - (ms(slot.runner?.since) ?? now));
  const base = "flex min-h-11 min-w-0 flex-col justify-center gap-0.5 rounded-[9px] px-3 py-2";
  const name = detail && slot.runner && (
    <span className="num truncate text-[11.5px] text-faint">{slot.runner.name}</span>
  );
  if (slot.kind === "busy" && slot.job) {
    return (
      <Link
        data-row
        to="/jobs/$jobId"
        params={{ jobId: String(slot.job.id) }}
        className={`${base} sweep border border-run/40 bg-run/9 text-run transition-colors hover:bg-run/14`}
      >
        <span className="truncate text-[13px] text-ink">{jobTitle(slot.job)}</span>
        <span className="num text-[11.5px]">
          running {since}
          {other && <span className="text-faint"> · {other}</span>}
        </span>
        {name}
      </Link>
    );
  }
  if (slot.kind === "free") {
    return (
      <div className={`${base} border border-ink/14 border-dashed text-[12.5px] text-faint`}>
        Free slot
      </div>
    );
  }
  const ready = slot.kind === "ready" || slot.kind === "busy";
  return (
    <div className={`${base} border border-ink/12 border-dashed`}>
      <span className="flex items-center gap-2 text-[12.5px] text-dim">
        {!ready && (
          <span
            aria-hidden
            className="size-3 animate-spin rounded-full border-[1.5px] border-run/25 border-t-run"
          />
        )}
        {ready ? "Ready for the next job" : "Starting a container"}
        {other && <span className="text-faint">· {other}</span>}
      </span>
      {name}
    </div>
  );
}
