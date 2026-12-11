// Enrolling and revoking agents: the only writes the dashboard makes.

import { timestampMs } from "@bufbuild/protobuf/wkt";
import { ConnectError } from "@connectrpc/connect";
import { type FormEvent, useState } from "react";
import { agentsClient } from "../api";
import type { Agent } from "../gen/freelane/v1/fleet_pb";
import { buttonClass } from "../ui/atoms";
import { Modal } from "../ui/Modal";
import { clock } from "./rows";

// The control plane checks names too; this only explains the rule early.
const agentName = /^[a-z0-9][a-z0-9-]{0,62}$/;

const message = (error: unknown) => ConnectError.from(error).rawMessage;

export function EnrollDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const [name, setName] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [token, setToken] = useState<{ value: string; expires: number }>();
  const [copied, setCopied] = useState(false);

  const change = (next: boolean) => {
    setName("");
    setError("");
    setToken(undefined);
    setCopied(false);
    onOpenChange(next);
  };

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!agentName.test(name)) {
      setError("use lowercase letters, digits and dashes, starting with a letter or digit.");
      return;
    }
    setBusy(true);
    try {
      const resp = await agentsClient.createEnrollmentToken({ name });
      setToken({ value: resp.token, expires: resp.expiresAt ? timestampMs(resp.expiresAt) : 0 });
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }

  const line = token ? `FREELANE_ENROLLMENT_TOKEN=${token.value}` : "";
  return (
    <Modal open={open} onOpenChange={change} title="enroll an agent">
      {token ? (
        <>
          <p className="text-dim">
            set this on the agent named {name}. it works once, until {clock(token.expires)}, and is
            not shown again.
          </p>
          <code className="frame block break-all rounded-[4px] border-ink/15 px-3 py-2">
            {line}
          </code>
          <div className="flex justify-end gap-2">
            <button
              type="button"
              className={buttonClass()}
              onClick={() => navigator.clipboard.writeText(line).then(() => setCopied(true))}
            >
              {copied ? "copied" : "copy"}
            </button>
            <button type="button" className={buttonClass(true)} onClick={() => change(false)}>
              done
            </button>
          </div>
        </>
      ) : (
        <form onSubmit={submit} className="flex flex-col gap-3">
          <label className="flex flex-col gap-1.5 text-dim">
            name
            <input
              // biome-ignore lint/a11y/noAutofocus: the dialog exists to type this one field
              autoFocus
              value={name}
              onChange={(e) => setName(e.target.value.trim())}
              placeholder="homelab"
              className="frame rounded-[4px] border-ink/15 bg-transparent px-3 py-1.5 text-ink outline-none placeholder:text-ink/30 focus:border-run"
            />
          </label>
          {error && <p className="text-attn">{error}</p>}
          <div className="flex justify-end">
            <button type="submit" disabled={busy} className={buttonClass(true)}>
              create token
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}

export function RevokeDialog({ agent, onClose }: { agent?: Agent; onClose: () => void }) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const close = () => {
    setError("");
    onClose();
  };

  async function revoke() {
    if (!agent) return;
    setBusy(true);
    try {
      await agentsClient.revokeAgent({ id: agent.id });
      close();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal
      open={agent !== undefined}
      onOpenChange={(open) => !open && close()}
      title={`revoke ${agent?.name ?? ""}`}
    >
      <p className="text-dim">
        its credential stops working at once and the control plane forgets its runners. to bring the
        machine back, enroll it again.
      </p>
      {error && <p className="text-attn">{error}</p>}
      <div className="flex justify-end gap-2">
        <button type="button" className={buttonClass()} onClick={close}>
          keep
        </button>
        <button type="button" disabled={busy} className={buttonClass(true)} onClick={revoke}>
          revoke
        </button>
      </div>
    </Modal>
  );
}
