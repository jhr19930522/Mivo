# Mivo Coding Standards

Judgement-call review standards for `/code-review`. Evaluate every section below alongside `GLOSSARY.md` and `docs/adr/`.

## 1. Space & Role Permission Resolution (Fail-Closed)

- **Single permission resolver**: Route every Space Role and access decision through `types.ResolveSpaceMemberRole`, `access.ResolveKB`, and `access.AuthorizeSpaceKBAccessWithContext` (with `SpaceRoles` wired). Flag duplicated `switch kb.SpaceType` trees, caller-side role inference, or ad-hoc `OrgRoleAdmin` fallbacks.
- **Fail-closed default**: `Department/Project Space` and `Personal Vault` resolution must deny access whenever `SpaceRoles` is nil or the caller lacks an authenticated human `Member` identity (empty or synthetic `UserID`).
- **Document ownership boundary**: Apply `SpaceRole.CanMutateDocument` on every Document edit, rename, move, replace, and delete path (`Space Admin`/`Editor` mutate any Document; `Contributor` mutates only Documents where `creator_id == caller.UserID`; `Viewer` is read-only).
- **Personal Vault isolation**: Keep `Personal Vault` strictly creator-only and permanently excluded from **External API Exposure** and MCP, regardless of workspace Role or `System Admin` flags.
- **Default-Space bootstrap**: Confirm workspace bootstrap flows (such as `Public Plaza` auto-provisioning) resolve or assign an effective `Space Admin` (creator, workspace Owner, or `System Admin`, excluding Member `API Key` callers) so a default Space is never left orphaned without an administrator.

## 2. Document Mutation Write-Path Completeness

Verify every Document write path—upload/create, rename/metadata update, Folder move, and file replace—refreshes all coupled derived state in the same flow:

- **Pinyin search index**: Recompute `pinyin` and `pinyin_initials` (`RefreshPinyin()`) whenever `file_name`, `title`, or `folder_path` changes so `<20ms` metadata search remains synchronized.
- **Preview PDF lifecycle**: Remove stale `preview_pdf_path` artifacts and reset preview/parse state cleanly whenever source content is replaced.
- **Index schedule fidelity**: Set `parse_status` and task dispatch according to the owning Space's `index_schedule_mode` (`realtime` enqueues immediate indexing; `cron` persists `pending_index` for scheduled batch dispatch rather than bypassing the window).
- **Uploader attribution**: Persist `creator_id` on Document creation so `Contributor` ownership checks remain deterministic.

## 3. Workbench-Only UI Surface & LLM-Optional Decoupling

- **Single mounting point**: Under `VITE_MIVO_WORKBENCH_ONLY=true`, keep each capability anchored in one UI location (for example, one Space switcher surface rather than duplicate sidebar and header switchers) and keep Phase 1 out-of-scope surfaces (Chat, Agents, Automations, Artifacts, Wiki/Graph tabs) gated off.
- **Non-blocking enrichment**: Keep primary parsing, chunking, and vector indexing decoupled from LLM-dependent sidecars (`summary`, `multimodal` VLM/captioning, and **AI Auto-Tagging**). Documents must reach searchable `completed` state when no local or external chat/VLM LLM is configured.

## 4. Vue SFC Styling Hygiene & Glossary Wording

- **Multi-`<style>` block check**: In large multi-`<style>` SFCs (such as `frontend/src/views/knowledge/KnowledgeBase.vue`, which pairs an unscoped plain-CSS `<style>` block with a `<style scoped lang="less">` block), verify the enclosing tag declares `lang="less"` whenever nested selectors or Less syntax are added.
- **Glossary terminology**: Keep UI copy, i18n strings, and API error messages aligned with `GLOSSARY.md` (and `zh-CN` canonical wording: `公共广场` for **Public Plaza**, `部门/项目空间` for **Department/Project Space**, `个人私密库` for **Personal Vault**). Flag drifted variants such as `个人保险箱` or `个人空间`, and upstream terms (`knowledge base`, `dataset`, `workspace`, `tenant`) leaking into Mivo user-facing copy.

## 5. Large-Diff Review Checklist (>50 Files)

Run this cross-cutting sweep on any diff spanning more than 50 files or touching backend, frontend, and deploy layers together:

- **Cross-layer status-enum sweep**: Trace every added or renamed `parse_status`, `preview_status`, and `summary_status` value across Go types, SQL migrations/queries, Asynq workers, and frontend status helpers.
- **Proxy & build-arg parity**: Confirm route prefixes, auth/streaming headers, and build-time flags align across `frontend/vite.config.ts`, `frontend/nginx.conf`, `frontend/nginx-api-proxy.conf`, `frontend/Dockerfile`, and `docker-compose.mivo.yml`.
- **Bootstrap & RBAC matrix**: Walk a fresh workspace bootstrap and verify all four Roles (`Space Admin`, `Editor`, `Contributor`, `Viewer`) plus Member `API Key` callers across all three Space tiers (`Public Plaza`, `Department/Project Space`, `Personal Vault`) for read, download, upload, own/other-Document mutation, Space settings, and external retrieval.
