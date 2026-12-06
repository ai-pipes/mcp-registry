-- Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

-- The enterprise edition's cross-cutting schema. restrictions holds one row: active is true while
-- the edition has restricted something the core would lift, and the core binary then refuses to
-- start without ALLOW_EE_DOWNGRADE=true. Nothing sets it in 2.5.0.
create schema ee_platform;
create table ee_platform.restrictions (id boolean primary key default true check (id), active boolean not null default false);
insert into ee_platform.restrictions default values;
