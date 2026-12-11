import type { ReactNode } from "react";
import { Kbd } from "./atoms";
import { keyName } from "./keys";

// Keybar is the status line: the keys that work on this page, and on the
// right the control plane's clock.
export function Keybar({
  mode,
  attn,
  keys,
  aside,
}: {
  // The screen's name, set as an inverse block like a terminal status line.
  mode: string;
  attn?: boolean;
  keys: { keys: string[]; label: string }[];
  aside?: ReactNode;
}) {
  return (
    <footer className="glass fixed inset-x-0 bottom-0 z-10 border-ink/8 border-t">
      <div className="mx-auto flex h-10 max-w-[1080px] items-center gap-[18px] overflow-x-auto whitespace-nowrap px-4 text-[12px] text-dim sm:px-6">
        <span
          className={`-ml-1 px-2 font-semibold text-[11px] text-ground uppercase leading-5 tracking-[0.08em] ${attn ? "bg-attn" : "bg-ink"}`}
        >
          {mode}
        </span>
        {keys.map((k) => (
          <span key={k.label} className="inline-flex items-center gap-1.5">
            <Kbd>{k.keys.map(keyName).join(" ")}</Kbd>
            {k.label}
          </span>
        ))}
        {aside && <span className="ml-auto pl-4 text-ink/45">{aside}</span>}
      </div>
    </footer>
  );
}
