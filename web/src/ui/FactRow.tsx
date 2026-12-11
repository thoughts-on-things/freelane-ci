import { Link, type LinkProps } from "@tanstack/react-router";
import type { ReactNode } from "react";
import type { Tone } from "../fleet/derive";

const bar: Record<Tone | "plain", string> = {
  plain: "text-dim",
  run: "text-run",
  attn: "text-attn",
  ok: "text-ok",
};
const value: Record<Tone | "plain", string> = {
  plain: "",
  run: "",
  attn: "text-attn",
  ok: "text-ok",
};

// Every row shares one grid, so columns line up across panels like a table:
// a mark, a label, a note or gauge, and a value.
const grid =
  "grid grid-cols-[2ch_minmax(0,1fr)_auto] items-center gap-x-3 px-4 sm:grid-cols-[2ch_minmax(120px,230px)_minmax(0,1fr)_auto] sm:gap-x-4";

interface Props {
  label: string;
  value: string;
  // A one-character state, such as a spinner or ✓.
  mark?: ReactNode;
  note?: string;
  // Share of the panel's total, 0 to 100, drawn as a gauge.
  share?: number;
  tone?: Tone | "plain";
  // A button after the value, such as revoke. Not for rows with a destination.
  action?: ReactNode;
  // A row with a destination is a link that j and k step through.
  to?: LinkProps["to"];
  params?: LinkProps["params"];
}

// FactRow is one labelled value, with an optional state mark, gauge and note.
export function FactRow({
  label,
  value: text,
  mark,
  note,
  share,
  tone = "plain",
  action,
  to,
  params,
}: Props) {
  const body = (
    <>
      <span aria-hidden className="text-center">
        {mark}
      </span>
      <span className="truncate">{label}</span>
      <span className="hidden min-w-0 items-center gap-3 sm:flex">
        {share !== undefined && (
          <span className="meter h-1.5 flex-1 text-ink/10">
            <span
              className={`meter flow block h-full ${bar[tone]}`}
              style={{ width: `${share}%` }}
            />
          </span>
        )}
        {note && <span className="truncate text-[12px] text-dim">{note}</span>}
      </span>
      <span className={`flex items-center justify-end gap-3 tabular-nums ${value[tone]}`}>
        {text}
        {action}
      </span>
    </>
  );
  const className = `${grid} min-h-9 animate-rise rounded-[4px]`;
  if (to) {
    return (
      <Link data-row to={to} params={params} className={`${className} cursor-row`}>
        {body}
      </Link>
    );
  }
  return <div className={className}>{body}</div>;
}

// HeaderRow names the columns of the rows below it.
export function HeaderRow({ label, note, value }: { label: string; note: string; value: string }) {
  return (
    <div
      aria-hidden
      className={`${grid} h-7 border-ink/6 border-b text-[10.5px] text-ink/40 uppercase tracking-[0.08em]`}
    >
      <span />
      <span>{label}</span>
      <span className="hidden sm:block">{note}</span>
      <span className="text-right">{value}</span>
    </div>
  );
}
