-- Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

-- The audit export module's schema (ee_auditexport: the module owns ee_<module>): the hash chain
-- over platform.audit_log. The chain refers to audit records by id only (no foreign key into the
-- core's table: its retention deletes them), and the module never alters the core's table: the
-- sealer reads it through its primary key and audit_log_at_idx.
-- state is the one row the sealer advances under its lock; segments start where the signing key
-- changes (a null fingerprint is a stretch sealed without a key); chain holds one entry per sealed
-- record (the hash is null in an unkeyed segment); prunings records what the retention deleted,
-- one row per item of a run (run_at is shared by the rows of one run, mac is null without a key);
-- anchor is the last chain entry the chain prune removed, where verification starts.
-- The MAC columns (null without a key) authenticate what verification reads besides the hash
-- chain: each chain row's metadata with its sealed_at (row_mac), each keyed segment's row with its
-- created_at under its own key (seg_mac), the head (head_mac, every sealing pass) and the anchor
-- (mac, every chain prune). The sealer writes created_at and sealed_at itself, with the time the
-- MACs cover.
create schema ee_auditexport;

create table ee_auditexport.state (
  id boolean primary key default true check (id),
  last_seq bigint not null default 0,
  last_hash bytea,
  segment_id bigint,
  head_mac bytea
);
insert into ee_auditexport.state default values;

create table ee_auditexport.segments (
  id bigserial primary key,
  from_seq bigint unique not null,
  key_fingerprint text,
  created_at timestamptz not null default now(),
  seg_mac bytea
);

create table ee_auditexport.chain (
  seq bigint primary key,
  audit_id bigint unique not null,
  at timestamptz not null,
  action text not null,
  hash bytea,
  v smallint not null default 1,
  segment_id bigint not null references ee_auditexport.segments (id),
  sealed_at timestamptz not null default now(),
  row_mac bytea
);

create table ee_auditexport.prunings (
  id bigserial primary key,
  prefix text not null,
  cutoff timestamptz not null,
  before_id bigint not null,
  deleted bigint not null,
  run_at timestamptz not null,
  at timestamptz not null default now(),
  mac bytea
);
create index prunings_run_at_idx on ee_auditexport.prunings (run_at);

create table ee_auditexport.anchor (
  id boolean primary key default true check (id),
  seq bigint,
  hash bytea,
  mac bytea
);
insert into ee_auditexport.anchor default values;
