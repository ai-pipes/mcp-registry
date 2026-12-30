-- 0036: a server is an MCP server or an agent of the agents registry (kind a2a, named by agent_id).
-- review_url and review_protocol are an address of the agent's card that waits for an
-- administrator. Additive: the previous release ignores it.
alter table catalog.servers
  add column kind text not null default 'mcp' check (kind in ('mcp', 'a2a')),
  add column agent_id uuid,
  add column review_url text,
  add column review_protocol text;
