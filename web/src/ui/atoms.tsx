import { Link, type LinkProps } from "@tanstack/react-router";
import type { ReactNode } from "react";
import type { Tone } from "../fleet/derive";

const toneText: Record<Tone, string> = { ok: "text-ok", attn: "text-attn", run: "text-run" };
const toneBg: Record<Tone, string> = { ok: "bg-ok", attn: "bg-attn", run: "bg-run" };

export const toneClass = (tone: Tone) => toneText[tone];

// Dot is a state at a glance. Only what needs a person rings.
export function Dot({ tone, quiet }: { tone: Tone | "off"; quiet?: boolean }) {
  const color = tone === "off" ? "bg-faint" : `${toneBg[tone]} ${toneText[tone]}`;
  const ring = tone === "attn" && !quiet ? "animate-ring" : "";
  return (
    <span aria-hidden className={`inline-block size-2 shrink-0 rounded-full ${color} ${ring}`} />
  );
}

export function Kbd({ children }: { children: ReactNode }) {
  return (
    <kbd className="num rounded-[5px] border border-ink/15 bg-ink/5 px-1.5 text-[11px] text-dim leading-[18px]">
      {children}
    </kbd>
  );
}

export type ButtonLook = "primary" | "secondary" | "quiet";

export const buttonClass = (look: ButtonLook = "secondary") =>
  `inline-flex h-9 items-center gap-2 whitespace-nowrap rounded-[9px] border px-3.5 font-medium text-[13.5px] transition-colors duration-150 disabled:opacity-50 ${
    {
      primary: "border-transparent bg-attn text-on-attn hover:bg-attn/85",
      secondary: "border-ink/14 bg-ink/4 hover:border-ink/25 hover:bg-ink/8",
      quiet: "border-transparent text-dim hover:bg-ink/6 hover:text-ink",
    }[look]
  }`;

type Target =
  | { to: LinkProps["to"]; params?: LinkProps["params"]; search?: LinkProps["search"] }
  | { href: string }
  | { onClick: () => void };

// Button is a button, a route link or an outside link that looks the same.
export function Button({
  look,
  children,
  ...target
}: { look?: ButtonLook; children: ReactNode } & Target) {
  const className = buttonClass(look);
  if ("href" in target) {
    return (
      <a className={className} href={target.href} target="_blank" rel="noreferrer">
        {children}
      </a>
    );
  }
  if ("to" in target) {
    return (
      <Link className={className} to={target.to} params={target.params} search={target.search}>
        {children}
      </Link>
    );
  }
  return (
    <button type="button" className={className} onClick={target.onClick}>
      {children}
    </button>
  );
}

// inputClass styles every text field.
export const inputClass =
  "h-[38px] rounded-[9px] border border-ink/14 bg-ground/60 px-3 text-ink outline-none placeholder:text-faint focus:border-run";
