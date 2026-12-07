import * as Dialog from "@radix-ui/react-dialog";
import { useState } from "react";
import { Kbd } from "./atoms";

export interface Command {
  id: string;
  label: string;
  hint?: string;
  run: () => void;
}

const shownMax = 8;

// CommandPalette finds any place or job by typing. ⌘K opens it from anywhere.
export function CommandPalette({
  open,
  onOpenChange,
  commands,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  commands: Command[];
}) {
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const needle = query.trim().toLowerCase();
  const shown = commands
    .filter((c) => `${c.label} ${c.hint ?? ""}`.toLowerCase().includes(needle))
    .slice(0, shownMax);

  const change = (next: boolean) => {
    setQuery("");
    setActive(0);
    onOpenChange(next);
  };
  const run = (command: Command | undefined) => {
    if (!command) return;
    change(false);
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
    <Dialog.Root open={open} onOpenChange={change}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 bg-ground/55 backdrop-blur-[2px]" />
        <Dialog.Content
          aria-describedby={undefined}
          className="glass fixed top-[14vh] left-1/2 w-[min(620px,calc(100vw-32px))] -translate-x-1/2 animate-rise overflow-hidden rounded-lg border border-ink/15 shadow-[0_24px_80px_-24px_rgb(0_0_0/0.9)]"
        >
          <Dialog.Title className="sr-only">Command</Dialog.Title>
          <div className="flex items-center gap-2.5 border-ink/7 border-b px-4 py-3.5">
            <span aria-hidden className="text-attn">
              ›
            </span>
            <input
              role="combobox"
              aria-expanded
              aria-label="Command"
              aria-controls="commands"
              aria-activedescendant={shown[active] ? `command-${shown[active].id}` : undefined}
              value={query}
              onChange={(e) => {
                setQuery(e.target.value);
                setActive(0);
              }}
              onKeyDown={onKeyDown}
              placeholder="go to, or find a job"
              className="flex-1 bg-transparent text-[15px] outline-none placeholder:text-ink/40"
            />
            <Kbd>esc</Kbd>
          </div>
          <div id="commands" role="listbox" aria-label="Commands" className="p-1.5">
            {shown.map((command, i) => (
              <div
                key={command.id}
                tabIndex={-1}
                id={`command-${command.id}`}
                role="option"
                aria-selected={i === active}
                onMouseMove={() => setActive(i)}
                onClick={() => run(command)}
                onKeyDown={onKeyDown}
                className={`flex h-[38px] cursor-pointer items-center gap-3 rounded-[4px] px-2.5 ${i === active ? "bg-ink/8" : ""}`}
              >
                <span className="flex-1 truncate">{command.label}</span>
                {command.hint && (
                  <span className="truncate text-[11.5px] text-dim">{command.hint}</span>
                )}
              </div>
            ))}
            {shown.length === 0 && <p className="px-2.5 py-2 text-dim">nothing matches</p>}
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
