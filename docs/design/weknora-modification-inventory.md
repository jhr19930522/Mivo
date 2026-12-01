# Tencent/WeKnora v0.9.1 源码盘点与 Mivo 改动模块清单

> 基线版本：`Tencent/WeKnora v0.9.1`（`upstream/main` commit `f8e683c7`），Go `1.26.0` + Vue `3.5.34` + TDesign Vue Next `1.19.2` + Python `3.10` DocReader + PostgreSQL 17 / ParadeDB `0.25.11` (`pgvector 0.8.4` + `pg_search` + `pg_trgm`) + Redis 7 + MinIO。
>
> 约束依据：[GLOSSARY.md](../../GLOSSARY.md) 与 [docs/adr/0001–0006](../adr/)。

---

## 一、总览：保留复用 vs 改造扩展 vs 裁剪隐藏 vs 新增

| 处置策略 | 模块范围 | 工程判断 |
| --- | --- | --- |
| **直接复用** | PostgreSQL/ParadeDB 混合检索（`halfvec` HNSW + `iterative_scan` + `chinese_lindera` BM25 + RRF + Rerank）、Asynq 6 池异步队列、`robfig/cron`、MinIO/本地存储抽象、PDF.js (`PdfSourceViewer`) + SheetJS (`xlsx`) + Markdown/KaTeX/Code 渲染器、文件夹虚拟路径（`folder_path`）与 `KbFolderTree`、全局 `Cmd+K` 面板骨架、`docreader` 内置 `soffice` 沙箱调用模式、内置 Go MCP Server 框架（`mark3labs/mcp-go`） | 覆盖 Mivo Phase 1 约 **70%+** 底层基础设施，无需重造轮子。 |
| **重点改造** | Space 三层模型与 4 级 Role + 文档上传者归属、Viewer 下载权放开、PostgreSQL 拼音/元数据 `<20ms` 索引、`Cmd+K` 双擎并发搜索、右栏抽屉阅读整合与 Word/PPT 统一走 PDF.js、全局 Tag Dictionary + 开启自动打标全量回溯、Member 级 API Key + Space `External API Exposure` 交集拦截、内置 Go MCP Server 鉴权与工具裁剪、RTX 5060 8G Blackwell 部署配置 | 构成 Mivo 差异化产品体验与企业权限防线的核心增量工作量。 |
| **一期隐藏/关闭** | Chat 对话、ReAct Agent、Auto-Wiki、Automations、Artifacts/Sandbox、Web Search（SearXNG）、GraphRAG（Neo4j）、独立 Python `mcp-server/` 容器（默认不启用，统一走内置 Go MCP）、独立 `kkFileView` 与 `Meilisearch`（不引入） | 通过特性开关/路由守卫关闭，保留上游代码结构以降低未来 `upstream` 安全补丁合并冲突。 |
| **新增模块** | 数据库迁移（`000138+`）、拼音计算服务（Go `pinyin`）、DocReader `ConvertToPDF` gRPC + CJK 字体、全局标准标签词典表与服务、空间全量补打标 Asynq 任务、定时批量索引窗口调度、Member 级 API Key 表与中间件、RTX 5060 8G `docker-compose.mivo.yml` | 均以增量文件/迁移方式接入，避免大面积破坏 WeKnora 原有包边界。 |

---

## 二、逐层源码改动盘点清单

### 2.1 数据库迁移与数据模型层（`migrations/versioned/` & `internal/types/`）

