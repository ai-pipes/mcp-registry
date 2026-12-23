-- Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

-- The code mode limits the administrator sets at run time (design 9 and 11). One row at most: the
-- key is a boolean that can only be true. No row means the defaults (domain.DefaultLimits); the
-- gateway never writes the defaults on its own. Each column holds one limit, checked against its
-- bounds here too, so a writer that bypasses the API still cannot store a limit the runner would
-- refuse. runs_per_person null is the cap off. updated_at is the database's clock; updated_by the
-- administrator's user id, as imported_by and enabled_by.
create table ee_codemode.settings (
  id              boolean primary key default true check (id),
  script_bytes    integer not null check (script_bytes between 1024 and 262144),
  run_timeout_ms  integer not null check (run_timeout_ms between 10000 and 600000),
  cpu_ms          integer not null check (cpu_ms between 1000 and 60000),
  memory_bytes    bigint  not null check (memory_bytes between 16777216 and 268435456),
  max_calls       integer not null check (max_calls between 1 and 10000),
  result_bytes    integer not null check (result_bytes between 1000 and 100000),
  answer_bytes    integer not null check (answer_bytes between 65536 and 2097152), -- may only be lowered
  runs_per_person integer check (runs_per_person between 1 and 100),                -- null = off
  updated_at      timestamptz not null default now(),
  updated_by      text not null
);
