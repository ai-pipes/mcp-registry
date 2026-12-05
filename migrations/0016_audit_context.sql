-- 2.3.0: every audit record carries the request context it was written in: the client address and
-- the request id of the HTTP request, and the way the request came in (via: the session or the token
-- guard, the CLI, the scheduler, or the system: outbox handlers and start hooks). NULL where there
-- is none (an anonymous request, every record written before 2.3). The indexes serve the filters of
-- GET /api/audit (a time range, an actor, an action) with its paging by id.
alter table platform.audit_log
  add column ip inet,
  add column request_id text,
  add column via text check (via in ('session', 'token', 'cli', 'scheduler', 'system'));

create index audit_log_at_idx on platform.audit_log (at);
create index audit_log_actor_idx on platform.audit_log (actor_id, id);
create index audit_log_action_idx on platform.audit_log (action, id);
