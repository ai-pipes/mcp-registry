-- 0031: an account the agents registry manages (created by an agent's first call token, or a
-- svc-agent-<id> account adopted by one) and the ar: groups of its latest token. Additive: the
-- previous release ignores both columns. Groups are stored only for display and the known-groups
-- picker; a request takes them from its token.
alter table identity.users add column ecosystem_managed boolean not null default false;
alter table identity.users add column ecosystem_groups text[] not null default '{}';
