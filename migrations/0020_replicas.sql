-- State the replicas share. A scheduled job runs on one replica at a time: the row names the owner
-- of its lease and when the lease ends, and when the job is due next. The rate limiters count in
-- the database, so one address meets one limit whichever replica answers: a counter per limiter
-- name and key, its window and, once the limit is passed, the end of the lock. Every replica
-- lists itself, so the number of running replicas is known.
create table platform.job_runs (
  name text primary key,
  owner text,
  locked_until timestamptz,
  next_run_at timestamptz not null default now()
);

create table identity.rate_limits (
  name text not null,
  key text not null,
  count int not null default 0,
  window_start timestamptz not null,
  locked_until timestamptz,
  primary key (name, key)
);

create index rate_limits_expiry_idx on identity.rate_limits (window_start);

create table platform.instances (
  id text primary key,
  started_at timestamptz not null default now(),
  seen_at timestamptz not null default now()
);
