-- 2.2.0: API tokens expire. Every token that still worked is revoked by this upgrade (its owner
-- creates a new one, which gets an expiry); a token revoked earlier keeps its revoked_at and gets
-- no reason. Every existing row gets an expiry, so the column can be not null.
alter table identity.tokens add column revoked_reason text check (revoked_reason in ('upgrade')),
                            add column expires_at timestamptz;
update identity.tokens set revoked_reason = 'upgrade', revoked_at = now() where revoked_at is null;
update identity.tokens set expires_at = now();
alter table identity.tokens alter column expires_at set not null;
