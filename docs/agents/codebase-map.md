# Mivo Codebase Map

Hotspot navigation map for Mivo modules layered on top of WeKnora. Check `GLOSSARY.md` and `docs/adr/` for domain rules behind these boundaries.

## 1. Model Providers, Catalog & Global Tag Dictionary

- `internal/models/providers/` — provider definitions and default configs (`definition.go`, `huggingface_tei.go`, `openai.go`, `deepseek.go`, `aliyun.go`, `siliconflow.go`, `builtin.go`).
- `internal/models/catalog/` — declarative model catalog registry and loader (`catalog.go`, `loader.go`).
- `internal/models/api/` — shared HTTP/SSE transport, credentials, embeddings, rerank, batching, retry, and usage accounting (`transport.go`, `embeddings.go`, `rerank.go`, `sse.go`, `credentials.go`).
- `internal/models/vlm/` — VLM/multimodal remote API and Ollama adapters (`vlm.go`, `remote_api.go`, `ollama.go`, `concurrency_wrapper.go`).
- `frontend/src/components/ModelEditorDialog.vue` — model credential and parameter editor dialog.
- `frontend/src/views/system/TagDictionarySettings.vue` + `frontend/src/views/system/tagDictionaryState.ts` — **System Admin** global **Tag Dictionary** management UI and validation state.

## 2. Space RBAC, Member API Keys & Built-in Go MCP

- `internal/types/space.go` — canonical `SpaceType`, `SpaceRole`, `CanMutateDocument`, `ResolveSpaceMemberRole`, and `IsPublicPlazaWorkspaceAdmin`.
- `internal/application/access/` — Gin-free permission resolution (`knowledgebase.go` `ResolveKB`, `kb_search.go` `AuthorizeSpaceKBAccessWithContext`, `ownership.go`, `kb_write.go`, `fail_closed_audit_test.go`; overview in `internal/application/access/README.md`).
- `internal/application/service/space_member.go` — default `Public Plaza` / `Personal Vault` provisioning, `ResolveEffectiveRole`, and Space **Member** **Role** CRUD.
- `internal/application/service/member_api_key.go` — Member **API Key** lifecycle, SHA-256 verification, and live **External API Exposure** intersection (`readable ∩ external_api_enabled ∩ !personal_vault`).
- `internal/middleware/api_key_gate.go` + `internal/middleware/mcp_member_auth.go` — shared REST/MCP Member API Key verifier (`resolveMemberAPIKeySession`) and Phase 1 read-only route allowlist enforcement.
- `internal/mcpserver/` — built-in Go Streamable HTTP MCP server (`member_server.go` read-only tools `list_spaces`, `search_knowledge`, `grep_chunks`, `list_documents`, `read_document`; `server.go`, `scope.go`, `member_mcp_test.go`).
- `internal/router/routes_*.go` — domain-split Gin routes (`routes_knowledge.go`, `routes_auth_tenant.go`, `routes_mcp_endpoint.go`, `routes_infra.go`) plus full-router allowlist audit in `internal/router/router_member_api_key_audit_test.go`.
- `internal/testutil/mivosqlite/schema.go` — canonical in-memory SQLite DDL harness for repository and handler tests (verified against GORM models and Mivo migrations by `internal/application/repository/mivo_sqlite_schema_test.go`).

## 3. Document Indexing, Preview PDF, Pinyin Search & Frontend Status

