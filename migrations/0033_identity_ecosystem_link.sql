-- 0033: the gateway's link to an agents registry (one row) and what the registry's events feed said
-- about agents. Additive: the previous release ignores both tables.
-- Generations of the link: never reused, not even after the row is deleted.
create sequence identity.ecosystem_link_generation;
create table identity.ecosystem_link (
  id smallint primary key default 1 check (id = 1),
  source text not null check (source in ('link', 'env')),
  state text not null check (state in ('linking', 'linked', 'refused', 'unlinked')),
  issuer text not null, registry_url text not null, endpoints jsonb not null,
  resource_id uuid, resource_name text, audience text,
  key_sealed bytea,
  generation bigint not null default nextval('identity.ecosystem_link_generation'),
  feed_cursor text, feed_ok_at timestamptz, not_before timestamptz,
  created_at timestamptz not null default now(), updated_at timestamptz not null default now()
);
create table identity.ecosystem_agents (
  agent_id uuid primary key,
  state text not null check (state in ('active', 'suspended', 'retired')),
  not_before timestamptz,
  updated_at timestamptz not null default now()
);
