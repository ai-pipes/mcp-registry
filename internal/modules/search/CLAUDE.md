# search

One index, `search.documents`: rows with `source = 'catalog'` are tools (`ref` is the ToolRef), rows with `source = 'artifacts'` are skills and subagents (`ref` is the artifact id). Tool queries must never see artifact rows and the reverse.

## Ranking

- Full text and vector candidates are merged by Reciprocal Rank Fusion. The score is not normalised to the best hit.
- **Search threshold.** Without a floor, vector search returns the whole index in some order and never says "nothing matches". Tools use `SEARCH_MIN_SIMILARITY` (0.83), artifacts `SEARCH_SKILLS_MIN_SIMILARITY` (0.80). Full text candidates are not filtered.
  - 0.83 was calibrated on real Gitea and YouTrack tools: relevant queries scored at least 0.859, unrelated ones at most 0.809. The sample is small; recalibrate for another model or corpus.
  - 0.80 is the skills-registry server's floor and reproduces its hit lists; at 0.83 some intent queries on real skills found nothing.
- Access and `hidden` filters are in the candidate query, so the limit is not eaten by what the person cannot see. **The index is never the last word:** the caller checks every hit against the live catalog or artifact.
- Tools denied by a rule are excluded before the limit too, in two forms on purpose: `not in (select unnest(...))` for full text and `<> all` for vectors. The other way round is slow, or misses the HNSW index.

## Indexing

- Fed by outbox events, but the data always comes from the owning module's root, so a late or repeated event is harmless; a removal deletes only what the catalog does not offer now.
- If the embedder fails: a new document is stored without a vector, an old one keeps its stale vector (stale beats none) and is marked; a sweep retries.
- Nothing re-indexes at start: an upgrade must leave the rows byte for byte. `reindex` rebuilds.

## Local embedder (`infra/onnx`, build tag `onnx`)

- `make go-verify` does not build it; use `make go-verify-onnx`. Every downloaded file is pinned by SHA-256 in `native/pins.env`, the only place for these URLs.
- **The vectors must not move**, or every install needs a reindex: the exact runtime library, one text per run (the q8 model's activation scale depends on its batch neighbours), one intra-op thread, truncation, the JavaScript-compatible normaliser and the `passage: ` / `query: ` prefixes. Another model also needs a dimension migration.
- One intra-op thread, because the default pool spins on short texts: about 17 times the CPU for a sixth of the throughput. Parallelism comes from concurrent runs instead (`EMBED_CONCURRENCY`).
- Queries go before indexing: passages take at most `EMBED_INDEX_CONCURRENCY` slots (default 1). The owner ranks search latency over indexing speed; operators raise it for a bulk import.
- The model loads before the listener opens, bounded at 2 minutes. If it cannot load, the server still starts and searches by text.
- ONNX Runtime ships telemetry that is on by default on Linux. It is switched off twice, before and after the environment is created; a compat scenario watches for outbound connections.
- Lengths and cuts count UTF-16 units, as in the stored documents of earlier releases.
