-- A person's own calls: the summary on Home counts those of the last seven days and asks whether
-- there is any at all, every few seconds while a new person waits for the first one.
create index calls_user_started_at_idx on gateway.calls (user_id, started_at);
