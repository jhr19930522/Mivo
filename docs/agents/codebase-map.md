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
- `frontend/src/test-utils/vueFixture.ts` — shared headless Vue SFC test harness (`loadSfcView` / `mountSfcView`). Compiled SFCs auto-resolve top-level `./`, `../`, and `@/` TS/JS imports and stub `.vue` children; keep imports inside pure `.ts` helper modules relative (`./`, `../`) so Node `tsx --test` / `createRequire` resolves transitive dependencies without Vite alias hooks.
