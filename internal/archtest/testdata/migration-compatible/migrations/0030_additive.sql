-- Comments and values may say drop table, rename or set not null.
/* alter table demo.a drop column x; */
create table demo.dropped (id int not null, kind text not null default 'drop table x');
alter table demo.a add column type text not null default 'rename';
alter table demo.a alter column y drop not null, alter column y set default 'it''s set not null',
  drop constraint a_kind_check, add constraint a_kind_check check (kind in ('a', 'b'));
drop index if exists demo.a_idx;
alter type demo.t add value 'x';
-- breaks-previous: 3.1 stopped reading the column, the owner agreed to remove it
alter table demo.a drop column unread;
