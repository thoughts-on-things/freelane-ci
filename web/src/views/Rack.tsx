import { Link } from "@tanstack/react-router";
import { useEffect, useMemo, useRef, useState } from "react";
import { clock, inventory, ms, type Slot } from "../fleet/derive";
import type { Agent } from "../gen/freelane/v1/fleet_pb";
import { useLive } from "../live";
import { Dot } from "../ui/atoms";
import { Icon } from "../ui/Icon";
import { Segmented } from "../ui/Segmented";
import { bladeLimit, Chassis } from "./Chassis";
import { SlotList } from "./Slots";

interface Machine {
  agent: Agent;
  bays: Slot[];
}

function MachineDetails({
  machine: { agent, bays },
  highlight,
}: {
  machine: Machine;
  highlight: (index?: number) => void;
}) {
  return (
    <section
      aria-label="Machine details"
      className="flex min-w-0 flex-col border-line border-t bg-raised px-5 py-5 lg:border-t-0 lg:border-l"
    >
      <div className="flex items-center gap-2">
        <h3 className="truncate font-medium text-[16px]">
          <Link to="/machines" search={{ machine: agent.id }} className="hover:underline">
            {agent.name}
          </Link>
        </h3>
        <span
          className={`ml-auto flex items-center gap-1.5 text-[12px] ${agent.online ? "text-dim" : "text-attn"}`}
        >
          <Dot tone={agent.online ? "ok" : "attn"} />
          {agent.online ? "Online" : "Offline"}
        </span>
      </div>
      <p className="mt-1 break-words text-[12px] text-dim">
        {[agent.arch, ...agent.pools, agent.cache && "Cache on"].filter(Boolean).join(" · ")}
      </p>
      {agent.online ? (
        <>
          <div className="mt-5 flex items-center justify-between text-[12px] text-faint">
            <span>Job slots</span>
            <span className="num">{bays.filter((slot) => slot.kind === "free").length} free</span>
          </div>
          <SlotList slots={bays} highlight={highlight} />
        </>
      ) : (
        <p className="my-auto py-6 text-dim">
          {agent.lastSeenAt
            ? `Last seen at ${clock(ms(agent.lastSeenAt))}.`
            : "This machine hasn't connected yet."}{" "}
          Check the Freelane agent on this machine.
        </p>
      )}
    </section>
  );
}

export function Rack() {
  const { fleet } = useLive();
  const [selected, select] = useState<string>();
  const [expanded, expand] = useState(false);
  const [view, setView] = useState<"Rack" | "List">("Rack");
  const list = view === "List";
  const [highlight, setHighlight] = useState<number>();
  const machines = useMemo(() => inventory(fleet), [fleet]);
  const index = Math.max(
    0,
    machines.findIndex((m) => m.agent.id === selected),
  );
  const current = machines[index];
  const activeMachine = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (selected)
      activeMachine.current?.scrollIntoView({
        block: "nearest",
        inline: list ? "nearest" : "center",
      });
  }, [selected, list]);
  if (!current) return null;
  return (
    <div className="card overflow-hidden">
      <div className="flex flex-wrap items-center gap-1 border-line border-b px-2 py-3 sm:gap-2 sm:px-5">
        <h2 className="mr-auto flex items-center gap-1.5 font-medium text-[14px]">
          Fleet
          <span className="num text-[12px] text-faint">{machines.length}</span>
        </h2>
        {machines.length > 1 && (
          <div className="flex gap-0.5">
            {[-1, 1].map((step) => (
              <button
                key={step}
                type="button"
                aria-label={step < 0 ? "Previous machine" : "Next machine"}
                className="rounded-md p-1.5 text-dim hover:bg-ink/5 hover:text-ink disabled:opacity-30"
                disabled={!machines[index + step]}
                onClick={() => select(machines[index + step]?.agent.id)}
              >
                <span className={step < 0 ? "block rotate-180" : "block"}>
                  <Icon name="chevron" size={14} />
                </span>
              </button>
            ))}
          </div>
        )}
        {!list && (
          <button
            type="button"
            aria-pressed={expanded}
            onClick={() => expand(!expanded)}
            aria-label="Expand slots"
            className="flex items-center gap-2 rounded-md p-2 text-[12.5px] text-dim hover:bg-ink/5 hover:text-ink aria-pressed:text-ink aria-pressed:bg-ink/5"
          >
            <Icon name="layers" />
            <span className="hidden sm:inline">Expand slots</span>
          </button>
        )}
        <Segmented
          label="Fleet view"
          options={["Rack", "List"] as const}
          value={view}
          onChange={setView}
        />
      </div>
      <div className="grid lg:grid-cols-[minmax(0,1fr)_min(34%,350px)]">
        <div
          className={
            list
              ? "max-h-[360px] overflow-auto p-2"
              : "rack flex snap-x items-center overflow-x-auto py-5"
          }
        >
          {machines.map(({ agent, bays }) => {
            const active = current.agent.id === agent.id;
            const running = bays.filter((b) => b.kind === "busy").length;
            return (
              <div
                key={agent.id}
                ref={active ? activeMachine : undefined}
                data-active={active}
                className={
                  list
                    ? "relative"
                    : "machine relative flex min-w-[176px] flex-1 snap-center flex-col items-center gap-1"
                }
              >
                {!list && (
                  <span className="flex w-full justify-center">
                    <span className="w-full max-w-[234px]">
                      <Chassis
                        name={agent.name}
                        slots={bays}
                        online={agent.online}
                        expanded={expanded}
                        highlight={active ? highlight : undefined}
                      />
                    </span>
                  </span>
                )}
                <button
                  type="button"
                  aria-label={`Inspect ${agent.name}`}
                  aria-pressed={active}
                  onClick={() => select(agent.id)}
                  className={`flex w-full items-center text-dim hover:text-ink aria-pressed:text-ink after:absolute after:inset-0 ${list ? "gap-3 rounded-md p-3 hover:bg-ink/5 aria-pressed:bg-ink/8" : "flex-col gap-1"}`}
                >
                  <span className="flex min-w-0 max-w-full items-center gap-2 px-2 font-medium">
                    {!agent.online && <Dot tone="attn" />}
                    <span className="truncate">{agent.name}</span>
                  </span>
                  {list && (
                    <span className="hidden truncate text-[12px] text-faint sm:block">
                      {agent.pools.join(", ")}
                    </span>
                  )}
                  <span
                    className={`num whitespace-nowrap text-[12px] text-faint ${list ? "ml-auto" : ""}`}
                  >
                    {agent.online ? `${running} / ${bays.length} busy` : "Offline"}
                    {!list && agent.online && bays.length > bladeLimit && (
                      <span className="block text-faint">Showing first {bladeLimit} slots</span>
                    )}
                  </span>
                </button>
              </div>
            );
          })}
        </div>
        <MachineDetails key={current.agent.id} machine={current} highlight={setHighlight} />
      </div>
    </div>
  );
}
