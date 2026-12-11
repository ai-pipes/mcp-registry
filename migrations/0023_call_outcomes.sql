-- The outcomes of the 2026-07-28 relays: a round of call_tool that ended with the upstream asking
-- for the person's input (input_required), a call that started an upstream task (task) and a task
-- that ended cancelled (cancelled).
alter table gateway.calls
  drop constraint calls_outcome_check,
  add constraint calls_outcome_check check (outcome in (
    'ok', 'upstream_error', 'timeout', 'transport_error', 'denied:not_found',
    'denied:invalid_arguments', 'denied:quota', 'denied:needs_connection', 'denied:expired',
    'input_required', 'task', 'cancelled'
  ));
