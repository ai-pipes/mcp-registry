-- The directory columns of identity.users: a person kept by an identity provider's SCIM
-- connection, whether the gateway holds them blocked, the provider's own active flag, and whether
-- the provider has set the person's groups (until then an adopted person's groups follow sign-in).
alter table identity.users
  add column directory_managed boolean not null default false,
  add column blocked boolean not null default false,
  add column directory_active boolean not null default true,
  add column directory_groups_set boolean not null default false;

-- An audit record written through the SCIM interface says so.
alter table platform.audit_log
  drop constraint audit_log_via_check,
  add constraint audit_log_via_check check (via in ('session', 'token', 'cli', 'scheduler', 'system', 'oauth', 'scim'));