| 现有文件 / 表 | 现状盘点 | Mivo Phase 1 改动动作 | 关联决策 |
| --- | --- | --- | --- |
| `knowledge_bases` (`internal/types/knowledgebase.go`) | 仅有 `type`（`document`/`faq`/`wiki`）、`creator_id`、`auto_tag_config`；无三层空间分类、无对外 API 开关、无索引调度模式 | **新增迁移**：增加 `space_type`（`public_plaza` / `department_project` / `personal_vault`）、`external_api_enabled bool DEFAULT false`、`index_schedule_mode`（`realtime` / `cron`）、`index_cron_expr`；约束 `personal_vault` 强制 `external_api_enabled = false` | ADR-0002, ADR-0005 |
| `tenant_members` (`internal/types/tenant_member.go`) | 仅有 `owner`/`admin`/`contributor`/`viewer` 四级，缺少独立 `editor` 角色；与 `organizations`/`kb_shares` 双套权限模型并存 | **新增迁移 + 扩展**：在 Space 成员模型上补齐 `space_admin` / `editor` / `contributor` / `viewer` 四级映射（支持 `Public Plaza` 对新注册/已有 `Member` 自动赋予 `contributor`） | ADR-0002, Q16 |
| `knowledges` (`internal/types/knowledge.go`) | 已有 `folder_path`、`parse_status`、`file_name`、`file_type`、`file_path`；**缺少**上传者 `creator_id`、拼音检索列、转换后预览 PDF 存储路径 | **新增迁移**：增加 `creator_id varchar(36)`、`pinyin text`、`pinyin_initials varchar(255)`、`preview_pdf_path text`、`preview_status varchar(32)`；在 `(file_name, title, folder_path, pinyin, pinyin_initials)` 建立 `pg_trgm` GIN 索引 | ADR-0002, ADR-0003, ADR-0004 |
| `knowledge_tags` / `knowledge_tag_relations` (`internal/types/tag.go`) | 标签仅挂在单个 KB 下（`knowledge_base_id`），无全局标准标签词典，无标签来源区分（人工 vs AI） | **新增表 + 扩展列**：新增 `global_tag_dictionary`（由 `System Admin` 维护：名称、颜色、分类、描述）；`knowledge_tag_relations` 新增 `source varchar(16)`（`manual` / `ai`）用于防覆盖追加合并 | Q5, Q8 |
| `tenant_api_keys` (`internal/types/tenant_api_key.go`) | 仅绑定 `tenant_id` / `platform`，**无 `user_id` 归属**，无法按个人 `Member` 实时计算可读空间交集 | **新增迁移**：新增 `member_api_keys`（或扩展 `tenant_api_keys` 增加 `owner_user_id` 与 `scope_type='member'`），记录 key hash、加密密文、失效/吊销时间与最近使用时间 | ADR-0005 |
| `embeddings` / `chunks` (`internal/types/chunk.go`) | 已含 `knowledge_base_id`、`knowledge_id`、`halfvec`（含 `1024` 维 HNSW 索引）、`paradedb` BM25、`source_locators json` | **保持主结构不变**；锁定 `dimension = 1024`（`BAAI/bge-m3`），在 Word/PPT 转 PDF 后把转换 PDF 的页码锚点回写至 `source_locators` | ADR-0004, ADR-0006 |

### 2.2 Go 后端业务、权限与检索层（`internal/`）

