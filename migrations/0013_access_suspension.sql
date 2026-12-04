-- 2.2.0: a sign-in the identity provider refuses (not in an allowed group) suspends the person's
-- access: their API tokens and web sessions are refused until the next successful sign-in clears
-- the column. Null means not suspended; existing people start unsuspended.
alter table identity.users add column access_suspended_at timestamptz;
