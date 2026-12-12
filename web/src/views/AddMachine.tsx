// Adding a machine: pick its labels, name and size it, run one command on it, watch it connect.

import { timestampMs } from "@bufbuild/protobuf/wkt";
import { ConnectError } from "@connectrpc/connect";
import { type FormEvent, useState } from "react";
import { agentsClient } from "../api";
import { agentCommand, clock, count, poolArch, poolResources } from "../fleet/derive";
import { useLive } from "../live";
import { Button, buttonClass, inputClass } from "../ui/atoms";
import { Sheet } from "../ui/Modal";
import { bladeLimit, Chassis } from "./Chassis";

// The control plane checks names too; this only explains the rule early.
const agentName = /^[a-z0-9][a-z0-9-]{0,62}$/;
const agentExample =
  "https://github.com/thoughts-on-things/freelane-ci/blob/main/examples/self-hosted/agent.yml";

export function AddMachine({
  pool,
  onClose,
}: {
  // The label to start with, such as one with jobs waiting.
  pool?: string;
  onClose: () => void;
}) {
  const { fleet } = useLive();
  // The app mounts the sheet afresh each time it opens, so it starts empty.
  const [picked, setPicked] = useState<string[]>(() =>
    pool ? [pool] : fleet.pools.slice(0, 1).map((p) => p.name),
  );
  const [name, setName] = useState("");
  const [size, setSize] = useState("2");
  const slots = Number(size);
  const validSize = Number.isInteger(slots) && slots >= 1 && slots <= 256;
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
  const sizes = fleet.pools.filter((p) => picked.includes(p.name)).map(poolResources);
  const cpus = Math.max(0, ...sizes.map((p) => p.cpu));
  const memory = Math.max(0, ...sizes.map((p) => p.memory));
  const connected = created && fleet.agents.find((a) => a.name === created.name && a.online);

  function toggle(name: string) {
    setPicked((p) => (p.includes(name) ? p.filter((n) => n !== name) : [...p, name]));
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || created || !validSize) return;
    if (
      !picked.length ||
      picked.length !== sizes.length ||
      poolArch(fleet.pools, picked).length !== 1
    ) {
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

  async function copy() {
    if (!created) return;
    try {
      await navigator.clipboard.writeText(created.command);
      setCopied(true);
      setError("");
    } catch {
      setError("Clipboard unavailable. Select the command and copy it manually.");
    }
  }

  return (
    <Sheet
      onClose={onClose}
      title="Add a machine"
      description="Run the Freelane agent on a Linux host with Docker. The agent connects outbound."
    >
      <div className="card flex items-center gap-4 px-5 py-3">
        <div className="w-[30%] max-w-[114px] shrink-0">
          <Chassis
            online
            expanded
            slots={Array.from({ length: validSize ? Math.min(slots, bladeLimit) : 0 }, () => ({
              kind: "free",
            }))}
          />
        </div>
        <div className="min-w-0">
          <h3 className="font-medium text-[16px]">{name || "New machine"}</h3>
          <p className="mt-1 text-[13px] text-dim">
            {[arch, validSize ? count(slots, "slot") : "Choose 1–256 slots"]
              .filter(Boolean)
              .join(" · ")}
          </p>
          {validSize && (cpus > 0 || memory > 0) && (
            <p className="mt-1 text-[12px] text-faint">
              {[cpus && `${cpus * slots} CPU`, memory && `${memory * slots} GiB`]
                .filter(Boolean)
                .join(" · ")}{" "}
              at full capacity
            </p>
          )}
        </div>
      </div>
      {created ? (
        <section aria-label="Run this on the machine" className="flex flex-col gap-4">
          <h3 className="font-medium">Run this on the machine</h3>
          <pre className="num overflow-x-auto rounded-md border border-line bg-ground p-4 text-[12px] leading-6">
            {created.command}
          </pre>
          {created.missing && <p className="text-[13px] text-attn">{created.missing}</p>}
          <div className="flex flex-wrap items-center gap-3">
            <Button look="primary" onClick={copy}>
              {copied ? "Copied" : "Copy command"}
            </Button>
            <p className="text-[12px] text-dim">
              Single-use token · Expires at {clock(created.expires)}
            </p>
          </div>
          <p className="text-[13px] text-dim">
            Keep this command private. The token won't be shown again. For Docker builds and
            caching, use the{" "}
            <a
              className="text-run hover:underline"
              href={agentExample}
              target="_blank"
              rel="noreferrer"
            >
              Compose file
            </a>
            .
          </p>
          <p
            role="status"
            className={`border-line border-t pt-4 ${connected ? "text-ok" : "text-dim"}`}
          >
            {connected ? `${created.name} is connected` : `Waiting for ${created.name} to connect…`}
          </p>
        </section>
      ) : (
        <form onSubmit={submit}>
          <fieldset disabled={busy} className="flex min-w-0 flex-col gap-6">
            <div className="grid grid-cols-[minmax(0,1fr)_102px] gap-3">
              <label className="flex min-w-0 flex-col gap-2 text-[13px] text-dim">
                Name
                <input
                  value={name}
                  onChange={(e) => setName(e.target.value.trim())}
                  placeholder="homelab"
                  className={inputClass}
                />
              </label>
              <label className="flex min-w-0 flex-col gap-2 text-[13px] text-dim">
                Jobs at once
                <input
                  type="number"
                  min={1}
                  max={256}
                  required
                  value={size}
                  onChange={(e) => setSize(e.target.value)}
                  className={`${inputClass} num`}
                />
              </label>
            </div>
            <fieldset className="min-w-0">
              <legend className="mb-2 text-[13px] text-dim">Labels</legend>
              <div className="card divide-y divide-line">
                {fleet.pools.map((p) => (
                  <label
                    key={p.name}
                    className="flex cursor-pointer items-center gap-3 px-4 py-3 text-[13px] hover:bg-ink/3 has-disabled:cursor-not-allowed has-disabled:opacity-50"
                  >
                    <input
                      type="checkbox"
                      checked={picked.includes(p.name)}
                      disabled={arch !== undefined && p.arch !== arch}
                      onChange={() => toggle(p.name)}
                      className="size-4 shrink-0 accent-run"
                    />
                    <span className="num">{p.name}</span>
                    <span className="ml-auto shrink-0 text-[12px] text-faint">
                      {p.arch}
                      {p.waiting ? ` · ${p.waiting} waiting` : ""}
                    </span>
                  </label>
                ))}
                {!fleet.pools.length && (
                  <p className="p-4 text-dim">Define a label in pools.yaml first.</p>
                )}
              </div>
              <p className="mt-2 text-[12px] text-faint">
                Choose labels of the same architecture. Deselect all to switch architectures.
              </p>
            </fieldset>
            <div className="flex justify-end border-line border-t pt-5">
              <button
                type="submit"
                disabled={!fleet.pools.length}
                className={buttonClass("primary")}
              >
                {busy ? "Creating…" : "Create its command"}
              </button>
            </div>
          </fieldset>
        </form>
      )}
      {error && (
        <p role="alert" className="text-[13px] text-attn">
          {error}
        </p>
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