- `internal/application/service/knowledge*.go` — **Document** write and pipeline modules: creation (`knowledge_create.go`), metadata/Folder mutations (`knowledge_write.go`), replacement (`knowledge_replace.go`), move/clone (`knowledge_clone_move.go`), primary parse/index (`knowledge_process.go`), post-process enrichment (`knowledge_post_process.go`), **AI Auto-Tagging** & backfill (`knowledge_auto_tag.go`), housekeeping (`knowledge_housekeeping.go`).
- `internal/application/service/indexscheduler/scheduler.go` — Space `cron` index-window dispatcher (`pending_index` → `document:process`).
- `internal/application/service/previewpdf/` — Office-to-PDF preview generation (`pipeline.go`) and page-anchor remapping (`anchors.go`).
- `internal/sourceloc/` — chunk-to-page/bbox alignment and PDF page locator extraction (`align.go`, `assign.go`, `office.go`, `pdf_pages.go`, `remap.go`).
- `internal/utils/pinyin/pinyin.go` + `internal/application/repository/knowledge.go` — full-pinyin/initial computation and `<20ms` PostgreSQL `pg_trgm` metadata search.
- `docreader/parser/office_pdf.py` — isolated headless LibreOffice (`soffice`) Word/PPT-to-PDF converter invoked over gRPC.
- `frontend/src/utils/knowledgeProcessingStatus.ts` — single source of truth for frontend `parse_status` predicates (`pending_index`, `failed_index`, legacy `pending`, `failed`), compatibility-re-exported by `frontend/src/views/knowledge/documentIndexStatus.ts` and guarded by `frontend/src/views/knowledge/parseStatusGuard.test.mjs`.

## 4. Workbench UI & SFC Host Testing

- `frontend/src/views/knowledge/KnowledgeBase.vue` — main three-pane workbench SFC (~4.5k lines):
  - `<script setup lang="ts">` — Space RBAC gates, Folder/Tag filters, optimistic mutations, and polling.
  - `<template>` — breadcrumb/toolbar header, `WorkbenchLeftPane`, `DocumentCardView` / virtualized `DocumentListView`, docked vs overlay `DocContent`, and `KnowledgeBaseEditorModal`.
  - **Multi-`<style>` layout** — an unscoped plain-CSS `<style>` block precedes `<style scoped lang="less">`; place nested Less rules exclusively inside the `lang="less"` block.
- `frontend/src/views/knowledge/components/WorkbenchLeftPane.vue` — left rail combining three-tier Space grouping (`frontend/src/views/knowledge/spaceGrouping.ts`), Folder tree, and Tag filter.
- `frontend/src/components/DocDrawerShell.vue` — shared reading shell used by `frontend/src/components/doc-content.vue` to switch between docked right-hand pane (`docked=true`) and overlay `<t-drawer>`.
- `frontend/src/components/GlobalCommandPalette.vue` — `Cmd/Ctrl+K` dual-engine search palette (fast metadata search + hybrid semantic search).
- `frontend/src/config/mivoMode.ts` — `VITE_MIVO_WORKBENCH_ONLY` (default `true`) feature gating without deleting upstream code: hides Agents, Automations, Artifacts, Toolbox, Wiki/Graph tabs, Assistant, `weknoracloud`, and all 7 upstream publish integrations (`integration-{im,embed,api,mcpserver,cli,chrome,claw}`); keeps Chat un-gated for Regulatory Review Mode and keeps native `member-api-keys` (`/mcp`).
- `frontend/src/test-utils/vueFixture.ts` — shared headless Vue SFC test harness (`loadSfcView` / `mountSfcView`). Compiled SFCs auto-resolve top-level `./`, `../`, and `@/` TS/JS imports and stub `.vue` children; keep imports inside pure `.ts` helper modules relative (`./`, `../`) so Node `tsx --test` / `createRequire` resolves transitive dependencies without Vite alias hooks.

## 5. Regulatory Mode, Clause Graph & Reranker Training Loop (Wave 1 & 2)

Design decisions, locked invariants, and Wave 3 backlog live in `docs/design/regulation-agent-platform.md` (terminology in `GLOSSARY.md`, GPU/training/reranker decisions in `docs/adr/0006`–`0008`).