| 现有目录 / 文件 | 现状盘点 | Mivo Phase 1 改动动作 |
| --- | --- | --- |
| `internal/middleware/auth.go`, `rbac.go`, `kb_access.go`, `api_key_gate.go` | 四层正交鉴权非常完善；`KBAccessRead`/`KBAccessWrite` 负责 KB 访问校验，但基于 `KB.creator_id` 而非 `Document.creator_id` | 1. 扩展 `Member` API Key 解析并挂载 `Member` 身份；<br>2. 新增 `DocumentMutationGuard`：`Space Admin`/`Editor` 可改删空间内任意文档，`Contributor` 仅可改删 `knowledge.creator_id == caller.UserID` 的文档，`Viewer` 只读；<br>3. 严格执行 `External API Exposure` 交集中间件（对外 API / MCP 强制过滤 `external_api_enabled = true AND space_type != 'personal_vault'`） |
| `internal/router/routes_knowledge.go`, `internal/handler/knowledge_download.go` | `GET /knowledge/:id/download` 与 `POST /knowledge-bases/:id/knowledge/batch-download` 当前要求 `Contributor() + KBAccessWrite`，阻止 `Viewer` 下载原文件 | 1. 将单文件下载与批量下载降级放开至 `Viewer() + KBAccessRead`；<br>2. 新增 `GET /api/v1/knowledge/:id/preview-pdf` 输出 Word/PPT 异步转换缓存的 PDF 流 |
| `internal/application/repository/knowledge.go`, `internal/handler/knowledge.go` | `SearchKnowledge` / `SearchKnowledgeInScopes` 使用 `LOWER(file_name) LIKE '%...%'`，无拼音检索、无标签过滤、无 `pg_trgm` 索引加速 | 新增 `FastMetadataSearch`（支持文件名、路径、后缀、标签名、全拼、拼音首字母），基于 `pg_trgm` + `space_id IN (authorized_spaces)` 单次事务查询控制在 `<20ms`；上传/重命名/移动目录时自动刷新 `pinyin` 与 `pinyin_initials` |
| `internal/application/service/knowledge.go`, `internal/router/task.go`, `internal/application/service/knowledge_housekeeping.go` | 上传后无条件立即投递 Asynq `document:process`；已有 6 个 Worker 池与 5 分钟巡检 Cron | 1. 上传落 MinIO + PostgreSQL 事务立即写入元数据与拼音（0 秒可搜文件名）；<br>2. 根据 Space 的 `index_schedule_mode`：实时模式立刻入队，`cron` 模式保留 `pending_index` 由 `robfig/cron` 窗口批量投递；<br>3. 失败落 `failed_index` 不影响浏览/下载，提供手动重试接口与 CPU OCR 并发限流（`1~2`） |
| `internal/application/service/knowledge_auto_tag.go`, `internal/handler/tag.go` | 已有 `KnowledgeAutoTagService`（单文档解析后触发，读 KB 本地标签，不回溯历史文档） | 1. 改为优先读取全局 `Tag Dictionary` + `System Admin` 全局外部 LLM 模型配置（仅抽取目录与前 ~2000 字摘要）；<br>2. 空间管理员开启 `AI Auto-Tagging` 时投递新的 `space:auto_tag_backfill` Asynq 任务遍历存量文档；<br>3. 写回标签时仅追加去重，绝不删除或覆盖 `source='manual'` 的人工标签 |
| `internal/application/service/knowledgebase_search.go` | 已有 `authorizeKBAccess`、`validateSameEmbeddingModel`、混合检索 + Rerank | 1. 在外部 API 调用路径下强制对 `searchKBIDs` 追加过滤 `external_api_enabled = true AND space_type != 'personal_vault'`；<br>2. 允许跨用户可读多 Space 一键检索（用于 `Cmd+K` 全局正文搜索与 MCP 检索） |
| `internal/mcpserver/`, `internal/router/routes_mcp_endpoint.go`, `internal/types/mcp_endpoint_tools.go` | 已内置 Go Streamable HTTP MCP Server（`/mcp/:endpoint_id`），但当前按单个租户静态 `mcp_endpoints` 表鉴权且默认开启 `ask` / `wiki_*` 工具 | 1. 新增统一入口（如 `/mcp`）直接接受 `Authorization: Bearer <member-api-key>`，动态解析该 `Member` 可读且开启 `External API Exposure` 的非私密 Space 列表；<br>2. 一期裁剪工具集，仅暴露只读检索类工具（`list_spaces`、`search_knowledge`、`grep_chunks`、`list_documents`、`read_document`），关闭 `ask`、`wiki_*` 与写入/删除工具 |
| `internal/infrastructure/docparser/` | Go 侧已支持 `mineru`、`mineru_cloud`、`simple`、`builtin`（DocReader gRPC） | 保留可插拔远程 `mineru` HTTP 地址配置；在 Word/PPT 解析流程中调用 DocReader 新增的 `ConvertToPDF` 并将缓存 PDF 存入对象存储，再提取页码级 `source_locators`；为扫描件页面接入本地轻量 CPU OCR Worker（限制并发 `1~2`） |

### 2.3 Python DocReader 微服务层（`docreader/` & `docker/Dockerfile.docreader`）

| 现有文件 | 现状盘点 | Mivo Phase 1 改动动作 |
| --- | --- | --- |
| `docker/Dockerfile.docreader` | 已预装 `libreoffice`、`antiword`、`pypdfium2`、`rapidocr`，**缺少中文字体** | 增加中文字体包（`fonts-noto-cjk` / `fonts-wqy-zenhei`）与 `fc-cache -fv`，确保中文 Word/PPT 转 PDF 无方块乱码 |
| `docreader/proto/docreader.proto`, `docreader/main.py`, `docreader/client/client.go` | 当前仅有 `Read`/`ReadStream`/`PreprocessImage` 等 RPC；LibreOffice 仅用于转 `.docx`/`.pptx`/`.xlsx` | 新增 `ConvertToPDF` RPC（复用 `doc_parser.py`/`ppt_convert.py` 中已验证的 `soffice --headless -env:UserInstallation=<tmp>` 隔离进程组超时封装），将 `.doc`/`.docx`/`.ppt`/`.pptx` 转为缓存 PDF 返回给 Go；同步更新 Go gRPC 客户端 |
| `docreader/parser/pdf_parser.py` | 使用 `pypdfium2` 已实现每页扫描件自动判定与文本页 `page` + `bbox` 提取 | 保持核心逻辑不变；对扫描件分页增加轻量 CPU OCR（`rapidocr`）开关路径并遵守 Worker 并发上限 `1~2` |

### 2.4 Vue 3 前端工作台层（`frontend/`）

