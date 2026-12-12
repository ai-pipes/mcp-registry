-- Client ID Metadata Documents (MCP 2026-07-28): an MCP client may use an https URL as its
-- client_id, and the gateway reads its metadata from the document at that URL. Such a client is a
-- row of identity.oauth_clients like a registered one, so codes, grants and chains reference it as
-- before; metadata_url is its client_id (null for a registered client), metadata_fetched_at and
-- metadata_max_age_seconds say when the document was fetched and how long it stays fresh.
alter table identity.oauth_clients
  add column metadata_url text unique,
  add column metadata_fetched_at timestamptz,
  add column metadata_max_age_seconds integer;
