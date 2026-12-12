import * as Dialog from "@radix-ui/react-dialog";
import { useState } from "react";
import { Kbd } from "./atoms";
import { Icon } from "./Icon";
import { type Key, keyCaps } from "./keys";
import { overlay, surface } from "./Modal";

export interface Command {
  id: string;
  label: string;
  hint?: string;
  group: "Fix" | "Go to" | "Actions" | "Jobs";
  // The shortcut that does the same, shown so people learn it.
  keys?: string;
  run: () => void;
}

const shownMax = 9;
const panel = `${surface} left-1/2 w-[min(590px,calc(100vw-24px))] -translate-x-1/2 overflow-y-auto rounded-lg max-h-[80dvh]`;
const caps = (keys: string) => keyCaps(keys).map((c) => <Kbd key={c}>{c}</Kbd>);

// CommandPalette finds any place, job or fix by typing. ⌘K opens it from anywhere.
export function CommandPalette({
  onClose,
  commands,
}: {
  onClose: () => void;
  commands: Command[];
}) {
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const needle = query.trim().toLowerCase();
  const shown = commands
    .filter((c) => `${c.label} ${c.hint ?? ""}`.toLowerCase().includes(needle))
    .slice(0, shownMax);

  const run = (command: Command | undefined) => {
    if (!command) return;
    onClose();
    command.run();
  };
  const onKeyDown = (event: React.KeyboardEvent) => {
    const step = { ArrowDown: 1, ArrowUp: -1 }[event.key];
    if (step) {
      event.preventDefault();
      setActive((a) => (a + step + shown.length) % Math.max(shown.length, 1));
    } else if (event.key === "Enter") {
      event.preventDefault();
      run(shown[active]);
    }
  };

  return (
    <Dialog.Root open onOpenChange={(open) => !open && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className={overlay} />
        <Dialog.Content aria-describedby={undefined} className={`${panel} top-[10dvh]`}>
          <Dialog.Title className="sr-only">Search or run a command</Dialog.Title>
          <div className="sticky top-0 flex items-center gap-3 border-line border-b bg-raised px-5 py-4">
            <Icon name="search" size={18} />
            <input
              role="combobox"
              aria-expanded
              aria-label="Search or run a command"
              aria-controls="commands"
              aria-activedescendant={shown[active] ? `command-${shown[active].id}` : undefined}
              value={query}
              onChange={(e) => {
                setQuery(e.target.value);
                setActive(0);
              }}
              onKeyDown={onKeyDown}
              placeholder="Search jobs, machines or actions"
              className="min-w-0 flex-1 bg-transparent text-[14px] outline-none placeholder:text-faint"
            />
            <Kbd>Esc</Kbd>
          </div>
          <div id="commands" role="listbox" aria-label="Commands" className="p-1.5">
            {shown.map((command, i) => (
              <div key={command.id} className="contents">
                {command.group !== shown[i - 1]?.group && (
                  <div className="px-3 pt-3 pb-1 font-medium text-[11.5px] text-faint">
                    {command.group}
                  </div>
                )}
                <div
                  tabIndex={-1}
                  id={`command-${command.id}`}
                  role="option"
                  aria-selected={i === active}
                  onMouseMove={() => setActive(i)}
                  onClick={() => run(command)}
                  onKeyDown={onKeyDown}
                  className={`flex h-[42px] cursor-pointer items-center gap-3 rounded-md px-3 text-[13px] ${i === active ? "bg-ink/8" : ""}`}
                >
                  <span className="truncate">{command.label}</span>
                  {command.hint && (
                    <span className="truncate text-[12.5px] text-faint">{command.hint}</span>
                  )}
                  <span className="ml-auto flex gap-1">{command.keys && caps(command.keys)}</span>
                </div>
              </div>
            ))}
            {shown.length === 0 && <p className="px-3 py-3 text-dim">Nothing matches.</p>}
          </div>
          <div className="flex gap-4 border-line border-t px-5 py-2.5 text-[12px] text-faint">
            <span className="flex items-center gap-1.5">
              <Kbd>↑</Kbd>
              <Kbd>↓</Kbd> move
            </span>
            <span className="flex items-center gap-1.5">
              <Kbd>↵</Kbd> open
            </span>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

// Shortcuts lists every key that works, by where it works. ? opens it.
export function Shortcuts({ onClose, keys }: { onClose: () => void; keys: Key[] }) {
  return (
    <Dialog.Root open onOpenChange={(open) => !open && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className={overlay} />
        <Dialog.Content
          aria-describedby={undefined}
          className={`${panel} top-[10dvh] max-w-[400px] p-6`}
        >
          <Dialog.Title className="font-semibold text-[16px]">Keyboard shortcuts</Dialog.Title>
          {(["Anywhere", "Lists", "Actions"] as const).map((group) => {
            const inGroup = keys.filter((k) => k.group === group);
            if (inGroup.length === 0) return null;
            return (
              <dl key={group} className="mt-4 flex flex-col gap-1.5 text-[13.5px]">
                <dt className="text-[12px] text-faint">{group}</dt>
                {inGroup.map((k) => (
                  <dd key={k.keys} className="flex items-center gap-3">
                    <span className="flex-1 text-dim">{k.label}</span>
                    <span className="flex gap-1">{caps(k.keys)}</span>
                  </dd>
                ))}
              </dl>
            );
          })}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
