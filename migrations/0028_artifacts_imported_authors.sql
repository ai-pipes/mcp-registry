-- 3.0: a version imported from skills-registry whose author has no person here keeps the
-- author's name as the source recorded it, instead of a user id. Exactly one of the two is set.
alter table artifacts.versions alter column author_id drop not null,
  add column author_name text,
  add constraint versions_author_check check ((author_id is null) <> (author_name is null));
