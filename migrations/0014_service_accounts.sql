-- 2.2.0: service accounts. A row of identity.users is a person or a service account (a CI job, a
-- bot) that never signs in and acts only through its API tokens; existing rows are people. owner_id
-- is the admin who created a service account in the web UI (null from the CLI, and once that admin
-- is gone).
alter table identity.users
  add column kind text not null default 'person' check (kind in ('person', 'service')),
  add column owner_id uuid references identity.users (id) on delete set null;
