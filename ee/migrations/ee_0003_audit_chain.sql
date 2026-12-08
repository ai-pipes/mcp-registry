-- Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

-- The audit export module's schema: the hash chain over platform.audit_log. The chain refers to
-- audit records by id only (no foreign key into the core's table: its retention deletes them).
-- state is the one row the sealer advances; segments start where the signing key changes (a null
-- fingerprint is a stretch sealed without a key); chain holds one entry per sealed record (the
-- hash is null in an unkeyed segment); prunings records what the retention deleted, one row per
-- rule of a run (run_at is shared by the rows of one run, mac is null without a key); anchor is
-- the last chain entry that retention may no longer need.
create schema ee_audit;

create table ee_audit.state (
  last_seq bigint not null default 0,
  last_hash bytea,
  segment_id bigint
);
insert into ee_audit.state default values;

create table ee_audit.segments (
  id bigserial primary key,
  from_seq bigint unique not null,
  key_fingerprint text,
  created_at timestamptz not null default now()
);

create table ee_audit.chain (
  seq bigint primary key,
  audit_id bigint unique not null,
  at timestamptz not null,
  action text not null,
  hash bytea,
  v smallint not null default 1,
  segment_id bigint not null references ee_audit.segments (id),
  sealed_at timestamptz not null default now()
);

create table ee_audit.prunings (
  id bigserial primary key,
  prefix text not null,
  cutoff timestamptz not null,
  before_id bigint not null,
  deleted bigint not null,
  run_at timestamptz not null,
  at timestamptz not null default now(),
  mac bytea
);

create table ee_audit.anchor (
  seq bigint,
  hash bytea
);
insert into ee_audit.anchor default values;
