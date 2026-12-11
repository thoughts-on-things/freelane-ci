// Adding a machine: pick its labels, name and size it, run one command on it, watch it connect.

import { timestampMs } from "@bufbuild/protobuf/wkt";
import { ConnectError } from "@connectrpc/connect";
import { type FormEvent, useState } from "react";
import { agentsClient } from "../api";
import { agentCommand, clock, poolArch } from "../fleet/derive";
import { useLive } from "../live";
import { buttonClass, inputClass } from "../ui/atoms";
import { Sheet } from "../ui/Modal";

// The control plane checks names too; this only explains the rule early.
const agentName = /^[a-z0-9][a-z0-9-]{0,62}$/;
const agentExample =
  "https://github.com/thoughts-on-things/freelane-ci/blob/main/examples/self-hosted/agent.yml";

function Step({ n, title, children }: { n: number; title: string; children: React.ReactNode }) {
  return (
    <section aria-label={title} className="flex flex-col gap-3">
      <h3 className="flex items-center gap-2.5 font-medium">
        <span className="num grid size-[22px] place-items-center rounded-full bg-ink/8 text-[11.5px] text-dim">
          {n}
        </span>
        {title}
      </h3>
      {children}
    </section>
  );
}

const gib = (bytes: bigint) => Number(bytes) / 2 ** 30;

