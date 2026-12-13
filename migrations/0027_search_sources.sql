-- search.documents holds artifacts (3.0) next to the gateway's tools. A document is identified by
-- (source, kind, id): a tool is source 'catalog', kind 'tool', ref = its ToolRef (always has a '.');
-- an artifact is source 'artifacts', kind 'skill' or 'subagent', ref = the artifact id (a UUID),
-- server '' and folder_id = its folder. The two never collide, so ref stays the primary key and
-- server stays not null: that keeps the byte-for-byte upgrade check and 2.x-shaped rows (the
-- defaults make every existing row, and a row written by 2.x's statements, a catalog tool).
-- folder_id has no foreign key: artifacts.* belongs to another module.
alter table search.documents
  add column source text not null default 'catalog' check (source in ('catalog','artifacts')),
  add column kind text not null default 'tool' check (kind in ('tool','skill','subagent')),
  add column folder_id uuid,
  add constraint documents_source_shape check (
    (source = 'catalog' and kind = 'tool' and folder_id is null and server <> '')
    or (source = 'artifacts' and kind <> 'tool' and folder_id is not null and server = ''));
create index documents_artifacts_idx on search.documents (kind, folder_id) where source = 'artifacts';
