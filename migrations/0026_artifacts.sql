-- The artifacts module (skills and subagents, 3.0): folders, artifacts and their versions, the
-- content-addressed blobs, and each user's skill set. Owned by internal/modules/artifacts only.
-- User ids (author, reviewer, subscriber) are identity user ids without a foreign key across
-- modules, as catalog.servers.sync_user_id. revision is the repository's compare-and-set counter.
create schema if not exists artifacts;

-- policy null = the folder has no own policy (the default applies).
create table artifacts.folders (id uuid primary key, slug text not null unique, name text not null,
  description text not null, status text not null check (status in ('active','archived')),
  policy jsonb, revision int not null, created_at timestamptz not null, updated_at timestamptz not null);

create table artifacts.artifacts (id uuid primary key, kind text not null check (kind in ('skill','subagent')),
  slug text not null, folder_id uuid not null references artifacts.folders (id),
  status text not null check (status in ('active','archived')), current_version int,
  revision int not null, created_at timestamptz not null, updated_at timestamptz not null, unique (kind, slug));
create index artifacts_folder_idx on artifacts.artifacts (folder_id);

-- Where an imported artifact comes from; synced_version is the version the last import wrote.
create table artifacts.sources (artifact_id uuid primary key references artifacts.artifacts (id),
  host text not null, repo text not null, path text not null, ref text, synced_version int not null);

-- File content addressed by its SHA-256 (hex).
create table artifacts.blobs (sha256 char(64) primary key, content bytea not null, size int not null);

-- number is set only once a version is published; a pending version waits for a reviewer, a
-- rejected one keeps the reviewer and the note. At most one pending version per artifact.
create table artifacts.versions (id uuid primary key, artifact_id uuid not null references artifacts.artifacts (id),
  number int, state text not null check (state in ('draft','pending','published','rejected')),
  base_version int not null, name text not null, description text not null, fields jsonb not null,
  author_id uuid not null, message text, restored_from int, source_commit text,
  created_at timestamptz not null, published_at timestamptz, reviewer_id uuid, review_note text,
  check ((state = 'published') = (number is not null)), unique (artifact_id, number));
create unique index versions_one_pending on artifacts.versions (artifact_id) where state = 'pending';

-- The manifest of a version: every entry has its content in blobs.
create table artifacts.version_files (version_id uuid not null references artifacts.versions (id) on delete cascade,
  path text not null, sha256 char(64) not null references artifacts.blobs (sha256), size int not null,
  "binary" boolean not null, primary key (version_id, path));

create table artifacts.baselines (artifact_id uuid primary key references artifacts.artifacts (id),
  access jsonb not null, mode text not null check (mode in ('default','required')), updated_at timestamptz not null);

-- A subscription names exactly one artifact or one folder.
create table artifacts.subscriptions (user_id uuid not null, artifact_id uuid references artifacts.artifacts (id),
  folder_id uuid references artifacts.folders (id), created_at timestamptz not null default now(),
  check ((artifact_id is null) <> (folder_id is null)));
create unique index subscriptions_artifact on artifacts.subscriptions (user_id, artifact_id) where artifact_id is not null;
create unique index subscriptions_folder on artifacts.subscriptions (user_id, folder_id) where folder_id is not null;

-- Defaults a user has hidden from their own skill set.
create table artifacts.hidden (user_id uuid not null, artifact_id uuid not null references artifacts.artifacts (id),
  primary key (user_id, artifact_id));

-- The default folder: CreateArtifact falls back to it and nothing else creates it.
insert into artifacts.folders (id, slug, name, description, status, policy, revision, created_at, updated_at)
values ('00000000-0000-4000-8000-000000000001', 'general', 'General',
  'General skills without a specific topic', 'active', null, 1, now(), now());
