-- 0036: a server is an MCP server or an agent of the agents registry (kind a2a, named by agent_id).
-- Additive: the previous release ignores it.
alter table catalog.servers
  add column kind text not null default 'mcp' check (kind in ('mcp', 'a2a')),
  add column agent_id uuid;
