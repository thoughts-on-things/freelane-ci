import { Kbd } from "./atoms";
import { keyName } from "./keys";

// Keybar lists the keys that work on this page.
export function Keybar({ keys }: { keys: { keys: string[]; label: string }[] }) {
  return (
    <footer className="glass relative flex h-10 items-center gap-[18px] overflow-x-auto whitespace-nowrap rounded-xl px-3.5 text-[12px] text-dim">
      {keys.map((k) => (
        <span key={k.label} className="inline-flex items-center gap-1.5">
          <Kbd>{k.keys.map(keyName).join(" ")}</Kbd>
          {k.label}
        </span>
      ))}
    </footer>
  );
}
