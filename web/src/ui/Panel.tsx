import type { ReactNode } from "react";

// Panel is a hairline frame with its title set in the border. It holds rows only.
export function Panel({
  title,
  count,
  meta,
  attn,
  children,
}: {
  title: string;
  count?: number;
  // A short fact set in the border on the right, such as a time span.
  meta?: string;
  // A panel of things that need a person gets an amber frame.
  attn?: boolean;
  children: ReactNode;
}) {
  return (
    <section
      aria-label={title}
      className={`frame relative animate-rise rounded-md px-1 pt-5 pb-2 ${attn ? "border-attn/40" : "border-ink/10"}`}
    >
      <h2 className="absolute -top-2.5 left-3 flex items-center gap-2 bg-ground px-2 font-normal text-[11px] text-dim leading-5">
        {title}
        {count !== undefined && <span className="text-attn">{count}</span>}
      </h2>
      {meta && (
        <span className="absolute -top-2.5 right-3 bg-ground px-2 text-[11px] text-ink/45 leading-5">
          {meta}
        </span>
      )}
      <div className="stagger flex flex-col">{children}</div>
    </section>
  );
}

// Quiet is what a panel says when there is nothing to show.
export function Quiet({ children }: { children: ReactNode }) {
  return <p className="px-4 py-1.5 text-dim">{children}</p>;
}
