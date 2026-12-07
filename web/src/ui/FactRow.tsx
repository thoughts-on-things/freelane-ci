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
  // Live rows spin, like a terminal tool at work.
  live?: boolean;
  // Share of the panel's total, 0 to 100, drawn as a bar.
  share?: number;
  tone?: Tone | "plain";
  // A row with a destination is a link that j and k step through.
  to?: LinkProps["to"];
  params?: LinkProps["params"];
}

// FactRow is one labelled value, with an optional share bar and note.
export function FactRow({
  label,
  value: text,
  note,
  share,
  tone = "plain",
  live,
  to,
  params,
}: Props) {
  const body = (
    <>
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
        {note && <span className="hidden truncate text-[12px] text-dim sm:inline">{note}</span>}
      </span>
      <span className={`text-right ${value[tone]}`}>
        {live && <span aria-hidden className="spinner mr-2 text-run" />}
        {text}
      </span>
    </>
  );
  const className =
    "grid min-h-9 animate-rise grid-cols-[minmax(0,1fr)_auto] items-center gap-4 rounded-[4px] px-4 sm:grid-cols-[minmax(120px,220px)_minmax(0,1fr)_auto]";
  if (to) {
    return (
      <Link data-row to={to} params={params} className={`${className} cursor-row`}>
        {body}
      </Link>
    );
  }
  return <div className={className}>{body}</div>;
}
