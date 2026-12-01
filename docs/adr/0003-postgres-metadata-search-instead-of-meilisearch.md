# Use PostgreSQL Pinyin + pg_trgm Indexing Instead of Meilisearch in Phase 1

We will serve Everything-style fast metadata search (filename, path, extension, tags, and Chinese pinyin initials under 20ms) directly from PostgreSQL using pre-computed `pinyin` / `pinyin_initials` columns and `GIN` / `pg_trgm` indexes, rather than deploying Meilisearch alongside WeKnora's PostgreSQL/ParadeDB stack. This eliminates dual-write synchronization lag and permission-drift bugs while comfortably handling tens to hundreds of thousands of enterprise documents; Meilisearch can be introduced later only if corpus scale exceeds a million documents.

## Considered Options

- **Dedicated Meilisearch service**: Rejected for Phase 1 because it adds an extra stateful index to keep transactionally consistent with **Space** ACL changes and document renames/moves.
