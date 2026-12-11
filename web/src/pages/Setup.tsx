import { count, setup } from "../fleet/derive";
import { useLive } from "../live";
import { Button } from "../ui/atoms";
import { Page } from "../ui/Page";

const guide = "https://github.com/thoughts-on-things/freelane-ci/blob/main/docs/getting-started.md";

const words = [
  ["Label", "What a workflow asks for in runs-on. Each one is a pool in pools.yaml."],
  ["Machine", "A computer running the Freelane agent. It runs one or more labels."],
  ["Slot", "Room for one job on a machine. Two slots, two jobs at once."],
] as const;

// Setup is Now until the first job arrives: what is left to do, ticking itself off.
export function Setup() {
  const { fleet, session, addMachine } = useLive();
  const steps = setup(fleet);
  const done = steps.filter((s) => s.done).length;
  const next = steps.findIndex((s) => !s.done);
  const label = fleet.pools[0]?.name ?? "linux";
  return (
    <Page
      verdict={{
        tone: "run",
        label: `Setup · ${done} of ${steps.length} done`,
        title: "Let's run your first job",
        sub: `Freelane runs your GitHub Actions jobs on your own machines. ${count(steps.length - done, "step")} left, and this page updates by itself as you go.`,
      }}
    >
      <div className="flex flex-wrap items-start gap-10">
        <div className="flex min-w-0 flex-[999_1_560px] flex-col gap-6">
          <div aria-hidden className="h-1 overflow-hidden rounded-full bg-ink/7">
            <div
              className="h-full bg-ok transition-[width] duration-700"
              style={{ width: `${(done / steps.length) * 100}%` }}
            />
          </div>
          <ol aria-label="Setup" className="card px-6 py-1.5">
            {steps.map((step, i) => (
              <li
                key={step.title}
                className={`flex gap-4 border-line border-b py-4 last:border-b-0 ${!step.done && i !== next ? "opacity-70" : ""}`}
              >
                <span
                  aria-hidden
                  className={`num grid size-6 shrink-0 place-items-center rounded-full text-[12px] ${step.done ? "bg-ok/14 text-ok" : i === next ? "border-[1.5px] border-attn text-attn" : "border-[1.5px] border-ink/25 text-dim"}`}
                >
                  {step.done ? "✓" : i + 1}
                </span>
                <div className="flex min-w-0 flex-1 flex-col gap-2">
                  <div className={i === next ? "font-medium text-[16px]" : "font-medium"}>
                    {step.title}
                    <span className="sr-only">{step.done ? ", done" : ", to do"}</span>
                  </div>
                  <div className="text-[13.5px] text-dim">{step.detail}</div>
                  {i === next && step.kind === "machine" && (
                    <div className="mt-1 flex gap-2.5">
                      {session?.admin ? (
                        <Button look="primary" onClick={() => addMachine()}>
                          Add a machine
                        </Button>
                      ) : (
                        <span className="text-[13px] text-dim">An admin adds machines.</span>
                      )}
                    </div>
                  )}
                  {step.kind === "workflow" && (
                    <pre className="num rounded-[10px] border border-ink/8 bg-ground px-4 py-3 text-[12.5px] text-ink/80 leading-[1.7]">
                      {`jobs:\n  test:\n    runs-on: ${label}`}
                    </pre>
                  )}
                </div>
              </li>
            ))}
          </ol>
        </div>
        <aside className="flex flex-[1_1_280px] flex-col gap-4">
          <section
            aria-label="Three words you'll see"
            className="card flex flex-col gap-3.5 px-6 py-5"
          >
            <h2 className="font-semibold text-[15px]">Three words you'll see</h2>
            <dl className="flex flex-col gap-3 text-[13.5px]">
              {words.map(([word, meaning]) => (
                <div key={word}>
                  <dt className="font-medium">{word}</dt>
                  <dd className="mt-0.5 text-dim">{meaning}</dd>
                </div>
              ))}
            </dl>
          </section>
          <section
            aria-label="Stuck"
            className="card flex flex-col gap-2 px-6 py-5 text-[13px] text-dim"
          >
            <h2 className="font-medium text-ink">Stuck?</h2>
            <p>The getting started guide covers the GitHub App, pools.yaml and running agents.</p>
            <a className="text-run hover:underline" href={guide} target="_blank" rel="noreferrer">
              Getting started ↗
            </a>
          </section>
        </aside>
      </div>
    </Page>
  );
}
