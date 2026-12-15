# Expose Knowledge Retrieval via MCP + REST Across Team-Shared and Opt-In Spaces

Mivo's external programmatic interface targets AI agent tools (such as Antigravity, Codex, WorkBuddy, and DeepSeek Harness) through an **MCP Server** alongside native REST retrieval endpoints, rather than building a separate proxy gateway for raw `/v1/embeddings` and `/v1/rerank` endpoints or an intranet bypass endpoint in Phase 1. Every external call authenticated by a **Member**'s personal **API Key** is read-only and dynamically pre-filtered to non-**Personal Vault** **Space**s that are either (a) shared to any **Team** (`organizations` / `kb_shares`) the **Member** belongs to, or (b) owned/readable **Space**s with **External API Exposure** explicitly enabled—so joining a **Team** automatically makes that **Team**'s shared **Space**s queryable from the **Member**'s single personal **API Key** without workspace switching. Across multi-**Space** retrieval, duplicate **Document**s (matching `file_hash` + chunk `content_hash`) are deduplicated before RRF fusion and reranking so duplicate files never stack weight or consume extra TopK slots. The corpus vector space stays locked to `BAAI/bge-m3` (1024 dimensions).

## Considered Options

- **Unified raw `/v1/embeddings` + `/v1/rerank` proxy gateway**: Deferred to keep Phase 1 focused on permissioned knowledge retrieval and agent MCP integration.
- **Intranet unified search endpoint bypassing External API Exposure**: Deferred until cross-system intranet consumers are onboarded.
- **Allowing Personal Vaults over External API**: Rejected in Phase 1 to eliminate accidental leakage of private notes into third-party agent sessions.
