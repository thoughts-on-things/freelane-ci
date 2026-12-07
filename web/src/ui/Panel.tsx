import type { ReactNode } from "react";

// Panel is a glass box with its title set in the border. It holds rows only.
export function Panel({
  title,
  count,
  children,
}: {
  title: string;
  count?: number;
  children: ReactNode;
}) {
  return (
    <section
      aria-label={title}
      className="glass relative animate-rise rounded-[14px] px-[18px] pt-[22px] pb-4"
    >
      <h2 className="absolute -top-[11px] left-3.5 inline-flex h-[22px] items-center gap-2 rounded-[7px] border border-ink/11 bg-ground/90 px-2.5 font-normal text-[11px] text-dim">
        {title}
        {count !== undefined && <span className="text-attn">{count}</span>}
      </h2>
      <div className="stagger flex flex-col gap-1">{children}</div>
    </section>
  );
}

// Quiet is what a panel says when there is nothing to show.
export function Quiet({ children }: { children: ReactNode }) {
  return <p className="px-3 py-1 text-dim">{children}</p>;
}
