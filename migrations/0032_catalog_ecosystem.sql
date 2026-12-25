-- 0032: published as a section of this gateway's resource in the agents registry; additive, the
-- previous release ignores it.
alter table catalog.servers add column open_to_ecosystem boolean not null default false;
