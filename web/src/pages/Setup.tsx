import { useState } from "react";
import { machinesFor, setup, slots } from "../fleet/derive";
import { useLive } from "../live";
import { Button, inputClass } from "../ui/atoms";
import { Page, Section } from "../ui/Page";
import { Chassis } from "../views/Chassis";

const guide = "https://github.com/thoughts-on-things/freelane-ci/blob/main/docs/getting-started.md";

export function Setup() {
  const { fleet, session, addMachine } = useLive();
  const [picked, setPicked] = useState("");
  const pool = fleet.pools.find((p) => p.name === picked) ?? fleet.pools[0];
  const agent = pool && machinesFor(fleet, pool.name)[0];
  const steps = setup(fleet, agent);
  const next = steps.findIndex((s) => !s.done);
  return (
    <Page
      verdict={{
        tone: "run",
        label: `Setup · ${steps.filter((s) => s.done).length} of ${steps.length}`,
        title: "Let's run your first job",
        sub: "Connect a machine, then use its label in a GitHub Actions workflow.",
      }}
    >
      <div className="grid items-start gap-6 lg:grid-cols-[1.4fr_1fr]">
        <Section
          title="Setup"
          aside={
            <a
              className="text-[13px] text-dim hover:underline"
              href={guide}
              target="_blank"
              rel="noreferrer"
            >
              Getting started ↗
            </a>
          }
        >
          <ol aria-label="Setup" className="card divide-y divide-line">
            {steps.map((step, i) => (
              <li
                key={step.kind}
                className={`flex items-baseline gap-4 p-5 ${i === next ? "bg-ink/3" : ""}`}
              >
                <span
                  aria-hidden
                  className={`num shrink-0 text-[13px] ${step.done ? "text-ok" : i === next ? "text-run" : "text-faint"}`}
                >
                  {step.done ? "✓" : String(i + 1).padStart(2, "0")}
                </span>
                <div className="min-w-0">
                  <h3 className="font-medium">
                    {step.title}
                    <span className="sr-only">{step.done ? ", done" : ", to do"}</span>
                  </h3>
                  <p className="mt-1 text-[13px] text-dim">{step.detail}</p>
                  {step.kind === "machine" && i === next && (
                    <div className="mt-3">
                      {session?.admin ? (
                        <Button look="primary" onClick={() => addMachine(pool?.name)}>
                          Add a machine
                        </Button>
                      ) : (
                        <span className="text-dim">An admin can add a machine.</span>
                      )}
                    </div>
                  )}
                </div>
              </li>
            ))}
          </ol>
        </Section>
        <Section title="Workflow">
          <div className="card divide-y divide-line">
            <div className="flex items-center gap-4 px-5 py-4">
              <div className="w-1/3 max-w-[140px] shrink-0">
                <Chassis
                  online
                  expanded
                  slots={agent ? slots(fleet, agent) : [{ kind: "busy" }, { kind: "free" }]}
                />
              </div>
              <div className="min-w-0">
                <h3 className="font-medium">{agent?.name ?? "Example machine"}</h3>
                <p className="mt-1 text-[13px] text-dim">
                  {agent
                    ? "Connected and ready to receive jobs."
                    : "Each layer is a job slot. Here one is busy and one is free."}
                </p>
              </div>
            </div>
            {pool ? (
              <div className="flex flex-col gap-3 p-5">
                <label className="flex flex-wrap items-center justify-between gap-2 text-[13px]">
                  Workflow label
                  <select
                    className={`${inputClass} num max-w-full`}
                    value={pool.name}
                    onChange={(e) => setPicked(e.target.value)}
                  >
                    {fleet.pools.map((p) => (
                      <option key={p.name} value={p.name}>
                        {p.name}
                      </option>
                    ))}
                  </select>
                </label>
                <pre className="num overflow-auto rounded-md border border-line bg-ground p-4 text-[12.5px] leading-6">
                  <span className="text-faint">jobs:</span>
                  {"\n  test:\n    runs-on: "}
                  <span className="text-run">{pool.name}</span>
                </pre>
                <p className="text-[13px] text-dim">
                  Set <code>runs-on</code> on an existing job to send it to a matching {pool.arch}{" "}
                  machine.
                </p>
                {!agent && fleet.agents.some((a) => a.online) && (
                  <p className="text-[13px] text-attn">No online machine serves this label.</p>
                )}
              </div>
            ) : (
              <p className="p-5 text-dim">Add a label in pools.yaml to preview your workflow.</p>
            )}
          </div>
        </Section>
      </div>
    </Page>
  );
}
