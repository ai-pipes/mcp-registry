-- 2.2.0: an admin connects an oauth_user server for a service account. The attempt belongs to the
-- account (user_id: the connection is written for it); started_by is the admin who started it and
-- alone may complete it. NULL means the account started it itself (every row before 2.2).
alter table connections.pending add column started_by uuid;
