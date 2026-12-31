-- 0037: a call through the bridge to an agent: parent_trace_id is the trace id the MCP client sent,
-- jti the id of the first token of the call, mcp_client_id and mcp_client_name the MCP client of the
-- person. NULL for every other call and every row written before. Three outcomes are added.
-- Additive: the previous release ignores it.
alter table gateway.calls
  add column parent_trace_id text check (parent_trace_id ~ '^[0-9a-f]{32}$'),
  add column jti text,
  add column mcp_client_id text,
  add column mcp_client_name text,
  drop constraint calls_outcome_check,
  add constraint calls_outcome_check check (outcome in (
    'ok', 'upstream_error', 'timeout', 'transport_error', 'denied:not_found',
    'denied:invalid_arguments', 'denied:quota', 'denied:needs_connection', 'denied:expired',
    'input_required', 'task', 'cancelled',
    'denied:needs_delegation', 'denied:needs_confirmation', 'denied:agent_refused'
  ));
