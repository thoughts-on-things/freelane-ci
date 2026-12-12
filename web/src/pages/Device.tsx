// Approving a computer that ran freelane-agent up: check its code matches, and it becomes your
// workstation.

import { timestampMs } from "@bufbuild/protobuf/wkt";
import { ConnectError } from "@connectrpc/connect";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { type FormEvent, useEffect, useState } from "react";
import { agentsClient } from "../api";
import { clock } from "../fleet/derive";
import type { GetDeviceLoginResponse } from "../gen/freelane/v1/console_pb";
import { Button, buttonClass, inputClass } from "../ui/atoms";
import { Page } from "../ui/Page";

const systems: Record<string, string> = { darwin: "macOS", linux: "Linux", windows: "Windows" };

type State =
  | { kind: "loading" }
  | { kind: "pending"; login: GetDeviceLoginResponse }
  | { kind: "approved"; host: string }
  | { kind: "error"; message: string };

export function DevicePage() {
  const { code } = useSearch({ from: "/device" });
  const navigate = useNavigate();
  const [typed, setTyped] = useState("");
  const [state, setState] = useState<State>({ kind: "loading" });
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!code) return;
    setState({ kind: "loading" });
    agentsClient.getDeviceLogin({ userCode: code }).then(
      (login) => setState({ kind: "pending", login }),
      (e) => setState({ kind: "error", message: ConnectError.from(e).rawMessage }),
    );
  }, [code]);

  function lookUp(event: FormEvent) {
    event.preventDefault();
    if (typed.trim()) navigate({ to: "/device", search: { code: typed.trim() } });
  }

  async function approve(host: string) {
    if (!code || busy) return;
    setBusy(true);
    try {
      await agentsClient.approveDeviceLogin({ userCode: code });
      setState({ kind: "approved", host });
    } catch (e) {
      setState({ kind: "error", message: ConnectError.from(e).rawMessage });
    } finally {
      setBusy(false);
    }
  }

  if (!code) {
    return (
      <Page
        verdict={{
          tone: "run",
          label: "Connect a computer",
          title: "Enter the code from your terminal",
          sub: "freelane-agent up shows it while it waits for you.",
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
          <button type="submit" className={buttonClass("primary")}>
            Continue
          </button>
        </form>
      </Page>
    );
  }

  switch (state.kind) {
    case "loading":
      return (
        <Page
          verdict={{ tone: "run", label: "Connect a computer", title: "Looking up…", sub: "" }}
        />
      );
    case "error":
      return (
        <Page
          verdict={{
            tone: "attn",
            label: "Connect a computer",
            title: "Can't connect it",
            sub: state.message,
          }}
          actions={<Button to="/device">Enter another code</Button>}
        />
      );
    case "approved":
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
  const { login } = state;
  return (
    <Page
      verdict={{
        tone: "run",
        label: "Connect a computer",
        title: `Make ${login.host} your workstation?`,
        sub: "It will run your own jobs, and only yours. Approve only if your terminal shows this code.",
      }}
    >
      <section className="card max-w-[520px] divide-y divide-line text-[13px]">
        <p className="num px-5 py-5 text-center font-medium text-[28px] tracking-[0.12em]">
          {code.toUpperCase()}
        </p>
        <dl className="grid grid-cols-[120px_1fr] gap-y-2 px-5 py-4">
          <dt className="text-dim">Computer</dt>
          <dd>{login.host}</dd>
          <dt className="text-dim">System</dt>
          <dd>
            {systems[login.os] ?? login.os} · {login.arch}
          </dd>
          <dt className="text-dim">Connecting from</dt>
          <dd className="num">{login.ip || "unknown"}</dd>
          <dt className="text-dim">Code expires</dt>
          <dd>{clock(login.expiresAt ? timestampMs(login.expiresAt) : undefined)}</dd>
        </dl>
        <div className="flex gap-3 px-5 py-4">
          <button
            type="button"
            disabled={busy}
            onClick={() => approve(login.host)}
            className={buttonClass("primary")}
          >
            {busy ? "Approving…" : "Approve"}
          </button>
          <Button to="/">Not mine</Button>
        </div>
      </section>
    </Page>
  );
}
