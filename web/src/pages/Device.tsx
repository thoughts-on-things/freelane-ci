// Approving a computer that ran freelane-agent up. The person types the code their own terminal
// shows: no link carries it, so no one can send a link that makes a stranger's computer theirs.

import { timestampMs } from "@bufbuild/protobuf/wkt";
import { ConnectError } from "@connectrpc/connect";
import { type FormEvent, useState } from "react";
import { agentsClient } from "../api";
import { clock } from "../fleet/derive";
import type { GetDeviceLoginResponse } from "../gen/freelane/v1/console_pb";
import { Button, buttonClass, inputClass } from "../ui/atoms";
import { Page } from "../ui/Page";

const systems: Record<string, string> = { darwin: "macOS", linux: "Linux", windows: "Windows" };

type State =
  | { kind: "entering"; error?: string }
  | { kind: "pending"; code: string; login: GetDeviceLoginResponse }
  | { kind: "approved"; host: string };

export function DevicePage() {
  const [typed, setTyped] = useState("");
  const [state, setState] = useState<State>({ kind: "entering" });
  const [busy, setBusy] = useState(false);

  async function lookUp(event: FormEvent) {
    event.preventDefault();
    const code = typed.trim().toUpperCase();
    if (!code || busy) return;
    setBusy(true);
    try {
      const login = await agentsClient.getDeviceLogin({ userCode: code });
      setState({ kind: "pending", code, login });
    } catch (e) {
      setState({ kind: "entering", error: ConnectError.from(e).rawMessage });
    } finally {
      setBusy(false);
    }
  }

  async function approve(code: string, host: string) {
    if (busy) return;
    setBusy(true);
    try {
      await agentsClient.approveDeviceLogin({ userCode: code });
      setState({ kind: "approved", host });
    } catch (e) {
      setState({ kind: "entering", error: ConnectError.from(e).rawMessage });
    } finally {
      setBusy(false);
    }
  }

  if (state.kind === "approved") {
    return (
      <Page
        verdict={{
          tone: "ok",
          label: "Connected",
          title: `${state.host} is your workstation`,
          sub: "Your terminal carries on setting it up. It shows up on Machines once it's online, and runs only your jobs.",
        }}
        actions={<Button to="/machines">Go to Machines</Button>}
      />
    );
  }
  if (state.kind === "entering") {
    return (
      <Page
        verdict={{
          tone: state.error ? "attn" : "run",
          label: "Connect a computer",
          title: "Enter the code from your terminal",
          sub:
            state.error ??
            "freelane-agent up shows it on the computer you're connecting. Never enter a code someone sent you.",
        }}
      >
        <form onSubmit={lookUp} className="card flex max-w-[420px] gap-3 p-5">
          <input
            aria-label="Code"
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            placeholder="BCDF-GHJK"
            autoComplete="off"
            className={`${inputClass} num flex-1 uppercase`}
          />
          <button type="submit" disabled={busy} className={buttonClass("primary")}>
            Continue
          </button>
        </form>
      </Page>
    );
  }
  const { code, login } = state;
  return (
    <Page
      verdict={{
        tone: "run",
        label: "Connect a computer",
        title: `Make ${login.host} your workstation?`,
        sub: "It will run your own jobs, with their secrets. Approve only the computer in front of you.",
      }}
    >
      <section className="card max-w-[520px] divide-y divide-line text-[13px]">
        <p className="num px-5 py-5 text-center font-medium text-[28px] tracking-[0.12em]">
          {code}
        </p>
        <dl className="grid grid-cols-[120px_1fr] gap-y-2 px-5 py-4">
          <dt className="text-dim">Computer</dt>
          <dd>{login.host}</dd>
          <dt className="text-dim">System</dt>
          <dd>
            {systems[login.os] ?? login.os} · {login.arch}
          </dd>
          <dt className="text-dim">Code expires</dt>
          <dd>{clock(login.expiresAt ? timestampMs(login.expiresAt) : undefined)}</dd>
        </dl>
        <div className="flex gap-3 px-5 py-4">
          <button
            type="button"
            disabled={busy}
            onClick={() => approve(code, login.host)}
            className={buttonClass("primary")}
          >
            {busy ? "Approving…" : "Approve"}
          </button>
          <button
            type="button"
            onClick={() => setState({ kind: "entering" })}
            className={buttonClass()}
          >
            Not mine
          </button>
        </div>
      </section>
    </Page>
  );
}
