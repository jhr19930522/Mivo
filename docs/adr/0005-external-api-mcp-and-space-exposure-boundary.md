# Expose Knowledge Retrieval via MCP + REST Under Strict Space Opt-In

Mivo's external programmatic interface targets AI agent tools (such as Antigravity, Codex, WorkBuddy, and DeepSeek Harness) through an **MCP Server** alongside native REST retrieval endpoints, rather than building a separate proxy gateway for raw `/v1/embeddings` and `/v1/rerank` endpoints or an intranet bypass endpoint in Phase 1. Every external call authenticated by an **API Key** is pre-filtered strictly to the intersection of the owning **Member**'s readable **Space**s, **Space**s with **External API Exposure** enabled, and non-**Personal Vault** **Space**s, while the corpus vector space stays locked to `BAAI/bge-m3` (1024 dimensions).

## Considered Options

- **Unified raw `/v1/embeddings` + `/v1/rerank` proxy gateway**: Deferred to keep Phase 1 focused on permissioned knowledge retrieval and agent MCP integration.
- **Intranet unified search endpoint bypassing External API Exposure**: Deferred until cross-system intranet consumers are onboarded.
- **Allowing Personal Vaults over External API**: Rejected in Phase 1 to eliminate accidental leakage of private notes into third-party agent sessions.
