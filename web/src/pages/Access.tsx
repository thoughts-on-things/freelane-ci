// Access answers: who got in, who was refused, and who changed which machines run jobs?

import { timestampMs } from "@bufbuild/protobuf/wkt";
import { ConnectError } from "@connectrpc/connect";
import { useCallback, useEffect, useState } from "react";
import { auditClient, sessionClient } from "../api";
import { clock } from "../fleet/derive";
import type { AuditEvent } from "../gen/freelane/v1/console_pb";
import { useLive } from "../live";
import { Button, buttonClass } from "../ui/atoms";
import { Modal } from "../ui/Modal";
import { Page, Section } from "../ui/Page";
import { Segmented } from "../ui/Segmented";

// What each action reads as, between its actor and its subject.
const said: Record<string, string> = {
  signed_in: "Signed in as",
  sign_in_refused: "Was refused: not a member of",
  signed_out: "Signed out",
  membership_lost: "Was signed out: no longer a member of",
  signed_out_everyone: "Signed everyone out, ending",
  enrollment_token_created: "Created a one-time token for machine",
  agent_enrolled: "Connected with a",
  agent_revoked: "Removed machine",
};

const filters = {
  All: () => true,
  "Sign-ins": (a: string) => a.startsWith("sign") || a === "membership_lost",
  Machines: (a: string) => a.startsWith("agent") || a.startsWith("enrollment"),
  Refused: (a: string) => alarming.has(a),
} as const;
type Filter = keyof typeof filters;

// Refusals and lost access are what an admin looks for.
const alarming = new Set(["sign_in_refused", "membership_lost"]);

const message = (error: unknown) => ConnectError.from(error).rawMessage;

const sameDay = (a: number, b: number) => new Date(a).toDateString() === new Date(b).toDateString();

// stamp is the time for today's events and the date for older ones.
const stamp = (t: number, now: number) =>
  sameDay(t, now) ? clock(t) : new Date(t).toISOString().slice(0, 10);

function useAudit(admin: boolean) {
  const [events, setEvents] = useState<AuditEvent[]>();
  const [next, setNext] = useState("");
  const [error, setError] = useState("");
  const load = useCallback((pageToken: string) => {
    auditClient.listAuditEvents({ pageToken }).then(
      (resp) => {
        setEvents((e) => [...(pageToken ? (e ?? []) : []), ...resp.events]);
        setNext(resp.nextPageToken);
      },
      (e) => setError(message(e)),
    );
  }, []);
  useEffect(() => {
    if (admin) load("");
  }, [admin, load]);
  return { events, error, more: next ? () => load(next) : undefined };
}

export function AccessPage() {
  const { session, now } = useLive();
  const admin = session?.admin ?? false;
  const { events, error, more } = useAudit(admin);
  const [filter, setFilter] = useState<Filter>("All");
  const [confirming, setConfirming] = useState(false);

  if (!admin) {
    return (
      <Page
        verdict={{
          tone: "ok",
          label: "Access",
          title: "Admins only",
          sub: "Only admins read who signed in and who changed machines.",
        }}
      />
    );
  }

  // Sessions belong to the dashboard only with GitHub sign-in; a proxy keeps its own.
  const canSignOut = Boolean(session?.signOutPath);
  const shown = events?.filter((e) => filters[filter](e.action));
  const refusedToday = (events ?? []).filter(
    (e) => alarming.has(e.action) && e.at && sameDay(timestampMs(e.at), now),
  ).length;

  return (
    <Page
      verdict={{
        tone: error || refusedToday ? "attn" : "ok",
        label: "Access",
        title: "Who got in, and what they changed",
        sub:
          error ||
          `Signed in as ${session?.login}, an admin. ${refusedToday ? `${refusedToday} refused today.` : "No one was refused today."}`,
      }}
    >
      <Section
        title="Activity"
        aside={
          <Segmented
            label="Show"
            options={Object.keys(filters) as Filter[]}
            value={filter}
            onChange={setFilter}
          />
        }
      >
        <div className="card overflow-x-auto">
          <table className="w-full min-w-[640px] border-separate border-spacing-0 text-left">
            <thead className="text-[12px] text-faint">
              <tr>
                <th scope="col" className="w-[22%] border-line border-b px-5 py-2.5 font-medium">
                  Who
                </th>
                <th scope="col" className="border-line border-b px-5 py-2.5 font-medium">
                  What happened
                </th>
                <th scope="col" className="w-[16%] border-line border-b px-5 py-2.5 font-medium">
                  From
                </th>
                <th
                  scope="col"
                  className="w-[12%] border-line border-b px-5 py-2.5 text-right font-medium"
                >
                  When
                </th>
              </tr>
            </thead>
            <tbody>
              {shown?.map((e) => {
                const warn = alarming.has(e.action);
                return (
                  <tr key={String(e.id)} className="[&:last-child>*]:border-b-0">
                    <th scope="row" className="border-ink/6 border-b px-5 py-3 font-medium">
                      <span className="flex items-center gap-3">
                        <span aria-hidden className={warn ? "text-attn" : "text-faint"}>
                          {warn ? "✕" : "•"}
                        </span>
                        {e.actor}
                      </span>
                    </th>
                    <td className={`border-ink/6 border-b px-5 py-3 ${warn ? "text-attn" : ""}`}>
                      {[said[e.action] ?? e.action, e.subject].filter(Boolean).join(" ")}
                    </td>
                    <td className="num border-ink/6 border-b px-5 py-3 text-[13px] text-faint">
                      {e.ip}
                    </td>
                    <td className="num border-ink/6 border-b px-5 py-3 text-right text-[13px] text-dim">
                      {e.at ? stamp(timestampMs(e.at), now) : ""}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
          {shown?.length === 0 && <p className="px-5 py-4 text-dim">Nothing here yet.</p>}
          {!events && !error && <p className="px-5 py-4 text-dim">Loading…</p>}
        </div>
        {more && (
          <div className="flex justify-center">
            <Button onClick={more}>Load older</Button>
          </div>
        )}
      </Section>

      {canSignOut && (
        <section
          aria-label="Sign everyone out"
          className="card flex animate-rise flex-wrap items-center gap-5 border-attn/25 px-6 py-5"
        >
          <div className="min-w-[260px] flex-1">
            <h2 className="font-medium">Sign everyone out</h2>
            <p className="text-[13px] text-dim">
              Ends every sign-in now, yours too. Use it if a laptop is lost or a session may have
              leaked.
            </p>
          </div>
          <button
            type="button"
            className={`${buttonClass()} border-attn/45 text-attn`}
            onClick={() => setConfirming(true)}
          >
            Sign everyone out…
          </button>
        </section>
      )}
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
    <Modal open={open} onOpenChange={onOpenChange} title="Sign everyone out?">
      <p className="text-dim">
        Every sign-in ends now, yours too. Everyone signs in again, and GitHub checks their
        membership as they do.
      </p>
      {error && <p className="text-attn">{error}</p>}
      <div className="flex justify-end gap-2">
        <button type="button" className={buttonClass()} onClick={() => onOpenChange(false)}>
          Keep everyone signed in
        </button>
        <button type="button" disabled={busy} className={buttonClass("primary")} onClick={signOut}>
          Sign everyone out
        </button>
      </div>
    </Modal>
  );
}
