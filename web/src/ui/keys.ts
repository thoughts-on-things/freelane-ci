import { useEffect, useRef } from "react";

// Key is one keyboard action. The same list binds the keys and draws the shortcuts sheet.
export interface Key {
  // A key such as "?", "mod+k" or "Escape", or a sequence such as "g m".
  keys: string;
  label: string;
  // Where the shortcuts sheet lists it.
  group: "Anywhere" | "Lists" | "Actions";
  run: () => void;
}

const names: Record<string, string> = { Escape: "Esc", Enter: "↵", mod: "⌘" };

// keyCaps splits a key into the caps to draw, such as ["G", "M"] or ["⌘", "K"].
export const keyCaps = (keys: string) =>
  keys.split(/[ +]/).map((k) => names[k] ?? (k.length === 1 ? k.toUpperCase() : k));

// A second key of a sequence must follow the first within this many milliseconds.
const sequenceGap = 1200;

function pressed(event: KeyboardEvent, key: string): boolean {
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
    let prefix = "";
    let prefixAt = 0;
    const onKey = (event: KeyboardEvent) => {
      if (event.target instanceof Element && event.target.closest('[role="dialog"]')) return;
      if (event.defaultPrevented || (typing(event.target) && !event.metaKey && !event.ctrlKey)) {
        return;
      }
      const fresh = event.timeStamp - prefixAt < sequenceGap ? prefix : "";
      const key = current.current.find((k) => {
        const parts = k.keys.split(" ");
        if (parts.length === 1) return !fresh && pressed(event, k.keys);
        return parts[0] === fresh && pressed(event, parts[1] ?? "");
      });
      prefix = "";
      if (key) {
        event.preventDefault();
        key.run();
        return;
      }
      if (current.current.some((k) => k.keys.startsWith(`${event.key} `))) {
        prefix = event.key;
        prefixAt = event.timeStamp;
      }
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
