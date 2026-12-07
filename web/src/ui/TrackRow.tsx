import type { Tone } from "../fleet/derive";

const slots = 60;
const color: Record<Tone, string> = { run: "bg-run", attn: "bg-attn", ok: "bg-ok" };

// TrackRow is load over the last hour, one bar per minute, the newest solid.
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
  const bars = [...Array<undefined>(Math.max(0, slots - values.length)), ...values.slice(-slots)];
  return (
    <div className="grid h-[30px] animate-rise grid-cols-[72px_minmax(0,1fr)_40px] sm:grid-cols-[128px_minmax(0,1fr)_64px] items-center gap-3.5 text-[12.5px]">
      <span className="truncate text-dim">{label}</span>
      <div
        role="img"
        aria-label={`${label}: load per minute over the last hour, now ${load}`}
        className="flex h-[22px] items-end gap-0.5"
      >
        {bars.map((value, i) => (
          <span
            // Each slot is a fixed minute position, so the index is its identity.
            // biome-ignore lint/suspicious/noArrayIndexKey: slots never reorder
            key={i}
            className={`flow min-w-0.5 flex-1 rounded-[2px] ${
              value === undefined
                ? "bg-ink/5"
                : `${color[tone]} ${i === slots - 1 ? "" : "opacity-35"}`
            }`}
            style={{ height: `${value === undefined ? 8 : Math.max(8, Math.round(value * 100))}%` }}
          />
        ))}
      </div>
      <span className={`text-right ${tone === "attn" ? "text-attn" : ""}`}>{load}</span>
    </div>
  );
}