- **Migrations & schema**: `migrations/versioned/000144_mivo_regulation_mode.{up,down}.sql` (Document metadata columns, `regulation_clauses`, `supersede_candidates`) and `000145_mivo_regulation_training.{up,down}.sql` (`clause_relations`, `citation_corrections`, `training_samples`, `golden_items`, `training_exports`, `model_versions`), mirrored in `internal/testutil/mivosqlite/schema.go`.
- **Types & repositories**: `internal/types/regulation.go`, `internal/types/regulation_wave2.go`, `internal/types/interfaces/regulation*.go`, `internal/application/repository/regulation.go` (`UpsertSupersedeCandidate` unordered-pair self-healing, `OrientSupersedeCandidate`, hydrated `effective_date` / `doc_number` / `recommended_new_knowledge_id`), and `internal/application/repository/regulation_wave2.go`.
- **Structure-aware slicing**: `internal/infrastructure/chunker/regulation_splitter.go` (`StrategyRegulation` in Go, not vendored Rust `anydoc`): statutes (`第X条`), 1104 filing instructions (`[1.1.1 ...]`), official notices (`一、`/`（一）`), chapter-independent `ClauseKey`s, TOC skip, `javascript:void(0);` & `~~` strikethrough stripping, format-normalized `ContentHash`.
- **Backend services & Asynq sidecars**:
  - `internal/application/service/regulation/` — `clause.go`, `metadata.go`, `scheduler.go`, `filter.go`, `review_prompt.go`, `service.go`, `supersede.go` (symmetric `orderSupersedePair` by later `effective_date`, same-`doc_number` → `duplicate`, `title_similarity > 0.90` → auto-disable redundant copy with `system:auto_dedup`), `enrich.go`, `tables.go` (dual-layer `regulation_table` + indexed `table_summary`), `relations.go` (1–2 hop fail-closed expansion, cap 5), `correction.go`, `synthesis.go` (3-layer hard-negative filter), `training.go` (Golden-isolated export, safe archive extraction with `0755` chmod, Golden gatekeeper), `reranker_client.go`.
  - `internal/application/service/knowledge_regulation.go` — unified handler for `regulation:{backfill,metadata,supersede,enrich,tables,relations}`; `handleMetadata` chains `regulation:supersede` strictly after persisting metadata; `disableDuplicateDocument` deactivates `knowledges.enable_status`, `chunks.is_enabled`, and `embeddings.is_enabled`.
  - `internal/application/service/knowledge_training.go` — handler for `regulation:{synthesize,mine_negatives}`.
  - `internal/application/service/chat_pipeline/{merge,into_chat_message}.go` — injects 1–2 hop clause relations during merge (DI-wired with `SetClauseRelationRepository` and `SetKnowledgeRepository` in `internal/container/container.go`).
- **Deterministic tool**: `internal/agent/tools/rule_calc.go` — pure-Go `ratio_threshold` (`math/big.Rat`), `date_window`, and bounded `formula_verify` (no Python sandbox).
- **REST routes & handlers**: `internal/handler/regulation.go` + `internal/router/routes_regulation.go` and `internal/handler/training.go` + `internal/router/routes_training.go` (all 17 `/api/v1/training/*` routes System Admin only; all regulation & training routes excluded from Member API Key allowlist).
- **Cloud trainer & local hot-reloadable reranker**: `trainer/` (`dataset.py`, `train_reranker.py`, `package_weights.py`) for rented cloud GPU fine-tuning of `BAAI/bge-reranker-v2-m3`; `mivo-reranker/` (`Dockerfile` cu128/`sm_120`, `model_manager.py`, `app.py`) dual-slot TEI-compatible `POST /rerank` with fail-closed `X-Internal-Token` management endpoints.
- **Frontend UI**: `frontend/src/api/{regulation,training}.ts`, `frontend/src/views/chat/review/` (two-pane review + anchor highlighting), `frontend/src/components/CitationCorrectionModal.vue`, `frontend/src/views/knowledge/components/SupersedeCandidatesDrawer.vue` (effective dates, later-date recommendation badge, swap toggle sending explicit `old_knowledge_id`), `frontend/src/views/knowledge/regulationDisplay.ts`, and `frontend/src/views/system/training/` (System Admin console).
