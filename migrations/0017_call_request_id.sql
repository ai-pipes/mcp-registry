-- 2.3.0: a call log row names the HTTP request the call came in on (its X-Request-Id), so it can
-- be matched with the access log and the audit records of that request. NULL where there is none
-- (every row written before 2.3). Not part of GET /api/calls.
alter table gateway.calls add column request_id text;
