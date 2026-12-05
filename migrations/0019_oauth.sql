-- OAuth for MCP clients: the gateway is the OAuth 2.1 authorization server of its own /mcp. MCP
-- clients register themselves (public clients, no secret), a person allows one in the web UI, and
-- the client gets an access and a refresh token. Only the SHA-256 of a token, code or request id
-- is stored. A grant is the chain of tokens one person gave one client: every refresh adds a pair
-- and marks the presented refresh token used; revoking the chain ends all of it. A person, a
-- client or a chain deleted takes what hangs on it with it.
create table identity.oauth_clients (
  id uuid primary key default gen_random_uuid(),
  name text not null,
  client_uri text,
  redirect_uris text[] not null,
  application_type text not null default 'native' check (application_type in ('native', 'web')),
  created_at timestamptz not null default now(),
  last_granted_at timestamptz
);

create table identity.oauth_requests (
  id text primary key,
  client_id uuid not null references identity.oauth_clients (id) on delete cascade,
  redirect_uri text not null,
  state text,
  code_challenge text not null,
  scope text not null,
  resource text not null,
  expires_at timestamptz not null
);

create table identity.oauth_codes (
  hash text primary key,
  client_id uuid not null references identity.oauth_clients (id) on delete cascade,
  redirect_uri text not null,
  code_challenge text not null,
  scope text not null,
  resource text not null,
  user_id uuid not null references identity.users (id) on delete cascade,
  expires_at timestamptz not null
);

create table identity.oauth_grants (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references identity.users (id) on delete cascade,
  client_id uuid not null references identity.oauth_clients (id) on delete cascade,
  scope text not null,
  resource text not null,
  started_at timestamptz not null,
  revoked_at timestamptz
);

-- expires_at is null for a refresh token: it lives as long as its chain.
create table identity.oauth_tokens (
  hash text primary key,
  grant_id uuid not null references identity.oauth_grants (id) on delete cascade,
  kind text not null check (kind in ('access', 'refresh')),
  expires_at timestamptz,
  used_at timestamptz
);

-- Each insert of a request first deletes the expired ones (SaveRequest), by this index.
create index oauth_requests_expires_idx on identity.oauth_requests (expires_at);
create index oauth_codes_user_idx on identity.oauth_codes (user_id);
create index oauth_grants_user_idx on identity.oauth_grants (user_id);
create index oauth_grants_client_idx on identity.oauth_grants (client_id);
create index oauth_tokens_grant_idx on identity.oauth_tokens (grant_id);
create index oauth_tokens_expires_idx on identity.oauth_tokens (expires_at);

-- An audit record written through an MCP client's OAuth access token says so.
alter table platform.audit_log
  drop constraint audit_log_via_check,
  add constraint audit_log_via_check check (via in ('session', 'token', 'cli', 'scheduler', 'system', 'oauth'));
