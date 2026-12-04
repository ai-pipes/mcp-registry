-- When the person connected (a reconnect is a new connection). Refreshes, expiry and re-seals keep
-- it, unlike updated_at: disabling a person deletes the connections made up to that moment, and a
-- late token refresh must not save one. Existing rows get the time of this migration, which is
-- earlier than any disabling after it.
alter table connections.connections add column created_at timestamptz not null default now();
