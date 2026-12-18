-- 3.0: the full-text index writes its entries at once instead of collecting them in a pending
-- list. After a bulk import of skills that list makes the planner price the index above a
-- sequential scan that reads every document's tsvector, so searches stay slow until a vacuum.
-- An insert costs a little more, far less than the document's embedding.
alter index search.documents_tsv_idx set (fastupdate = off);
select gin_clean_pending_list('search.documents_tsv_idx');
