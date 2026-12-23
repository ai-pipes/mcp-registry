-- One statement per form the rule refuses; the test names each line.
alter table demo.a drop column old_name;
alter table demo.a DROP old_name;
drop table if exists demo.b;
alter table demo.a rename column x to y;
alter table demo.a
  alter column x
  type bigint using x::bigint;
alter table demo.a alter x set data type text;
alter table demo.a alter column x set not null;
drop schema demo cascade;
do $$ begin
  alter table demo.a rename to c;
end $$;
-- breaks-previous:
drop table demo.d;
