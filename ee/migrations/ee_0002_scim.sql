-- Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

-- The SCIM module's schema. tokens holds the bearer tokens of the identity provider's SCIM client
-- (only the SHA-256 of each, hex; a name is unique among the live tokens, so a revoked name can be
-- used again); users and groups keep the SCIM-only attributes of the people and
-- groups the directory provisions (the people themselves live in the core's identity module, read
-- and written through its root package, so no foreign key reaches identity.*); group_members is a
-- group's member list by user id. userName and a group's displayName are unique without regard to
-- case (SCIM compares them case-insensitively): unique indexes on lower(...); so is a group's
-- externalId where it has one (it may name the group in its members' groups, SCIM_GROUP_NAME).
create schema ee_scim;

create table ee_scim.tokens (
  id uuid primary key default gen_random_uuid(),
  name text not null,
  hash text not null unique,
  created_at timestamptz not null default now(),
  last_used_at timestamptz,
  revoked_at timestamptz
);

create table ee_scim.users (
  user_id uuid primary key,
  user_name text not null,
  external_id text,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);

create table ee_scim.groups (
  id uuid primary key default gen_random_uuid(),
  display_name text not null,
  external_id text,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);

create table ee_scim.group_members (
  group_id uuid not null references ee_scim.groups (id) on delete cascade,
  user_id uuid not null,
  primary key (group_id, user_id)
);

create unique index tokens_live_name_idx on ee_scim.tokens (name) where revoked_at is null;
create unique index users_user_name_idx on ee_scim.users (lower(user_name));
create unique index groups_display_name_idx on ee_scim.groups (lower(display_name));
create unique index groups_external_id_idx on ee_scim.groups (lower(external_id)) where external_id is not null;
create index group_members_user_idx on ee_scim.group_members (user_id);
