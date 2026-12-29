-- Workstations: people's own machines, which run only their owner's jobs in
-- one guest per job. Each owner gets a pool per platform their machines offer.
ALTER TABLE pools
  -- The GitHub login whose workstations run the pool; '' for pools from the pools file.
  ADD COLUMN owner      text NOT NULL DEFAULT '',
  ADD COLUMN os         text NOT NULL DEFAULT 'linux',
  ADD COLUMN os_version text NOT NULL DEFAULT '';
CREATE INDEX pools_owner ON pools (owner) WHERE owner <> '';

ALTER TABLE agents
  -- The GitHub login who approved the workstation; '' for servers.
  ADD COLUMN owner        text NOT NULL DEFAULT '',
  -- Runners each pool may have at once on the agent, for workstations whose
  -- guests have their own limits, such as two macOS VMs.
  ADD COLUMN pool_slots   jsonb NOT NULL DEFAULT '{}',
  -- Why the workstation last said it takes no new jobs; '' when it does.
  ADD COLUMN away         text NOT NULL DEFAULT '',
  ADD COLUMN paused_until timestamptz;

-- A workstation asking to join. The machine holds the device code, the owner
-- approves the user code in the dashboard, and the machine then trades the
-- device code for its credential.
CREATE TABLE device_logins (
  device_hash bytea PRIMARY KEY,
  user_code   text NOT NULL UNIQUE,
  host        text NOT NULL,
  os          text NOT NULL,
  arch        text NOT NULL,
  ip          text NOT NULL,
  approved_by text NOT NULL DEFAULT '',
  expires_at  timestamptz NOT NULL
);
