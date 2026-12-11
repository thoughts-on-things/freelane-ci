-- Pools mirror the control plane's pool file; every replica syncs them at start.
CREATE TABLE pools (
  name            text PRIMARY KEY,
  scope           text NOT NULL,
  runner_group_id integer NOT NULL,
  arch            text NOT NULL,
  image           text NOT NULL,
  nano_cpus       bigint NOT NULL,
  memory_bytes    bigint NOT NULL,
  min_runners     integer NOT NULL,
  max_runners     integer NOT NULL,
  -- Set once the pool's listener has found or created its scale set.
  scale_set_id    bigint NOT NULL DEFAULT 0,
  -- Runner registrations failing in a row, and when to try again, so a
  -- broken App permission doesn't become a retry loop.
  start_failures  integer NOT NULL DEFAULT 0,
  start_retry_at  timestamptz
);

-- Scale sets of pools removed from the pool file, or moved to another scope,
-- left to delete from GitHub.
CREATE TABLE retired_scale_sets (
  id    bigint PRIMARY KEY,
  scope text NOT NULL
);

-- One replica at a time holds each lease, such as the listener for a pool.
CREATE TABLE leases (
  name       text PRIMARY KEY,
  holder     text NOT NULL,
  expires_at timestamptz NOT NULL
);

-- Upkeep's one row: when it last ran, and since when it has run without a
-- gap, so time the control plane was down never counts against agents.
CREATE TABLE upkeep (
  id       boolean PRIMARY KEY DEFAULT true CHECK (id),
  last_at  timestamptz NOT NULL,
  up_since timestamptz NOT NULL
);

CREATE TABLE agents (
  id              uuid PRIMARY KEY,
  name            text NOT NULL UNIQUE,
  -- SHA-256 of the agent's credential; the credential itself is never stored.
  credential_hash bytea NOT NULL UNIQUE,
  arch            text NOT NULL DEFAULT '',
  slots           integer NOT NULL DEFAULT 0,
  pools           text[] NOT NULL DEFAULT '{}',
  version         text NOT NULL DEFAULT '',
  cache           boolean NOT NULL DEFAULT false,
  created_at      timestamptz NOT NULL,
  last_seen_at    timestamptz
);

CREATE TABLE enrollment_tokens (
  token_hash bytea PRIMARY KEY,
  name       text NOT NULL UNIQUE,
  created_by text NOT NULL,
  expires_at timestamptz NOT NULL
);

-- Runners the control plane wants or knows to exist. A row goes away once its
-- container is gone; the job keeps the history.
CREATE TABLE runners (
  name             text PRIMARY KEY,
  pool             text NOT NULL REFERENCES pools (name) ON DELETE CASCADE,
  agent_id         uuid NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
  state            text NOT NULL CHECK (state IN ('pending', 'starting', 'idle', 'busy', 'removing')),
  github_runner_id bigint NOT NULL DEFAULT 0,
  job_id           bigint NOT NULL DEFAULT 0,
  state_since      timestamptz NOT NULL
);
CREATE INDEX runners_agent ON runners (agent_id);
CREATE INDEX runners_pool ON runners (pool);

-- Jobs are keyed by GitHub's runner request ID. No foreign keys, so history
-- outlives pools and agents.
CREATE TABLE jobs (
  id          bigint PRIMARY KEY,
  pool        text NOT NULL,
  repository  text NOT NULL,
  workflow    text NOT NULL,
  name        text NOT NULL,
  run_id      bigint NOT NULL,
  -- GitHub's job ID, which the job's runtime token names.
  github_job_id text NOT NULL DEFAULT '',
  event       text NOT NULL,
  runner      text NOT NULL DEFAULT '',
  agent_id    uuid,
  queued_at   timestamptz,
  assigned_at timestamptz,
  started_at  timestamptz,
  finished_at timestamptz,
  result      text NOT NULL DEFAULT ''
);
CREATE INDEX jobs_live ON jobs (pool) WHERE finished_at IS NULL;
CREATE INDEX jobs_pool ON jobs (pool, id DESC);
CREATE INDEX jobs_repository ON jobs (repository, id DESC);
CREATE INDEX jobs_finished ON jobs (finished_at) WHERE finished_at IS NOT NULL;

CREATE TABLE sessions (
  token_hash bytea PRIMARY KEY,
  login      text NOT NULL,
  expires_at timestamptz NOT NULL
);

CREATE TABLE cache_entries (
  id           bigserial PRIMARY KEY,
  repository   text NOT NULL,
  -- The job that saved it. An unfinished upload of a job that has ended can
  -- be taken over.
  job_id       bigint NOT NULL,
  -- The git ref that saved it, which decides who may restore it.
  scope        text NOT NULL,
  key          text NOT NULL,
  version      text NOT NULL,
  size_bytes   bigint NOT NULL DEFAULT 0,
  committed    boolean NOT NULL DEFAULT false,
  created_at   timestamptz NOT NULL,
  last_used_at timestamptz NOT NULL,
  UNIQUE (repository, scope, version, key)
);
CREATE INDEX cache_entries_used ON cache_entries (last_used_at) WHERE committed;
