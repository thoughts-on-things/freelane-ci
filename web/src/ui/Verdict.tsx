import type { Verdict as VerdictValue } from "../fleet/derive";
import { Glyph } from "./atoms";

// Verdict answers the page's one question in a sentence.
export function Verdict({ verdict }: { verdict: VerdictValue }) {
  return (
    <header className="flex animate-rise flex-col gap-1.5">
      <h1 className="flex items-center gap-3.5 font-semibold text-[30px] leading-tight tracking-[-0.03em]">
        <Glyph tone={verdict.tone} size="lg" />
        <span>
          {verdict.title}
          <span className="text-ink/45">{verdict.tail}</span>
        </span>
      </h1>
      {verdict.sub && <p className="pl-7 text-dim">{verdict.sub}</p>}
    </header>
  );
}
