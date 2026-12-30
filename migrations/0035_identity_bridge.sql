-- 0035: the bridge to the agents of an agents registry: its registration and key (one row), each
-- person's delegation to it, the consents still waited for and the fresh sign-ins of /delegate.
-- Additive: the previous release ignores it.
create table identity.bridge (
  id smallint primary key default 1 check (id = 1),
  agent_id uuid not null,
  state text not null check (state in ('pending', 'active')),
  key_sealed bytea not null,
  thumbprint text not null,
  link_generation bigint not null,
  needs jsonb not null default '[]',
  needs_version bigint not null default 0,
  registered_version bigint,
  card_status text check (card_status in ('published', 'pending', 'rejected')),
  registered_at timestamptz,
  created_at timestamptz not null default now(), updated_at timestamptz not null default now()
);
-- delegation_id and consent_request_id are identifiers, not secrets: stored in clear.
create table identity.bridge_delegations (
  user_id uuid primary key references identity.users(id) on delete cascade,
  delegation_id uuid not null,
  created_at timestamptz not null default now(), updated_at timestamptz not null default now()
);
create table identity.bridge_consents (
  user_id uuid primary key references identity.users(id) on delete cascade,
  consent_request_id text not null,
  server text not null,
  agent_id uuid not null,
  scope text not null,
  state text not null check (state in ('pending', 'denied')),
  interval_seconds integer not null,
  next_poll_at timestamptz not null,
  expires_at timestamptz not null,
  created_at timestamptz not null default now()
);
create index bridge_consents_due on identity.bridge_consents (next_poll_at) where state = 'pending';
create table identity.bridge_logins (
  state text primary key,
  code_verifier text not null,
  nonce text not null,
  user_id uuid not null references identity.users(id) on delete cascade,
  server text not null,
  started_at timestamptz not null,
  expires_at timestamptz not null
);
create index bridge_logins_expires on identity.bridge_logins (expires_at);
