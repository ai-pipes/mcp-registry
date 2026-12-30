-- 0034: a call made by an agent on behalf of a person (agents registry contract v2): user_id is the
-- person, actor_id the agent's account (an identity id, no foreign key), delegation_id the
-- registry's delegation, txn the trace id of the call chain, actor_chain the registry ids of the
-- earlier agents. NULL / empty for every other call and every row written before.
alter table gateway.calls
  add column actor_id uuid,
  add column delegation_id uuid,
  add column txn text check (txn ~ '^[0-9a-f]{32}$'),
  add column actor_chain uuid[] not null default '{}';
