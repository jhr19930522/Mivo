# Mivo（觅知）

<p>
  <img alt="License: MIT" src="https://img.shields.io/badge/license-MIT-blue?style=flat-square">
  <img alt="Go 1.26" src="https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white">
  <img alt="Vue 3.5" src="https://img.shields.io/badge/Vue-3.5-4FC08D?style=flat-square&logo=vuedotjs&logoColor=white">
  <img alt="PostgreSQL 17 / ParadeDB" src="https://img.shields.io/badge/PostgreSQL-17%20%2F%20ParadeDB-4169E1?style=flat-square&logo=postgresql&logoColor=white">
  <img alt="MCP Streamable HTTP" src="https://img.shields.io/badge/MCP-Streamable%20HTTP-6B4FBB?style=flat-square">
</p>

**Mivo（觅知）** 是一套面向企业私有化部署的多人协作 AI 知识库工作台与受控检索底座，基于 [Tencent/WeKnora](https://github.com/Tencent/WeKnora)（`v0.9.1`，MIT License）深度改造而成。

项目聚焦**高速文档发现、在线沉浸阅读、严格空间权限隔离与 AI Agent 受控接入**，并针对本地工作站 **RTX 5060（8 GB 显存，Blackwell `sm_120`）** 进行了全链路显存与并发优化：不部署本地生成式 LLM，将 8 GB 显存专用于常驻 FP16 向量与重排模型，向量维度锁定 `1024` 维以支持后续无缝升级至更高规格 GPU 服务器而零重跑向量。

> [核心特性](#核心特性) · [权限模型](#权限模型) · [技术架构](#技术架构) · [快速启动](#快速启动) · [MCP 与外部 API 接入](#mcp-与外部-api-接入) · [本地开发与测试](#本地开发与测试) · [架构文档](#架构文档)

---

## 核心特性

- **精简三栏知识库工作台**：默认启用 `VITE_MIVO_WORKBENCH_ONLY=true`，剪裁面向最终用户的原生对话/沙箱/Wiki 杂项入口，聚焦“左侧空间与目录树 + 中间文档列表/卡片视图 + 右侧滑出阅读抽屉”的高效工作流。
- **三类空间 × 四级角色 RBAC**（[ADR-0002](./docs/adr/0002-space-level-acl-without-folder-overrides.md)）：
  - **公共知识广场（Public Plaza）**：全员可见，所有登录成员默认拥有 `Contributor` 角色。
  - **部门/项目共享空间（Department/Project Space）**：按成员分配 `Space Admin` / `Editor` / `Contributor` / `Viewer` 角色。
  - **个人私密库（Personal Vault）**：仅归属单个成员本人，他人不可见，且**永久禁止对外 API/MCP 暴露**。
  - 目录（Folder）与标签（Tag）仅用于组织与筛选，不覆写空间权限；支持目录树上传、重命名以及**权限范围内手动删除整个文件夹**（异步清理向量、切片、对象存储文件与预览 PDF）。
- **双擎检索（`Cmd/Ctrl + K`）**（[ADR-0003](./docs/adr/0003-postgres-metadata-search-instead-of-meilisearch.md)）：
  - **极速元数据检索**：基于 PostgreSQL 预计算中文拼音/首字母字段与 `GIN` / `pg_trgm` 索引，无需额外维护 Meilisearch，支持按文件名、路径、扩展名、标签与拼音首字母毫秒级定位。
  - **权限前置过滤的混合语义检索**：结合 ParadeDB `pg_search`（BM25）+ `pgvector`（`halfvec` 1024 维）+ 本地 `BAAI/bge-reranker-v2-m3` 重排，在召回前严格按成员可读空间过滤。
- **统一 PDF 抽屉阅读与搜索高亮锚点**（[ADR-0004](./docs/adr/0004-pdf-conversion-instead-of-kkfileview.md)）：
  - 后端异步将 Word（`.doc` / `.docx`）和 PPT（`.ppt` / `.pptx`）转换为缓存 PDF，前端统一由 `PDF.js` 抽屉阅读器渲染，并支持**从检索结果直接跳转至命中页并黄色高亮锚点原文**；Excel 表格由轻量只读表格组件渲染，省去 `kkFileView` 常驻内存开销。
- **本地 8 GB GPU 稳定运行与索引调度**（[ADR-0006](./docs/adr/0006-local-rtx-5060-8gb-gpu-budget-and-cpu-parsing.md)）：
  - `BAAI/bge-m3`（1024 维 FP16）与 `BAAI/bge-reranker-v2-m3`（FP16）通过 Hugging Face TEI 常驻 GPU 并限制批处理 token 上限；文档解析与扫描 PDF OCR 下沉至 CPU 侧 `docreader`（限制 1–2 worker），并可选配置外部 MinerU HTTP 解析服务。
  - 支持实时索引与定时批量索引模式，提供 `pending_index` / `failed_index` 状态展示、失败重试与后台队列控制。
- **全局标准标签词典 & 空间级 AI 自动打标**：
  - `System Admin` 统一维护全局 **Tag Dictionary** 及外部模型配置（支持 **Google AI Studio / Gemini** 预设以及 OpenAI、DeepSeek、Qwen、智谱、Ollama 等多厂商）。
  - `Space Admin` 可按空间显式开启 **AI Auto-Tagging**（默认关闭），开启后自动回溯补打空间存量文档，并与人工标签合并去重、不覆盖人工标注。
- **内置只读 Go MCP Server 与受控 REST 检索**（[ADR-0005](./docs/adr/0005-external-api-mcp-and-space-exposure-boundary.md)）：
  - 空间级 **External API Exposure** 开关默认关闭；成员签发个人 **API Key** 后，外部工具权限严格锁定在：`成员可读空间 ∩ 已开启 External API Exposure 的空间 ∩ 非 Personal Vault`。
  - 前端设置页内置 Antigravity、Codex、WorkBuddy、DeepSeek Harness 的一键复制配置片段。

---

## 权限模型

权限在 **Space + Role** 边界严格校验（领域术语见 [GLOSSARY.md](./GLOSSARY.md)）：

| 能力 | Space Admin | Editor | Contributor | Viewer |
| --- | :---: | :---: | :---: | :---: |
| 浏览空间、在线阅读、检索与下载文档 | ✅ | ✅ | ✅ | ✅ |
| 上传文档 / 目录树上传 | ✅ | ✅ | ✅ | ❌ |
| 编辑 / 移动 / 重命名目录及任意文档 | ✅ | ✅ | 仅本人上传的文档 | ❌ |
| 删除单篇或批量文档 | ✅ | ✅ | 仅本人上传的文档 | ❌ |
| 手动删除整个文件夹（含子目录） | ✅ | ✅ | 仅当目录下全部文档均由本人上传（否则原子拒绝 `403`） | ❌ |
| 管理空间成员角色、AI 自动打标与对外 API 开关 | ✅ | ❌ | ❌ | ❌ |

---

## 技术架构

`docker-compose.mivo.yml` 采用精简的 8 容器私有化拓扑（移除非一期所需的 `searxng`、`neo4j`、`langfuse`、代码沙箱与独立 Python MCP 服务）：

| 容器名 | 角色 | 技术栈 / 镜像 | 默认端口 |
| --- | --- | --- | --- |
| `Mivo-frontend` | Web 工作台与反向代理 | Vue 3.5 + TypeScript + TDesign + Nginx | `80` |
| `Mivo-app` | 核心后端、任务调度与内置 MCP | Go 1.26 + Gin + Asynq + Streamable HTTP MCP | `8080` |
| `Mivo-docreader` | 文档解析、OCR 与 Office→PDF 转换 | Python gRPC 服务（CPU 并发受控） | `50051`（容器内） |
| `Mivo-postgres` | 关系存储 + 向量 + BM25 + 拼音索引 | `paradedb/paradedb:v0.25.11-pg17` | `5432`（容器内） |
| `Mivo-redis` | 异步解析队列与缓存 | `redis:7.0-alpine` | `6379`（容器内） |
| `Mivo-minio` | 原始文档与缓存预览 PDF 对象存储 | `pgsty/minio` | `127.0.0.1:9000` / `9001` |
| `Mivo-bge-m3` | 本地 GPU 向量模型（1024 维 FP16） | Hugging Face TEI (`120-1.10`) + `BAAI/bge-m3` | `127.0.0.1:8091` |
| `Mivo-bge-reranker` | 本地 GPU 重排模型（FP16） | Hugging Face TEI (`120-1.10`) + `BAAI/bge-reranker-v2-m3` | `127.0.0.1:8092` |

---

## 快速启动

### 环境要求

- [Docker](https://www.docker.com/) 与 [Docker Compose](https://docs.docker.com/compose/)
- 本地 GPU 推理需要 NVIDIA 显卡驱动与 NVIDIA Container Toolkit（默认镜像 `ghcr.io/huggingface/text-embeddings-inference:120-1.10` 面向 RTX 5060 / Blackwell `sm_120`；如使用其他架构 NVIDIA GPU，请在 `.env.mivo` 中替换对应的 `MIVO_TEI_IMAGE`）

### 1. 准备配置文件

```bash
git clone https://github.com/jhr19930522/Mivo.git
cd Mivo

cp .env.mivo.example .env.mivo
# 如需自定义内置向量/重排模型配置，可复制并在 .env.mivo 中设置 MIVO_BUILTIN_MODELS_FILE=./config/builtin_models.mivo.yaml
cp config/builtin_models.mivo.yaml.example config/builtin_models.mivo.yaml
```

编辑 `.env.mivo`，至少修改以下安全配置（不要将 `.env.mivo` 提交到 Git）：

- `JWT_SECRET`、`SYSTEM_AES_KEY`（32 字节）、`SYSTEM_SIGNING_KEY`
- `DB_PASSWORD`、`REDIS_PASSWORD`、`MINIO_ACCESS_KEY_ID`、`MINIO_SECRET_ACCESS_KEY`
- `WEKNORA_BOOTSTRAP_SYSTEM_ADMIN_EMAIL`（首个系统管理员邮箱）
- 如国内网络访问 Hugging Face 较慢，可按需配置 `HF_ENDPOINT`

### 2. 构建并启动服务

> 提示：如需跳过可选的 Rust `anydoc` 编译以加快本地构建速度，可先带 `--build-arg WITH_ANYDOC=0` 构建后端镜像。

```bash
# 方式 A：快速本地构建（跳过可选 Rust anydoc 编译）
docker build -f docker/Dockerfile.app --build-arg WITH_ANYDOC=0 -t wechatopenai/weknora-app:latest .
docker compose -f docker-compose.mivo.yml --env-file .env.mivo build frontend docreader
docker compose -f docker-compose.mivo.yml --env-file .env.mivo up -d --no-build

# 方式 B：直接通过 compose 全量构建并启动
docker compose -f docker-compose.mivo.yml --env-file .env.mivo up -d --build
```

### 3. 访问地址

| 服务 | 地址 |
| --- | --- |
| Mivo Web 工作台 | `http://localhost` |
| 后端健康检查 | `http://localhost:8080/health` |
| 内置只读 MCP 端点 | `http://localhost/mcp`（或 `http://localhost:8080/mcp`） |
| MinIO 控制台 | `http://127.0.0.1:9001` |

常用运维命令：

```bash
# 查看各容器运行与健康状态
docker compose -f docker-compose.mivo.yml --env-file .env.mivo ps

# 停止服务（保留数据卷）
docker compose -f docker-compose.mivo.yml --env-file .env.mivo stop
```

---

## MCP 与外部 API 接入

1. **开启空间暴露**：由 `Space Admin` 在目标空间的设置中显式开启 **External API Exposure**（**Personal Vault** 不可开启）。
2. **签发个人密钥**：成员在「设置 → API Keys」创建个人 **API Key**，并在页面中直接复制目标客户端的 MCP JSON 配置。
3. **接入外部 Agent 工具**：后端内置无状态 Streamable HTTP MCP Server（路径 `/mcp`），使用 `Authorization: Bearer <your-api-key>` 鉴权，例如：

```json
{
  "mcpServers": {
    "mivo": {
      "type": "http",
      "url": "http://localhost/mcp",
      "headers": {
        "Authorization": "Bearer <your-api-key>"
      }
    }
  }
}
```

### 内置只读 MCP 工具清单

| 工具名 | 用途 |
| --- | --- |
| `list_spaces` | 列出当前 API Key 权限交集内可访问的空间及检索能力 |
| `search_knowledge` | 跨已授权且已开启外部暴露的空间执行混合/语义/关键词检索，返回定位锚点与摘录 |
| `grep_chunks` | 按精确字符串或正则表达式匹配切片内容 |
| `list_documents` | 浏览指定空间内的文档列表与基础元数据 |
| `read_document` | 按顺序读取指定文档的文本切片内容 |

同时支持通过同一 Member API Key 调用受控 REST 检索接口：`GET /api/v1/knowledge/search`（元数据/关键词检索）与 `POST /api/v1/knowledge-search`（混合语义检索）。

---

## 本地开发与测试

### 后端（Go 1.26）

```bash
# 运行核心仓储、处理器与路由单元测试
go test -count=1 ./internal/application/repository ./internal/handler ./internal/router
```

### 前端（Vue 3 + Vite + TypeScript）

```bash
cd frontend
npm ci

# 单元测试（含 Space RBAC、目录树、乐观更新、双擎搜索与高亮锚点测试）
npm test

# 6 语言 i18n 完整性与术语一致性校验
npm run check-i18n

# TypeScript 类型检查与生产构建
npm run type-check
npm run build-only
```

---

## 架构文档

- 领域统一语言词典：[GLOSSARY.md](./GLOSSARY.md)
- 总体设计文档：[docs/design/Mivo总体设计文档_V1.0.md](./docs/design/Mivo总体设计文档_V1.0.md)
- 上游改造清单：[docs/design/weknora-modification-inventory.md](./docs/design/weknora-modification-inventory.md)
- 架构决策记录（ADR）：
  - [ADR-0001：基于 Tencent/WeKnora 进行二次开发](./docs/adr/0001-base-on-weknora.md)
  - [ADR-0002：严格在 Space + Role 层级执行 ACL，不做目录覆写](./docs/adr/0002-space-level-acl-without-folder-overrides.md)
  - [ADR-0003：基于 PostgreSQL 拼音 + `pg_trgm` 替代 Meilisearch](./docs/adr/0003-postgres-metadata-search-instead-of-meilisearch.md)
  - [ADR-0004：Word/PPT 转缓存 PDF 统一 `PDF.js` 预览替代 `kkFileView`](./docs/adr/0004-pdf-conversion-instead-of-kkfileview.md)
  - [ADR-0005：通过 MCP + REST 暴露检索并严格校验空间开关边界](./docs/adr/0005-external-api-mcp-and-space-exposure-boundary.md)
  - [ADR-0006：本地 RTX 5060 8 GB 显存预算分配与 CPU 侧文档解析](./docs/adr/0006-local-rtx-5060-8gb-gpu-budget-and-cpu-parsing.md)

---

## 致谢与开源协议

本项目基于腾讯开源的 [Tencent/WeKnora](https://github.com/Tencent/WeKnora) 进行二次开发，遵循原始项目的 **MIT 开源协议**，详见 [LICENSE](./LICENSE)。
