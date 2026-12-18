-- Moves a database made by an earlier docker-compose.yml or quickstart.compose.yml, whose role `mcp`
-- is the Postgres superuser, to the layout of 3.0.0: `postgres` is the superuser and `mcp`, the
-- gateway's role, owns the database and the gateway's objects but is no superuser. Run it with the
-- app stopped, from the directory of your compose file (UPGRADING.md, "The database role"):
--
--   docker compose stop app
--   docker compose exec -T db psql -v ON_ERROR_STOP=1 -U mcp -d mcp < scripts/db-drop-superuser.sql
--   docker compose up -d
--
-- The password stays the same. It changes nothing when `mcp` is no superuser, and refuses when
-- `postgres` exists. Afterwards the superuser has no password: `docker compose exec db psql -U postgres`
-- inside the container still works (local connections need none).
\set ON_ERROR_STOP on
select rolsuper as is_superuser, exists (select from pg_roles where rolname = 'postgres') as has_postgres
  from pg_roles where rolname = current_user \gset
\if :is_superuser
\if :has_postgres
\echo 'the role postgres exists already: move the ownership by hand (UPGRADING.md)'
select 1/0;
\endif
-- The new role takes the old one's stored password hash, so nothing else needs to change. An MD5
-- hash includes the role's name and is dropped by a rename: such a password is set again by hand.
select coalesce(rolpassword, '') as old_hash from pg_authid where rolname = current_user \gset
select :'old_hash' like 'SCRAM-SHA-256$%' as scram \gset
\if :scram
\else
\echo 'the password of mcp is not stored as SCRAM-SHA-256: set it again with \\password mcp, then rerun'
select 1/0;
\endif
create role mcp_move superuser login;
\connect - mcp_move
alter role mcp rename to postgres;
create role mcp login password :'old_hash';
alter role postgres password null;
select format('alter database %I owner to mcp', current_database()) \gexec
do $move$
declare
  r record;
  ours constant text := $$n.nspname not in ('pg_catalog', 'information_schema') and n.nspname !~ '^pg_(toast|temp)'$$;
begin
  -- what an extension created stays the superuser's
  for r in execute 'select n.nspname from pg_namespace n where ' || ours || ' and n.nspowner = ''postgres''::regrole' loop
    execute format('alter schema %I owner to mcp', r.nspname);
  end loop;
  -- tables first: their indexes and the sequences they own follow them
  for r in execute 'select c.oid::regclass as obj from pg_class c join pg_namespace n on n.oid = c.relnamespace where ' || ours ||
      ' and c.relkind in (''r'', ''p'', ''v'', ''m'', ''f'') and c.relowner = ''postgres''::regrole
        and not exists (select from pg_depend d where d.classid = ''pg_class''::regclass and d.objid = c.oid and d.deptype = ''e'')' loop
    execute format('alter table %s owner to mcp', r.obj);
  end loop;
  for r in execute 'select c.oid::regclass as obj from pg_class c join pg_namespace n on n.oid = c.relnamespace where ' || ours ||
      ' and c.relkind = ''S'' and c.relowner = ''postgres''::regrole
        and not exists (select from pg_depend d where d.classid = ''pg_class''::regclass and d.objid = c.oid and d.deptype in (''e'', ''a'', ''i''))' loop
    execute format('alter sequence %s owner to mcp', r.obj);
  end loop;
  for r in execute 'select p.oid::regprocedure as obj from pg_proc p join pg_namespace n on n.oid = p.pronamespace where ' || ours ||
      ' and p.proowner = ''postgres''::regrole
        and not exists (select from pg_depend d where d.classid = ''pg_proc''::regclass and d.objid = p.oid and d.deptype = ''e'')' loop
    execute format('alter routine %s owner to mcp', r.obj);
  end loop;
  for r in execute 'select t.oid::regtype as obj from pg_type t join pg_namespace n on n.oid = t.typnamespace where ' || ours ||
      ' and t.typowner = ''postgres''::regrole and (t.typtype in (''e'', ''d'', ''r'', ''m'') or (t.typtype = ''c'' and (select relkind from pg_class where oid = t.typrelid) = ''c''))
        and not exists (select from pg_depend d where d.classid = ''pg_type''::regclass and d.objid = t.oid and d.deptype = ''e'')' loop
    execute format('alter type %s owner to mcp', r.obj);
  end loop;
end
$move$;
\connect - postgres
drop role mcp_move;
\echo 'done: mcp is no longer a superuser'
\else
\echo 'nothing to do: the role is no superuser'
\endif