export function AddMachine({
  pool,
  open,
  onOpenChange,
}: {
  // The label to start with, such as one with jobs waiting.
  pool?: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { fleet } = useLive();
  // The app mounts the sheet afresh each time it opens, so it starts empty.
  const [picked, setPicked] = useState<string[]>(() =>
    pool ? [pool] : fleet.pools.slice(0, 1).map((p) => p.name),
  );
  const [name, setName] = useState("");
  const [slots, setSlots] = useState(2);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [created, setCreated] = useState<{
    command: string;
    expires: number;
    name: string;
    missing: string;
  }>();
  const [copied, setCopied] = useState(false);

  const arch = poolArch(fleet.pools, picked)[0];
  const sizes = fleet.pools.filter((p) => picked.includes(p.name));
  const cpus = Math.max(0, ...sizes.map((p) => Number(p.nanoCpus) / 1e9));
  const memory = Math.max(0, ...sizes.map((p) => gib(p.memoryBytes)));
  const connected = created && fleet.agents.find((a) => a.name === created.name && a.online);

  function toggle(name: string) {
    setPicked((p) => (p.includes(name) ? p.filter((n) => n !== name) : [...p, name]));
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (picked.length === 0) {
      setError("Pick at least one label for it to run.");
      return;
    }
    if (!agentName.test(name)) {
      setError("Use lowercase letters, digits and dashes, starting with a letter or digit.");
      return;
    }
    setBusy(true);
    try {
      const resp = await agentsClient.createEnrollmentToken({ name });
      setCreated({
        name,
        missing: placeholderHint(resp.serverUrl, resp.agentImage),
        expires: resp.expiresAt ? timestampMs(resp.expiresAt) : 0,
        command: agentCommand({
          serverUrl: resp.serverUrl,
          token: resp.token,
          pools: picked,
          slots,
          image: resp.agentImage,
        }),
      });
      setError("");
    } catch (e) {
      setError(ConnectError.from(e).rawMessage);
    } finally {
      setBusy(false);
    }
  }

  return (
    <Sheet
      open={open}
      onOpenChange={onOpenChange}
      title="Add a machine"
      description="Any Linux computer with Docker: a homelab box, a Raspberry Pi, a cloud VM. It only dials out."
    >
      <form onSubmit={submit} className="flex flex-col gap-7">
        <Step n={1} title="Which jobs will it run?">
          <fieldset className="flex flex-col gap-2" disabled={Boolean(created)}>
            <legend className="sr-only">Labels</legend>
            {fleet.pools.map((p) => {
              const on = picked.includes(p.name);
              const other = arch !== undefined && p.arch !== arch;
              return (
                <label
                  key={p.name}
                  className={`flex cursor-pointer items-center gap-3 rounded-[10px] border px-3.5 py-3 transition-colors has-disabled:cursor-not-allowed has-disabled:opacity-45 ${on ? "border-run/45 bg-run/7" : "border-ink/10 hover:border-ink/20"}`}
                >
                  <input
                    type="checkbox"
                    checked={on}
                    disabled={other}
                    onChange={() => toggle(p.name)}
                    className="size-4 accent-[var(--color-run)]"
                  />
                  <span className="num text-[14px]">{p.name}</span>
                  <span className="ml-auto text-[12.5px] text-faint">
                    {p.arch}
                    {p.waiting ? ` · ${p.waiting} waiting` : ""}
                  </span>
                </label>
              );
            })}
          </fieldset>
          <p className="text-[12.5px] text-faint">
            {arch
              ? `A machine runs labels of one architecture. This one must be ${arch}.`
              : "Pick the labels this machine runs."}
          </p>
        </Step>

        <Step n={2} title="Name and size">
          <div className="grid grid-cols-[minmax(0,1fr)_140px] gap-3.5">
            <label className="flex flex-col gap-1.5 text-[13px] text-dim">
              Name
              <input
                value={name}
                disabled={Boolean(created)}
                onChange={(e) => setName(e.target.value.trim())}
                placeholder="homelab"
                className={inputClass}
              />
            </label>
            <label className="flex flex-col gap-1.5 text-[13px] text-dim">
              Jobs at once
              <input
                type="number"
                min={1}
                max={256}
                value={slots}
                disabled={Boolean(created)}
                onChange={(e) => setSlots(Math.max(1, Number(e.target.value) || 1))}
                className={`${inputClass} num`}
              />
            </label>
          </div>
          {cpus > 0 && (
            <p className="text-[12.5px] text-faint">
              Each job gets {cpus} CPU and {memory} GB, so {slots} at once needs {cpus * slots} CPU
              and {memory * slots} GB free.
            </p>
          )}
          {error && <p className="text-[13px] text-attn">{error}</p>}
          {!created && (
            <div>
              <button type="submit" disabled={busy} className={buttonClass("primary")}>
                Create its command
              </button>
            </div>
          )}
        </Step>
      </form>

      {created && (
        <Step n={3} title="Run this on the machine">
          <pre className="num overflow-x-auto whitespace-pre rounded-[11px] border border-ink/10 bg-ground px-4 py-3.5 text-[12.5px] text-ink/85 leading-[1.75]">
            {created.command}
          </pre>
          <div className="flex flex-wrap items-center gap-3">
            <button
              type="button"
              className={buttonClass("primary")}
              onClick={() =>
                navigator.clipboard.writeText(created.command).then(() => setCopied(true))
              }
            >
              {copied ? "Copied" : "Copy command"}
            </button>
            <span className="text-[12.5px] text-faint">
              The token works once, until {clock(created.expires)}. It isn't shown again.
            </span>
          </div>
          {created.missing && <p className="text-[12.5px] text-attn">{created.missing}</p>}
          <p className="text-[12.5px] text-faint">
            For Docker builds and the Actions cache, run it with{" "}
            <a
              className="text-run hover:underline"
              href={agentExample}
              target="_blank"
              rel="noreferrer"
            >
              the Compose file
            </a>{" "}
            instead.
          </p>
          <div
            role="status"
            className={`flex items-center gap-3.5 rounded-xl border px-4 py-3.5 ${connected ? "border-ok/35 bg-ok/6" : "border-run/30 bg-run/6"}`}
          >
            {connected ? (
              <span aria-hidden className="text-ok">
                ✓
              </span>
            ) : (
              <span
                aria-hidden
                className="size-4 shrink-0 animate-spin rounded-full border-2 border-run/25 border-t-run"
              />
            )}
            <div>
              <div className="font-medium">
                {connected
                  ? `${created.name} is connected`
                  : `Waiting for ${created.name} to connect…`}
              </div>
              <div className="text-[12.5px] text-dim">
                {connected
                  ? "It takes jobs for its labels from now on."
                  : "This updates by itself as soon as it does."}
              </div>
            </div>
          </div>
        </Step>
      )}
    </Sheet>
  );
}

function placeholderHint(serverUrl: string, image: string): string {
  if (!serverUrl && !image) {
    return "Fill in the agent address and image version. Set FREELANE_AGENT_URL on the control plane to fill the address in.";
  }
  if (!serverUrl) {
    return "Fill in the address machines dial. Set FREELANE_AGENT_URL on the control plane to fill it in.";
  }
  if (!image) {
    return "Fill in the agent image version: this control plane is a development build.";
  }
  return "";
}
