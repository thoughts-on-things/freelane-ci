import { Link, type LinkProps } from "@tanstack/react-router";
import type { Tone } from "../fleet/derive";

const bar: Record<Tone | "plain", string> = {
  plain: "bg-ink/70",
  run: "bg-run",
  attn: "bg-attn",
  ok: "bg-ok",
};
const value: Record<Tone | "plain", string> = {
  plain: "",
  run: "",
  attn: "text-attn",
  ok: "text-ok",
};

interface Props {
  label: string;
  value: string;
  note?: string;
  // Share of the panel's total, 0 to 100, drawn as a bar.
  share?: number;
  tone?: Tone | "plain";
  // A row with a destination is a link that j and k step through.
  to?: LinkProps["to"];
  params?: LinkProps["params"];
}

// FactRow is one labelled value, with an optional share bar and note.
export function FactRow({ label, value: text, note, share, tone = "plain", to, params }: Props) {
  const body = (
    <>
      <span className="truncate">{label}</span>
      <span className="hidden min-w-0 items-center gap-3 sm:flex">
        {share !== undefined && (
          <span className="h-1 flex-1 overflow-hidden rounded-[2px] bg-ink/6">
            <span
              className={`flow block h-full rounded-[2px] ${bar[tone]}`}
              style={{ width: `${share}%` }}
            />
          </span>
        )}
        {note && <span className="hidden truncate text-[12px] text-dim sm:inline">{note}</span>}
      </span>
      <span className={`text-right ${value[tone]}`}>{text}</span>
    </>
  );
  const className =
    "grid min-h-8 animate-rise grid-cols-[minmax(0,1fr)_auto] items-center gap-3.5 rounded-[9px] px-3 sm:grid-cols-[minmax(120px,220px)_minmax(0,1fr)_auto]";
  if (to) {
    return (
      <Link
        data-row
        to={to}
        params={params}
        className={`${className} transition-colors hover:bg-ink/5 focus-visible:bg-ink/5`}
      >
        {body}
      </Link>
    );
  }
  return <div className={className}>{body}</div>;
}
