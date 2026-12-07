import type { ReactNode } from "react";
import { Glyph } from "./atoms";

// ProblemRow is something that needs a person: what, since when, why, and the one thing to do.
export function ProblemRow({
  title,
  since,
  children,
  action,
}: {
  title: string;
  since: string;
  children: ReactNode;
  action: ReactNode;
}) {
  return (
    <article className="sheen grid animate-rise grid-cols-[26px_minmax(0,1fr)] gap-2.5 rounded-[11px] p-3">
      <span className="mt-[7px] ml-1.5 flex">
        <Glyph tone="attn" />
      </span>
      <div className="flex min-w-0 flex-col gap-1">
        <p>
          <span className="font-semibold">{title}</span>
          <span className="ml-3 text-ink/45">{since}</span>
        </p>
        <p className="text-dim">{children}</p>
        <div className="mt-1.5 flex flex-wrap items-center gap-2">{action}</div>
      </div>
    </article>
  );
}