| 现有文件 / 模块 | 现状盘点 | Mivo Phase 1 改动动作 |
| --- | --- | --- |
| `frontend/src/router/index.ts`, `stores/menu.ts`, `components/menu.vue`, `config/deploymentCapabilities.ts` | 侧边栏包含新建对话、历史会话、知识库、制品、Agent、自动化、工具箱、组织、设置 | 新增 Mivo 特性开关（`VITE_MIVO_WORKBENCH_ONLY=true`）：隐藏 Chat、Agents、Automations、Artifacts、Toolbox 中与 LLM 强耦合项，隐藏 `KnowledgeBase.vue` 内的 `wiki` / `graph` Tab；默认首屏直达三栏工作台 |
| `frontend/src/views/knowledge/KnowledgeBaseList.vue`, `KnowledgeBase.vue`, `components/KbFolderTree.vue` | 已有知识库列表、左侧目录树、卡片/列表视图、标签筛选 | 重构为类 `ima` 三栏工作台：左栏按「公共知识广场 / 部门与项目空间 / 个人私密库」分组展示空间 + 目录树 + 标签快选；中栏虚拟滚动文档列表（复用 `vue-virtual-scroller`）+ 乐观更新（打标、移目录、重命名瞬时响应，失败自动回滚） |
| `frontend/src/components/GlobalCommandPalette.vue` 及 `GlobalCommandPalette/*` | 已有 `Cmd/Ctrl+K` 面板与 `<t-drawer>` 来源预览，但仅调正文语义检索与会话搜索，无快速元数据搜 | 改为 `80ms` 防抖**双擎并发请求**：上方毫秒级展示 PostgreSQL 元数据秒搜结果（文件名/路径/拼音/标签），下方流式补齐 ParadeDB 混合语义 + Rerank 正文段落命中；移除 Chat/Session 结果组与“发起对话”按钮 |
| `frontend/src/components/doc-content.vue`, `document-preview.vue`, `ChatReferenceSourceView.vue`, `source-preview/PdfSourceViewer.vue` | 已有 `PdfSourceViewer`（`pdfjs-dist` + `TextLayer` 短语标黄）、SheetJS Excel 表格定位、Markdown/Code 高亮；但原 Word/PPT 走 `docx-preview`/`@vue-office/pptx` 且不支持 `.doc`/`.ppt` | 1. 强化中栏收窄 + 右侧同屏抽屉阅读交互（`Esc` 秒关且精准保留中栏滚动位置）；<br>2. PDF 与已转缓存 PDF 的 Word/PPT 统一路由至 `PdfSourceViewer.vue` 实现 `page_no` 跳转 + 文本层淡黄色高亮（扫描页无文本层时降级至页顶提示条）；<br>3. Excel/CSV 沿用 `xlsx` 只读表格 + Sheet/行高亮；Markdown/TXT/Code 沿用原生高亮与行定位 |
| `frontend/src/views/knowledge/settings/*`, `views/settings/*`, `views/integrations/*` | 已有空间设置、成员管理、API Key 与 MCP 集成设置页 | 1. 空间设置页增加「允许对外 API（`External API Exposure`）」（个人私密库置灰禁用）、「AI 自动打标（开启时提示全空间存量补打标）」与「索引调度模式（实时 / Cron）」；<br>2. 系统设置页新增「全局标准标签词典」管理与全局外部打标 LLM 配置；<br>3. 个人/集成设置页改造为 Member 级 `API Key` 管理 + 一键复制 Antigravity / Codex / WorkBuddy / DeepSeek Harness MCP 配置片段 |

### 2.5 部署与 GPU 算力层（`docker-compose*.yml`, `config/`）

| 现有文件 | 现状盘点 | Mivo Phase 1 改动动作 |
| --- | --- | --- |
| `docker-compose.yml`, `config/builtin_models.yaml.example`, `.env.example` | 默认拉起 `frontend`、`app`、`docreader`、`postgres (paradedb)`、`redis`，支持 `minio` profile 与 `builtin_models.yaml` 声明式模型注入 | 新增 `docker-compose.mivo.yml` 与 `.env.mivo.example`：默认开启 `postgres (paradedb)` + `redis` + `minio` + `docreader`（限制 CPU OCR 并发 `1~2`）+ `app` + `frontend` + 本地 RTX 5060 8GB Blackwell (`sm_120`, CUDA 12.8+) `bge-m3` & `bge-reranker-v2-m3` 推理容器（严控 `max-batch-tokens` 防 8G OOM）；不启动 `searxng`、`neo4j`、`langfuse`、`sandbox`、`mcp`（Python） |
