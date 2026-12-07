import { type ReactNode, useContext } from "react";
import { duration, ms, type Verdict as VerdictValue } from "../fleet/derive";
import { LiveContext } from "../live";
import { Keybar } from "./Keybar";
import { type Key, useKeys } from "./keys";
import { Verdict } from "./Verdict";

// Keys every page has, bound once by the app.
export const globalKeys = [
  { keys: ["j", "k"], label: "move" },
  { keys: ["Enter"], label: "open" },
  { keys: ["mod+k"], label: "command" },
];

// Page is the anatomy every screen shares: a verdict, panels of rows, and the keys.
export function Page({
  mode,
  verdict,
  actions,
  keys = [],
  children,
}: {
  // The screen's name in the status line.
  mode: string;
  verdict: VerdictValue;
  actions?: ReactNode;
  keys?: Key[];
  children?: ReactNode;
}) {
  useKeys(keys);
  const live = useContext(LiveContext);
  const started = ms(live?.fleet.startedAt);
  const aside =
    live && started !== undefined
      ? `${live.fleet.pool?.name ?? "freelaned"} · up ${duration(live.now - started)} · ${new Date(live.now).toTimeString().slice(0, 8)}`
      : undefined;
  return (
    <>
      <div className="flex flex-wrap items-end gap-4">
        <div className="min-w-[min(320px,100%)] flex-1">
          <Verdict verdict={verdict} />
        </div>
        {actions && <div className="flex flex-wrap gap-2">{actions}</div>}
      </div>
      {children}
      <Keybar
        mode={mode}
        attn={verdict.tone === "attn"}
        keys={[...keys, ...globalKeys]}
        aside={aside}
      />
    </>
  );
}
