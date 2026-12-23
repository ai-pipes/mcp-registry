-- Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

-- The code mode module's schema (ee_codemode: the module owns ee_<module>). contracts holds the
-- imported contracts, one per tool; tools the decisions to enable a tool, with its recent contract
-- violations and the people behind them; runs the run log. A run row never holds the script, its arguments or its result:
-- only the script's hash and size, the functions it called and how it ended. Ids of people and
-- tokens are uuids as in the core's call log, without a foreign key into the core's tables.
-- run_slots are the runs in progress, counted against the cap of runs per person across every
-- replica of the gateway: a runs row is written only when a run ends, so it cannot count a run
-- still going. A slot is taken under an advisory lock on the person, removed when its run ends,
-- and counts only while it is younger than the run slot window, so the slot of a replica that
-- died mid-run blocks nobody for long; the retention job deletes the stale ones.
create schema ee_codemode;

create table ee_codemode.contracts (
  server_slug  text not null,
  tool         text not null,
  contract     jsonb not null,          -- ToolContract
  sha256       text not null,           -- of its canonical form
  pack_name    text not null,
  pack_version text not null,
  imported_by  text not null,
  imported_at  timestamptz not null,
  primary key (server_slug, tool)
);

create table ee_codemode.tools (
  server_slug     text not null,
  tool            text not null,
  contract_sha256 text not null,        -- what was enabled; another contract needs enabling again
  input_sha256    text not null,
  paging          jsonb,                -- upstream contracts only: Paging or "none"
  confirmed_reads_only boolean not null default false, -- the admin confirmed it only reads (readOnlyHint not true then)
  enabled_by      text not null,
  enabled_at      timestamptz not null,
  -- the recent violations, [{"at": timestamptz, "user": user id}], oldest first: within 24 hours of
  -- the latest, at most 2 per person (the rule of domain.AddViolation)
  violations      jsonb not null default '[]',
  violated_at     timestamptz,          -- when 3 violations from at least 2 people made it violated; sticky until enabled again
  primary key (server_slug, tool)
);

create table ee_codemode.runs (
  id          uuid primary key default gen_random_uuid(),
  user_id     uuid not null,
  token_id    uuid,
  request_id  text,                     -- the same as in the call log, joins a run to its calls
  started_at  timestamptz not null,
  duration_ms bigint not null,
  code_sha256 text not null,
  code_bytes  integer not null,
  functions   text[] not null,
  calls       integer not null,
  outcome     text not null check (outcome in ('ok', 'cancelled', 'syntax', 'type', 'runtime', 'tool', 'contract', 'limit', 'unavailable'))
);

create index runs_started_at_idx on ee_codemode.runs (started_at desc, id desc);

create table ee_codemode.run_slots (
  run_id     uuid primary key default gen_random_uuid(),
  user_id    uuid not null,
  started_at timestamptz not null
);

create index run_slots_user_idx on ee_codemode.run_slots (user_id, started_at);
