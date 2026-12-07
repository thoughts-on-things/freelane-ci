import { useEffect, useRef } from "react";

// Key is one keyboard action. The same list binds the keys and draws the Keybar.
export interface Key {
  keys: string[];
  label: string;
  run: () => void;
}

const names: Record<string, string> = { Escape: "esc", Enter: "↵", "mod+k": "⌘K" };

export const keyName = (key: string) => names[key] ?? key;

function matches(event: KeyboardEvent, key: string): boolean {
  if (key === "mod+k") return (event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k";
  if (event.metaKey || event.ctrlKey || event.altKey) return false;
  return event.key === key;
}

function typing(target: EventTarget | null): boolean {
  return (
    target instanceof HTMLElement &&
    (target.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName))
  );
}

// useKeys binds keys while the component is mounted. Keys are ignored while typing.
export function useKeys(keys: Key[]) {
  const current = useRef(keys);
  current.current = keys;
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.defaultPrevented || (typing(event.target) && !event.metaKey && !event.ctrlKey)) {
        return;
      }
      const key = current.current.find((k) => k.keys.some((name) => matches(event, name)));
      if (!key) return;
      event.preventDefault();
      key.run();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
}

// moveFocus steps through the rows on the page, the way j and k do in a terminal.
export function moveFocus(step: 1 | -1) {
  const rows = [...document.querySelectorAll<HTMLElement>("[data-row]")];
  if (rows.length === 0) return;
  const at = rows.indexOf(document.activeElement as HTMLElement);
  const next =
    rows[at === -1 ? (step === 1 ? 0 : rows.length - 1) : (at + step + rows.length) % rows.length];
  next?.focus();
  next?.scrollIntoView({ block: "nearest" });
}
