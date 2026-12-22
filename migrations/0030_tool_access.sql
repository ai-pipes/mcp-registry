-- Who may use one tool: null = whoever may use its server; otherwise the same shape as
-- catalog.servers.access, and it only narrows the server's access. An admin sets it; a
-- synchronisation never writes it.
alter table catalog.tools add column access jsonb;
-- The rules of all servers are read for every list_servers and search_tools: few rows, or none.
create index tools_access_idx on catalog.tools (server, name) where access is not null;

-- Whether a synchronisation adds a tool with a new name visible (show) or hidden (hide) until an
-- admin has looked at it.
alter table catalog.servers add column new_tools text not null default 'show'
  constraint servers_new_tools_check check (new_tools in ('show', 'hide'));
