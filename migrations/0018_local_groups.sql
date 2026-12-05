-- 2.3.0: local groups. A group the gateway keeps itself (name local:<words-with-dashes>), managed
-- by admins and by create-user --group; its members get its name among their groups, so server
-- access lists name it like a group of the identity provider. A deleted group or user takes its
-- memberships with it; the index serves the read of a user's groups with the user.
create table identity.local_groups (
  id uuid primary key default gen_random_uuid(),
  name text not null unique,
  created_at timestamptz not null default now()
);

create table identity.local_group_members (
  group_id uuid not null references identity.local_groups (id) on delete cascade,
  user_id uuid not null references identity.users (id) on delete cascade,
  primary key (group_id, user_id)
);

create index local_group_members_user_idx on identity.local_group_members (user_id);
