import { type ReactNode, useContext } from "react";
import type { Verdict } from "../fleet/derive";
import { LiveContext } from "../live";
import { Dot, Kbd, toneClass } from "./atoms";

// Page is the anatomy every screen shares: a verdict with its actions, then sections.
export function Page({
  verdict,
  actions,
  above,
  children,
}: {
  verdict: Verdict;
  actions?: ReactNode;
  // A line above the verdict, such as a breadcrumb.
  above?: ReactNode;
  children?: ReactNode;
}) {
  const live = useContext(LiveContext);
  return (
    <>
      <header className="flex animate-rise flex-col gap-3">
        {above}
        <p className={`flex items-center gap-2 text-[13px] ${toneClass(verdict.tone)}`}>
          <Dot tone={verdict.tone} />
          {verdict.label}
        </p>
        <h1 className="max-w-[900px] font-semibold text-[32px] leading-tight tracking-[-0.025em] sm:text-[38px]">
          {verdict.title}
        </h1>
        {verdict.sub && <p className="max-w-[760px] text-[16px] text-dim">{verdict.sub}</p>}
        {actions && <div className="mt-2 flex flex-wrap gap-2.5">{actions}</div>}
      </header>
      {children}
      <footer className="mt-auto flex flex-wrap items-center gap-4 pt-4 text-[12.5px] text-faint">
        <span>
          Press <Kbd>?</Kbd> for keyboard shortcuts
        </span>
        <span className="flex-1" />
        {live && <span className="num">{new Date(live.now).toTimeString().slice(0, 8)}</span>}
      </footer>
    </>
  );
}

// Section is a titled part of a page, with a hint saying what it shows.
export function Section({
  title,
  hint,
  aside,
  children,
}: {
  title: string;
  hint?: string;
  aside?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section aria-label={title} className="flex animate-rise flex-col gap-3">
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <h2 className="font-semibold text-[16px]">{title}</h2>
        {hint && <p className="text-[13px] text-faint">{hint}</p>}
        {aside && <div className="ml-auto">{aside}</div>}
      </div>
      {children}
    </section>
  );
}
