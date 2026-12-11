// Access answers: who signed in, and who changed which machines run jobs?

import { timestampMs } from "@bufbuild/protobuf/wkt";
import { ConnectError } from "@connectrpc/connect";
import { useEffect, useState } from "react";
import { auditClient, sessionClient } from "../api";
import type { AuditEvent } from "../gen/freelane/v1/console_pb";
import { useLive } from "../live";
import { Action, buttonClass } from "../ui/atoms";
import { FactRow, HeaderRow } from "../ui/FactRow";
import type { Key } from "../ui/keys";
import { Modal } from "../ui/Modal";
import { Page } from "../ui/Page";
import { Panel, Quiet } from "../ui/Panel";
import { clock } from "./rows";

// What each action reads as, between its actor and its subject.
const said: Record<string, string> = {
  signed_in: "signed in as",
  sign_in_refused: "was refused, not in",
  signed_out: "signed out",
  membership_lost: "was signed out, no longer in",
  signed_out_everyone: "signed everyone out,",
  enrollment_token_created: "created an enrollment token for",
  agent_enrolled: "enrolled with a",
  agent_revoked: "revoked",
};

// Refusals and lost access are what an admin looks for.
const alarming = new Set(["sign_in_refused", "membership_lost"]);

const message = (error: unknown) => ConnectError.from(error).rawMessage;

// stamp is the time for today's events and the date for older ones.
function stamp(t: number, now: number): string {
  const day = (ms: number) => new Date(ms).toDateString();
  return day(t) === day(now) ? clock(t) : new Date(t).toISOString().slice(0, 10);
}

export function AccessPage() {
  const { session, now } = useLive();
  const admin = session?.admin ?? false;
  const [events, setEvents] = useState<AuditEvent[]>();
  const [error, setError] = useState("");
  const [confirming, setConfirming] = useState(false);

  useEffect(() => {
    if (!admin) return;
    let current = true;
    auditClient.listAuditEvents({}).then(
      (resp) => current && setEvents(resp.events),
      (e) => current && setError(message(e)),
    );
    return () => {
      current = false;
    };
  }, [admin]);

  if (!admin) {
    return (
      <Page
        mode="access"
        verdict={{ tone: "ok", title: "admins only", tail: ".", sub: "press 1 for now." }}
      />
    );
  }

  // Sessions belong to the dashboard only with GitHub sign-in; a proxy keeps its own.
  const canSignOut = Boolean(session?.signOutPath);
  const keys: Key[] = canSignOut
    ? [{ keys: ["x"], label: "sign out everyone", run: () => setConfirming(true) }]
    : [];

  return (
    <Page
      mode="access"
      verdict={{
        tone: error ? "attn" : "ok",
        title: "who did what",
        tail: ".",
        sub: error || "sign-ins, enrollments and revocations, newest first.",
      }}
      keys={keys}
      actions={
        canSignOut && (
          <Action hotkey="x" onClick={() => setConfirming(true)}>
            sign out everyone
          </Action>
        )
      }
    >
      <Panel title="audit log" meta={events ? `${events.length} latest` : undefined}>
        {events && events.length > 0 && <HeaderRow label="who" note="did" value="when" />}
        {events?.map((e) => (
          <FactRow
            key={String(e.id)}
            label={e.actor}
            mark={
              alarming.has(e.action) ? (
                <span className="text-attn">✗</span>
              ) : (
                <span className="text-dim">·</span>
              )
            }
            note={[said[e.action] ?? e.action, e.subject, e.ip && `from ${e.ip}`]
              .filter(Boolean)
              .join(" ")}
            tone={alarming.has(e.action) ? "attn" : "plain"}
            value={e.at ? stamp(timestampMs(e.at), now) : ""}
          />
        ))}
        {events?.length === 0 && <Quiet>nothing yet.</Quiet>}
        {!events && !error && <Quiet>loading…</Quiet>}
      </Panel>
      <SignOutEveryoneDialog open={confirming} onOpenChange={setConfirming} />
    </Page>
  );
}

function SignOutEveryoneDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function signOut() {
    setBusy(true);
    try {
      await sessionClient.signOutEveryone({});
      // Your own sign-in ended too.
      window.location.assign("/");
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }

  return (
    <Modal open={open} onOpenChange={onOpenChange} title="sign out everyone">
      <p className="text-dim">
        every sign-in ends now, yours too. everyone signs in again, and GitHub checks their
        membership as they do.
      </p>
      {error && <p className="text-attn">{error}</p>}
      <div className="flex justify-end gap-2">
        <button type="button" className={buttonClass()} onClick={() => onOpenChange(false)}>
          keep
        </button>
        <button type="button" disabled={busy} className={buttonClass(true)} onClick={signOut}>
          sign out everyone
        </button>
      </div>
    </Modal>
  );
}
