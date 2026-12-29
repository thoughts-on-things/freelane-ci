import { type ReactNode, useContext } from "react";
import type { Verdict } from "../fleet/derive";
import { LiveContext, useLive, useNow } from "../live";
import { Button, Dot, Kbd } from "./atoms";
import { Icon } from "./Icon";
import { SignOut } from "./TopBar";

export function AddMachineButton() {
  const { session, addMachine } = useLive();
  return session?.admin || session?.addWorkstations ? (
    <Button look="primary" onClick={() => addMachine()}>
      <Icon name="plus" />
      Add machine
    </Button>
  ) : null;
}

function Time() {
  return <>{new Date(useNow()).toTimeString().slice(0, 8)}</>;
}

// Page is the anatomy every screen shares: a verdict with its actions, then sections.
export function Page({
  verdict,
  showStatus = true,
  actions,
  above,
  children,
}: {
  verdict: Verdict;
  showStatus?: boolean;
  actions?: ReactNode;
  // A line above the verdict, such as a breadcrumb.
  above?: ReactNode;
  children?: ReactNode;
}) {
  const live = useContext(LiveContext);
  return (
    <>
      <header className="flex animate-rise flex-wrap items-center justify-between gap-4">
        <div className="min-w-0 [overflow-wrap:anywhere]">
          {above}
          <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
            <h1 className="font-semibold text-[24px] leading-tight tracking-[-0.025em] sm:text-[28px]">
              {verdict.title}
            </h1>
            {showStatus && (
              <p
                className={`flex items-center gap-2 text-[12.5px] ${verdict.tone === "attn" ? "text-attn" : "text-faint"}`}
              >
                <Dot tone={verdict.tone} />
                {verdict.label}
              </p>
            )}
          </div>
          {verdict.sub && (
            <p className="mt-1.5 max-w-[760px] text-[13.5px] text-dim">{verdict.sub}</p>
          )}
        </div>
        {actions && <div className="flex flex-wrap gap-2.5">{actions}</div>}
      </header>
      {children}
      <footer className="mt-auto flex flex-wrap items-center gap-4 pt-4 text-[12.5px] text-faint">
        {live?.session?.signOutPath && (
          <div className="flex items-center gap-3 text-dim sm:hidden">
            {live.session.login}
            <SignOut path={live.session.signOutPath} />
          </div>
        )}
        <span className="hidden sm:inline">
          Press <Kbd>?</Kbd> for keyboard shortcuts
        </span>
        <span className="flex-1" />
        {live && (
          <span className="num">
            <Time />
          </span>
        )}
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
