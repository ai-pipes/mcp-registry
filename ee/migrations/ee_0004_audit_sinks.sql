-- Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

-- The audit export's sinks: one row per sink ever configured (a sink no longer configured keeps
-- its row and resumes there). position is the last chain seq the sink delivered; last_error the
-- label of its last failure, failing_since the start of the failing streak (null while it
-- delivers), last_success_at its last delivery.
create table ee_auditexport.sinks (
  name text primary key check (name in ('webhook', 'syslog', 'stdout')),
  position bigint not null,
  last_error text,
  last_success_at timestamptz,
  failing_since timestamptz
);
