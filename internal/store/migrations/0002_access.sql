-- Sessions now carry the user's role and when their membership was last
-- confirmed with GitHub. Existing sessions have neither, so everyone signs in
-- again.
DELETE FROM sessions;
ALTER TABLE sessions
  ADD COLUMN admin      boolean NOT NULL,
  ADD COLUMN checked_at timestamptz NOT NULL;

-- Who signed in or out, and who enrolled or revoked agents. Kept as long as jobs.
CREATE TABLE audit_events (
  id      bigserial PRIMARY KEY,
  at      timestamptz NOT NULL,
  actor   text NOT NULL,
  action  text NOT NULL,
  subject text NOT NULL DEFAULT '',
  ip      text NOT NULL DEFAULT ''
);
CREATE INDEX audit_events_at ON audit_events (at);
