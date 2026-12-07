import type { Tone } from "../fleet/derive";

const slots = 60;
const levels = 8;
const color: Record<Tone, string> = { run: "bg-run", attn: "bg-attn", ok: "bg-ok" };

// level rounds a share of capacity to one of eight steps, as block characters do.
export const level = (value: number) => Math.min(levels, Math.max(1, Math.round(value * levels)));

// TrackRow is load over the last hour as a block sparkline in eight steps, one
// bar per minute, the newest at full strength.
export function TrackRow({
  label,
  load,
  values,
  tone,
}: {
  label: string;
  load: string;
  // Share of capacity per minute, 0 to 1, oldest first.
  values: number[];
  tone: Tone;
}) {
  const shown = values.slice(-slots);
  const empty = slots - shown.length;
  return (
    <div className="grid animate-rise grid-cols-[72px_minmax(0,1fr)_40px] items-start gap-4 px-4 pt-2 pb-1 sm:grid-cols-[128px_minmax(0,1fr)_56px]">
      <span className="truncate pt-1.5 text-dim">{label}</span>
      <div className="flex flex-col gap-1.5">
        <div
          role="img"
          aria-label={`${label}: load per minute over the last hour, now ${load}`}
          className="flex h-8 items-end gap-px"
        >
          {Array.from({ length: slots }, (_, i) => {
            const value = i < empty ? undefined : shown[i - empty];
            return (
              <span
                // Each slot is a fixed minute position, so the index is its identity.
                // biome-ignore lint/suspicious/noArrayIndexKey: slots never reorder
                key={i}
                className={`flow flex-1 ${value === undefined ? "bg-ink/8" : `${color[tone]} ${i === slots - 1 ? "" : "opacity-40"}`}`}
                style={{ height: `${((value === undefined ? 1 : level(value)) / levels) * 100}%` }}
              />
            );
          })}
        </div>
        <div aria-hidden className="flex justify-between text-[10.5px] text-ink/35">
          {["-60m", "-45m", "-30m", "-15m", "now"].map((tick) => (
            <span key={tick}>{tick}</span>
          ))}
        </div>
      </div>
      <span className={`pt-1.5 text-right ${tone === "attn" ? "text-attn" : ""}`}>{load}</span>
    </div>
  );
}
