-- State the replicas share. One replica at a time leads (runs the scheduled jobs): a lease per
-- name holds its holder, since when that holder has held it, and when it ends; every time is the
-- database's now(), so the replicas' clocks never matter. The rate limiters count in the
-- database, so one address meets one limit whichever replica answers: a counter per limiter name
-- and key, its window and, once the limit is passed, the end of the lock.
create table platform.leases (
  name text primary key,
  holder text not null,
  holder_started_at timestamptz not null,
  expires_at timestamptz not null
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
