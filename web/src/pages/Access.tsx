import { ConnectError } from "@connectrpc/connect";
import { useEffect, useState } from "react";
import { auditClient, sessionClient } from "../api";
import { ms } from "../fleet/derive";
import type { AuditEvent } from "../gen/freelane/v1/console_pb";
import { useLive } from "../live";
import { Button, buttonClass, Dot, inputClass } from "../ui/atoms";
import { Confirm } from "../ui/Modal";
import { Page, Section } from "../ui/Page";
import { Segmented } from "../ui/Segmented";

const said: Record<string, string> = {
  signed_in: "Signed in as",
  sign_in_refused: "Sign-in refused for",
  signed_out: "Signed out",
  membership_lost: "Lost access to",
  signed_out_everyone: "Signed everyone out, ending",
  enrollment_token_created: "Created a one-time token for machine",
  agent_enrolled: "Connected with a",
  agent_revoked: "Removed machine",
};

const refused = (a: string) => a === "sign_in_refused" || a === "membership_lost";
const filters = {
  All: () => true,
  "Sign-ins": (a: string) => a.startsWith("sign") || a === "membership_lost",
  Machines: (a: string) => a.startsWith("agent") || a.startsWith("enrollment"),
  Refused: refused,
};
type Filter = keyof typeof filters;
const when = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });
const description = (e: AuditEvent) =>
  [said[e.action] ?? e.action, e.subject].filter(Boolean).join(" ");

function Activity() {
  const [events, setEvents] = useState<AuditEvent[]>([]);
  const [request, setRequest] = useState({ pageToken: "" });
  const [next, setNext] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [filter, setFilter] = useState<Filter>("All");
  const [query, setQuery] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    setLoading(true);
    setError("");
    auditClient.listAuditEvents(request, { signal }).then(
      (resp) => {
        if (signal.aborted) return;
        setEvents((prev) => [...prev, ...resp.events]);
        setNext(resp.nextPageToken);
        setLoading(false);
      },
      (e) => {
        if (signal.aborted) return;
        setError(ConnectError.from(e).rawMessage);
        setLoading(false);
      },
    );
    return () => controller.abort();
  }, [request]);
  const today = new Date().setHours(0, 0, 0, 0);
  const refusedToday = events.filter((e) => refused(e.action) && (ms(e.at) ?? 0) >= today).length;
  const needle = query.trim().toLowerCase();
  const shown = events.filter(
    (e) =>
      filters[filter](e.action) &&
      (!needle || `${e.actor} ${description(e)} ${e.ip}`.toLowerCase().includes(needle)),
  );
  return (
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
      <div className="card divide-y divide-line">
        <div className="flex flex-wrap items-center justify-between gap-3 px-5 py-3">
          <input
            type="search"
            className={`${inputClass} w-full text-[13px] sm:w-[320px]`}
            placeholder="Search by actor, event or IP"
            aria-label="Search loaded activity"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <p className="num text-[12px] text-faint">
            {refusedToday > 0 && (
              <span className="mr-3 text-attn">{refusedToday} refused today</span>
            )}
            {shown.length} of {events.length} loaded
          </p>
        </div>
        <ol className="divide-y divide-line">
          {shown.map((e) => {
            const at = ms(e.at);
            return (
              <li
                key={e.id}
                className="grid gap-x-5 gap-y-1 px-5 py-4 text-[13px] md:grid-cols-[1fr_2fr_1fr_auto] md:items-center"
              >
                <span className="flex items-center gap-2 font-medium">
                  <Dot tone={refused(e.action) ? "attn" : "off"} />
                  {e.actor || "Unknown actor"}
                </span>
                <span className={refused(e.action) ? "text-attn" : "text-dim"}>
                  {description(e)}
                </span>
                <span className="num text-[12px] text-faint">{e.ip}</span>
                <time className="text-[12px] text-faint tabular-nums">
                  {at === undefined ? "" : when.format(at)}
                </time>
              </li>
            );
          })}
        </ol>
        {error && (
          <p role="alert" className="p-5 text-attn">
            Couldn't load activity. {error}
          </p>
        )}
        {loading ? (
          <p className="p-5 text-dim">Loading activity…</p>
        ) : (
          !error &&
          !shown.length && (
            <p className="p-5 text-dim">
              {events.length ? "No matching events in the loaded activity." : "No events yet."}
            </p>
          )
        )}
        {(next || error) && !loading && (
          <div className="flex justify-center p-3">
            <Button onClick={() => setRequest({ pageToken: next })}>
              {error ? "Retry" : "Load older"}
            </Button>
          </div>
        )}
      </div>
    </Section>
  );
}

export function AccessPage() {
  const { session } = useLive();
  const [confirming, setConfirming] = useState(false);
  if (!session?.admin)
    return (
      <Page
        verdict={{
          tone: "ok",
          label: "Access",
          title: "Admins only",
          sub: "Only admins can view account and machine activity.",
        }}
      />
    );
  return (
    <Page
      verdict={{
        tone: "ok",
        label: "Admin",
        title: "Access & activity",
        sub: `Signed in as ${session.login}. Review sign-ins, enrollment and machine changes.`,
      }}
    >
      <Activity />
      {session.signOutPath && (
        <section
          aria-label="Sign everyone out"
          className="card flex flex-wrap items-center justify-between gap-4 p-5"
        >
          <div>
            <h2 className="font-medium">GitHub sessions</h2>
            <p className="mt-1 text-[13px] text-dim">
              End all dashboard sessions, including your own.
            </p>
          </div>
          <button type="button" className={buttonClass()} onClick={() => setConfirming(true)}>
            Sign everyone out…
          </button>
          {confirming && (
            <Confirm
              title="Sign everyone out?"
              action="Sign everyone out"
              onClose={() => setConfirming(false)}
              onConfirm={async () => {
                await sessionClient.signOutEveryone({});
                window.location.assign("/");
              }}
            >
              Everyone will need to sign in again. GitHub will check their membership when they
              return.
            </Confirm>
          )}
        </section>
      )}
    </Page>
  );
}
