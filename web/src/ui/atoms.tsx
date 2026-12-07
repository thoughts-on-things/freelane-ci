import { Link, type LinkProps } from "@tanstack/react-router";
import type { ReactNode } from "react";
import type { Tone } from "../fleet/derive";
import { keyName } from "./keys";

const toneBg: Record<Tone, string> = {
  ok: "bg-ok text-ok",
  attn: "bg-attn text-attn",
  run: "bg-run text-run",
};

// Glyph is the tone of a verdict or problem. Only things that need a person pulse.
export function Glyph({ tone, size = "sm" }: { tone: Tone; size?: "sm" | "lg" }) {
  const box = size === "lg" ? "size-3.5 rounded-[4px]" : "size-[9px] rounded-[3px]";
  return (
    <span
      aria-hidden
      className={`inline-block shrink-0 rotate-45 ${box} ${toneBg[tone]} ${tone === "attn" ? "animate-pulse" : ""}`}
    />
  );
}

export function Kbd({ children, primary }: { children: ReactNode; primary?: boolean }) {
  const look = primary
    ? "border-ground/25 bg-ground/10 text-ground"
    : "border-ink/15 bg-ink/5 text-ink/80";
  return (
    <kbd className={`rounded-[5px] border px-1.5 font-mono text-[11px] leading-[18px] ${look}`}>
      {children}
    </kbd>
  );
}

export const buttonClass = (primary?: boolean) =>
  `sheen inline-flex h-[30px] items-center gap-2 whitespace-nowrap rounded-[9px] border px-[11px] transition-[background-color,transform] duration-200 hover:-translate-y-px ${
    primary
      ? "border-transparent bg-attn text-ground hover:bg-attn/85"
      : "border-ink/12 bg-ink/4 hover:bg-ink/9"
  }`;

type ActionProps = { hotkey: string; children: ReactNode; primary?: boolean } & (
  | { to: LinkProps["to"]; params?: LinkProps["params"]; href?: never; onClick?: never }
  | { href: string; to?: never; params?: never; onClick?: never }
  | { onClick: () => void; to?: never; params?: never; href?: never }
);

// Action is a button, route link or outside link, always labelled with its key.
export function Action({ hotkey, children, primary, ...target }: ActionProps) {
  const body = (
    <>
      <Kbd primary={primary}>{keyName(hotkey)}</Kbd>
      {children}
    </>
  );
  const className = buttonClass(primary);
  if (target.href) {
    return (
      <a className={className} href={target.href} target="_blank" rel="noreferrer">
        {body}
      </a>
    );
  }
  if (target.to) {
    return (
      <Link className={className} to={target.to} params={target.params}>
        {body}
      </Link>
    );
  }
  return (
    <button type="button" className={className} onClick={target.onClick}>
      {body}
    </button>
  );
}
