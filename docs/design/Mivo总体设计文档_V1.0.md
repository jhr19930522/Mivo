# （Mivo 觅知企业级 AI 知识库系统项目）详细设计文档

## 第1部分：总体设计

**（版本号：V1.0）**

- **设计单位（盖章）**：内部研发团队（待填写）
- **联系人**：项目负责人（待填写）
- **联系电话**：待填写
- **编制时间**：2026年12月01日

---

## 第一部分 详细设计文档封面说明

- **项目名称**：Mivo（觅知）企业级 AI 知识库系统（Phase 1）
- **版本号**：`V1.0`（初审基线版本，对应已完成架构评审与源码盘点的 Phase 1 实施方案；后续评审修订依次递增次版号如 `V1.1`）
- **设计单位**：企业内部研发团队
- **编制时间**：2026年12月01日
- **编制原则说明**：本文档严格遵循上传的《详细设计文档 第1部分：总体设计》模板结构编制。由于本项目属于**企业内部私有化部署知识库系统**，不涉及省级政务云或一体化政务数据基础平台，模板中专属政务平台的章节均按规范**保留标题名称**并明确注明“本项目不涉及”或结合企业私有化场景作等效说明。

---

## 第二部分 变更记录

| 序号 | 版本号 | 修改日期 | 修改人 | 修改内容 | 审核人 |
| --- | --- | --- | --- | --- | --- |
| 1 | V1.0 | 2026-12-01 | 架构设计组 | 完成基于 `Tencent/WeKnora v0.9.1` 的 Mivo Phase 1 总体设计初稿编制（含领域词典、ADR-0001~0006、源码盘点与接口/库表规划） | 待审核 |

---

## 第三部分 总体设计内容编写说明

### 目录

- **第一章 引言**（1.1 编写目的 / 1.2 背景 / 1.3 定义 / 1.4 标准规范 / 1.5 参考资料 / 1.6 设计文档组成说明）
- **第二章 总体架构**（2.1 部门数字化整体设计 / 2.2 业务架构 / 2.3 应用架构 / 2.4 数据架构 / 2.5 技术架构 / 2.6 部署架构 / 2.7 安全设计 / 2.8 集约化设计 / 2.9 非功能设计 / 2.10 运维监控设计）
- **第三章 系统功能设计**（3.1 整体功能结构 / 3.2 子系统清单 / 3.3 功能模块清单）
- **第四章 数据库设计**（4.1 部门信创数据库设计 / 4.2 数据库详细设计 / 4.3 数据共享设计）
- **第五章 组件设计**（5.1 组件复用清单 / 5.2 组件沉淀清单）
- **第六章 集成与接口设计**（6.1 集成系统及硬件一览 / 6.2 接口清单）
- **第七章 附件**

---

## 第一章 引言

### 1.1 编写目的

本文档是《Mivo（觅知）企业级 AI 知识库系统详细设计文档》的**第1部分：总体设计**，旨在从业务、应用、数据、技术、部署、安全、非功能与接口集成等维度，明确 Mivo Phase 1 基于 `Tencent/WeKnora v0.9.1`（MIT 协议）进行二次开发的总体蓝图与工程边界。

**预期读者**：项目决策人、架构师、Go 后端研发工程师、Vue 3 前端研发工程师、Python 文档解析工程师、测试与运维工程师，以及参与自动化编码协作的 AI Agent。

### 1.2 背景

企业日常运营沉淀了大量规章制度、项目方案、技术文档、电子表格与扫描资料，当前存在以下痛点：

1. **分散存储、难找难搜**：文件散落在个人电脑与聊天记录中，缺乏既能按文件名/拼音首字母毫秒级定位（类 Everything）、又能按语义理解正文段落的统一检索入口。
2. **阅读流割裂**：常规网盘或知识库预览 Office/PDF 文档跳转繁琐，且无法从搜索结果直接跳到对应页并高亮命中原文。
3. **权限边界与 AI 接入矛盾**：员工与外部 AI Agent 工具（Antigravity、Codex、WorkBuddy、DeepSeek Harness 等）迫切需要检索公司知识，但若无严格的空间级权限前置过滤与私密库隔离，极易引发越权召回与私密资料泄漏。
4. **本地硬件约束**：一期采用本地工作站 **RTX 5060（8 GB 显存）** 启动，必须在有限显存下稳定保障高质量向量检索与重排，不部署本地生成式大语言模型（LLM），同时保证向量维度锁定 `1024` 维以支持未来无缝迁移至 16G/24G 正式服务器而零重跑向量。

**任务目标**：基于 `Tencent/WeKnora v0.9.1` 渐进式二次开发，快速交付一个轻盈流畅、权限严密、支持本地 8G 显存稳定运行并原生支持 MCP Agent 接入的企业级 AI 知识库工作台 **Mivo（觅知）**。

### 1.3 定义

本系统严格遵循根目录 [GLOSSARY.md](../../GLOSSARY.md) 的统一领域语言：

| 术语 / 缩略语 | 中文释义 | 定义说明 |
| --- | --- | --- |
| **Mivo（觅知）** | 觅知知识库 | 企业私有化多人协作 AI 知识库工作台与受控检索底座 |
| **Space** | 空间 | 顶层内容隔离与访问控制边界，分为 **Public Plaza**、**Department/Project Space**、**Personal Vault** 三类 |
| **Public Plaza** | 公共知识广场 | 全员可见的企业公共 **Space**，所有登录 **Member** 默认拥有 *Contributor* 角色 |
| **Department/Project Space** | 部门/项目共享空间 | 面向特定部门或项目的共享 **Space**，通过 **Role** 分配成员权限 |
| **Personal Vault** | 个人私密库 | 归属单个 **Member** 的私密 **Space**，他人不可见且永久禁止对外 API/MCP 暴露 |
| **Member** | 成员 | Mivo 中的认证用户，可在多个 **Space** 中持有不同 **Role** |
| **Role** | 角色 | 成员在单个 **Space** 内的权限等级：**Space Admin**、*Editor*、*Contributor*、*Viewer* |
| **Folder** | 目录 | 位于 **Space** 内部的虚拟树形分类路径，仅用于导航与筛选，不覆写空间权限 |
| **Document** | 文档 | 单个上传文件及其解析元数据与切片集合，唯一归属于一个 **Space** |
| **Chunk** | 切片 | 从 **Document** 解析切分出的索引文本段落，携带所属 **Space** 标识与定位锚点 |
| **Tag / Tag Dictionary** | 标签 / 标准标签词典 | 挂载于 **Document** 的结构化标签；标准标签词典由 **System Admin** 全局统一维护 |
| **AI Auto-Tagging** | AI 自动打标 | 空间级显式开启（Opt-in）的外部 LLM 摘要打标策略；开启时自动回溯空间全量文档，与人工标签追加去重合并 |
| **External API Exposure** | 对外 API 开关 | 空间级显式开关（默认关闭，个人私密库永久关闭），控制是否允许外部工具通过 API/MCP 检索该空间 |
| **API Key** | 访问密钥 | 由 **Member** 签发的外部调用凭证，权限严格取 `成员可读空间 ∩ 开启 External API Exposure ∩ 非个人私密库` |
| **MCP** | Model Context Protocol | 面向 AI Agent 工具的标准化上下文与工具调用协议（本系统采用内置 Go Streamable HTTP/SSE MCP Server） |
| **BM25 / RRF** | 关键词相关性 / 倒排融合 | ParadeDB `pg_search` 中文分词关键词评分算法与向量/关键词双路倒数排序融合算法 |
| **TEI** | Text Embeddings Inference | 高吞吐向量化与重排模型推理服务 |

### 1.4 标准规范

本项目参照执行以下国家与行业技术标准：

- 《计算机软件文档编制规范》（GB/T 8567-2006）
- 《信息安全技术 网络安全等级保护基本要求》（GB/T 22239-2019）
- 《信息安全技术 网络安全等级保护安全设计技术要求》（GB/T 25070-2019）
- 《信息系统灾难恢复规范》（GB/T 20988-2007）
- OpenAI HTTP API 兼容协议规范、Model Context Protocol（MCP）规范、MIT 开源许可证条款

> 注：模板示例中的省级《一体化数据基础平台》系列政务规范，本项目不涉及。

### 1.5 参考资料

1. `Tencent/WeKnora v0.9.1` 官方开源仓库（`https://github.com/Tencent/WeKnora`，MIT License）
2. 项目领域词典：[GLOSSARY.md](../../GLOSSARY.md)
3. 架构决策记录集合：[docs/adr/0001–0006](../adr/)
4. 源码盘点与改动模块清单：[weknora-modification-inventory.md](./weknora-modification-inventory.md)
5. Phase 1 需求规格说明书与垂直切片工单：`.scratch/mivo-phase1/spec.md` 及 `.scratch/mivo-phase1/issues/01–09`

### 1.6 设计文档组成说明

为更好指导项目设计与实施，详细设计规划如下六个部分（本文档为第1部分）：

- **第1部分：总体设计**（本文档）：Mivo 项目的总体架构、技术路线、安全部署、库表与接口总览。
- **第2部分：功能设计**：三栏工作台、权限模型、`Cmd+K` 双擎检索、抽屉阅读与高亮锚点、AI 打标与 MCP 管理细化设计（可结合 `.scratch/mivo-phase1/spec.md` 与工单演进）。
- **第3部分：数据库设计**：PostgreSQL 17 / ParadeDB 迁移脚本、表字段与索引详细设计。
- **第4部分：组件设计**：复用 WeKnora 底座组件与 Mivo 沉淀业务/技术组件详细说明。
- **第5部分：部署设计**：本地 RTX 5060 8G Docker Compose 部署与二期 16G 显存服务器迁移方案。
- **第6部分：集成与接口设计**：REST API 契约与 MCP Server 工具协议规范。

---

## 第二章 总体架构

总体架构设计参考 TOGAF 方法论，围绕**业务架构、应用架构、数据架构、技术架构、部署架构与安全运维体系**展开。

### 2.1 部门数字化整体设计

> 说明：模板原“政务服务 / 执法监管 / 运行管理 / 全省一体化数据基础平台”属于政务场景，**本项目为企业内部私有化 AI 知识库，不涉及政务一体化平台**。以下结合企业内部数字化协同场景说明 Mivo 在企业信息架构中的定位：

```mermaid
flowchart TD
    subgraph Enterprise["企业内部数字化知识协同全景"]
        direction LR
        S1["企业制度与公共知识沉淀 - (Public Plaza)"]
        S2["部门与项目资产协作 - (Department/Project Space)"]
        S3["个人知识整理与速查 - (Personal Vault)"]
        S4["研发与业务 Agent 知识赋能 - (MCP Server / REST)"]
    end

    subgraph Core["Mivo (觅知) 企业级 AI 知识中台"]
        direction LR
        C1["三层空间与四级 RBAC 治理"]
        C2["PostgreSQL 拼音秒搜 + ParadeDB 混合语义召回"]
        C3["统一 PDF.js 抽屉预览与高亮锚点"]
        C4["全局词典 + Opt-in AI 自动打标"]
    end

    subgraph Infra["本地私有化基础设施"]
        I1["Docker 容器宿主机 + 本地 RTX 5060 8GB GPU (Embedding/Rerank)"]
    end

    Enterprise --> Core --> Infra
```

### 2.2 业务架构

#### 2.2.1 业务架构全景图

```mermaid
flowchart LR
    subgraph Upstream["上游输入"]
        U1["企业员工本地文档 - (PDF/Word/PPT/Excel/MD/代码)"]
        U2["外部商业 LLM API - (仅 Opt-in 摘要打标)"]
        U3["可选远程 MinerU 服务 - (重型复杂版面按需)"]
    end

    subgraph Runtime["核心业务运行价值流"]
        direction LR
        B1["1. 文档上传与 - 0 秒元数据入库"] --> B2["2. 异步/Cron 解析 - 转 PDF 与向量化"] --> B3["3. 权限穿透双擎检索 - (拼音秒搜 + 语义重排)"] --> B4["4. 抽屉阅读高亮与 - 标签治理闭环"]
    end

    subgraph Downstream["下游赋能"]
        D1["员工日常极速查档与下载"]
        D2["AI 编程与办公 Agent - (Antigravity / Codex / WorkBuddy / DeepSeek Harness)"]
        D3["二期预留: 智勤 OA 协同"]
    end

    subgraph Objects["核心业务对象"]
        O1["Space / Member / Role"]
        O2["Folder / Document / Chunk"]
        O3["Tag / Tag Dictionary / API Key"]
    end

    Upstream --> Runtime --> Downstream
    Objects --> Runtime
```

#### 2.2.2 用户对象分析

| 角色（Role） | 用户对象 | 使用业务功能说明 |
| --- | --- | --- |
| **System Admin（系统管理员）** | IT / 平台运维负责人 | 管理全局系统设置、全局外部商业 LLM 打标凭证、公司级 **Tag Dictionary**（标准标签词典）、模型配置、队列巡检与全局审计日志 |
| **Space Admin（空间管理员）** | 部门负责人 / 项目经理 / 公共广场维护员 | 管理所属 **Space** 的成员与 **Role** 分配；读写/删改空间内所有 **Document** 与 **Folder**；显式开关本空间的 **AI Auto-Tagging**（含存量全量补打标）、**External API Exposure** 与索引调度模式（实时/Cron） |
| **Editor（编辑者）** | 部门核心骨干 / 文档管理员 | 在授权 **Space** 内查看、下载、上传、编辑、移动与删除**任意** **Document**，管理目录与手动标签 |
| **Contributor（贡献者）** | 全体登录员工（**Public Plaza** 默认角色）及普通部门成员 | 在授权 **Space** 内查看、下载所有 **Document**；上传新 **Document**；**仅可编辑或删除本人上传的 Document** |
| **Viewer（查阅者）** | 跨部门协作者 / 只读观察员 | 在授权 **Space** 内使用 `Cmd+K` 与空间检索、在线抽屉阅读与下载原文件；无上传、编辑或删除权限 |
| **外部 AI Agent 工具** | Antigravity / Codex / WorkBuddy / DeepSeek Harness | 凭成员签发的 **API Key** 连接内置 **MCP Server** 或 REST 检索接口，在 `成员可读 ∩ 开启 External API Exposure ∩ 非 Personal Vault` 范围内执行只读检索 |

#### 2.2.3 业务环境图

```mermaid
flowchart LR
    M1["System Admin"] --> SYS["Mivo (觅知) 知识库系统"]
    M2["Space Admin / Editor"] --> SYS
    M3["Contributor / Viewer"] --> SYS

    SYS --> EXT1["本地 RTX 5060 GPU 推理服务 - (bge-m3 / bge-reranker-v2-m3)"]
    SYS --> EXT2["外部商业 LLM API - (仅 Opt-in 自动打标)"]
    SYS --> EXT3["可选远程 MinerU 服务 - (按需配置)"]
    EXT4["AI Agent 工具 - (Antigravity / Codex / WorkBuddy / DeepSeek Harness)"] -->|MCP HTTP/SSE + Bearer API Key| SYS
```

#### 2.2.4 业务功能分解图

```mermaid
flowchart TD
    ROOT["Mivo (觅知) 企业级 AI 知识库系统"]
    ROOT --> SUB1["空间与权限管理子系统"]
    ROOT --> SUB2["文档工作台与在线阅读子系统"]
    ROOT --> SUB3["极速双擎检索子系统"]
    ROOT --> SUB4["解析调度与标签治理子系统"]
    ROOT --> SUB5["对外 MCP 与 API 检索子系统"]

    SUB1 --> F11["三层 Space 管理"]
    SUB1 --> F12["四级 Role 与上传者归属校验"]
    SUB1 --> F13["Member 账号认证与审计日志"]

    SUB2 --> F21["类 ima 三栏工作台与虚拟列表"]
    SUB2 --> F22["Folder 树管理与乐观更新"]
    SUB2 --> F23["同屏抽屉阅读 (PDF.js/Excel/MD)"]
    SUB2 --> F24["搜索命中黄色高亮锚点定位"]

    SUB3 --> F31["PG 拼音/文件名 <20ms 秒搜"]
    SUB3 --> F32["ParadeDB 向量+BM25+Rerank 检索"]
    SUB3 --> F33["全局 Cmd+K 双擎并发面板"]

    SUB4 --> F41["0 秒落盘 + 实时/Cron 调度队列"]
    SUB4 --> F42["Word/PPT 异步转 PDF 与 CPU OCR"]
    SUB4 --> F43["全局 Tag Dictionary 与 Opt-in 全量补打标"]

    SUB5 --> F51["Space 对外 API 开关与个人库隔离"]
    SUB5 --> F52["Member API Key 签发与吊销"]
    SUB5 --> F53["内置 Go MCP Server (只读工具集)"]
```

### 2.3 应用架构

下图区分了**复用 `Tencent/WeKnora v0.9.1` 底座能力**（蓝色）与 **Mivo Phase 1 自建/二开增强模块**（黄色）：

```mermaid
flowchart TD
    classDef base fill:#dbeafe,stroke:#2563eb,color:#1e3a8a
    classDef custom fill:#fef3c7,stroke:#d97706,color:#78350f

    subgraph Entry["服务入口层"]
        E1["Mivo Web 工作台 (Vue 3 SPA / Nginx)"]:::custom
        E2["内置 MCP Server (/mcp HTTP/SSE)"]:::custom
        E3["REST API (/api/v1)"]:::base
    end

    subgraph App["业务应用层 (Go 1.26 / Gin)"]
        A1["三层 Space 与四级 Role 权限引擎"]:::custom
        A2["PG 拼音 <20ms 元数据秒搜服务"]:::custom
        A3["ParadeDB 混合检索 + RRF + Rerank"]:::base
        A4["全局 Tag Dictionary 与空间全量补打标"]:::custom
        A5["异步/Cron 索引调度与失败重试"]:::custom
        A6["Member API Key 与 External API 守卫"]:::custom
        A7["WeKnora 隐藏模块 (Chat/Agent/Wiki 关闭)"]:::base
    end

    subgraph Support["文档解析与本地推理支撑层"]
        S1["Python DocReader gRPC (pypdfium2 / MarkItDown)"]:::base
        S2["LibreOffice Word/PPT 转缓存 PDF + CJK 字体"]:::custom
        S3["轻量 CPU OCR (并发 1~2) + 可选远程 MinerU"]:::custom
        S4["本地 RTX 5060 8G (bge-m3 1024维 + bge-reranker-v2-m3)"]:::custom
    end

    subgraph Data["数据资源层"]
        D1["PostgreSQL 17 + ParadeDB (pgvector + pg_search + pg_trgm)"]:::base
        D2["Redis 7 (Asynq 队列 + 缓存 + 限流)"]:::base
        D3["MinIO 对象存储 (原文件 + 缓存预览 PDF)"]:::base
    end

    Entry --> App --> Support --> Data
    App --> Data
```

#### 2.3.1 业务流程图

##### （1）文档上传、0 秒可搜文件名、异步/Cron 向量化与 AI 打标流程

```mermaid
flowchart LR
    U["Member 拖拽上传文件"] --> API["Go API 校验 Space Contributor+ 权限"]
    API --> ST["写入 MinIO 原文件"]
    ST --> DB["事务写入 knowledges - (creator_id + pinyin + pinyin_initials) - 状态=pending_index"]
    DB --> FAST["0 秒立即可被 Cmd+K 毫秒搜到文件名并下载"]
    DB --> MODE{"Space 调度模式?"}
    MODE -->|realtime 默认| Q["立刻投递 Asynq 队列"]
    MODE -->|cron 批量| CRON["等待 Cron 窗口批量扫描入队"]
    Q --> PARSE["DocReader CPU 解析 / 扫描件 CPU OCR (并发<=2) - Word/PPT 异步转缓存 PDF 存 MinIO"]
    CRON --> PARSE
    PARSE -->|失败| FAIL["状态=failed_index - 不阻塞浏览与下载，支持重试"]
    PARSE -->|成功| EMB["调用本地 5060 GPU bge-m3 (1024维) - 写入 chunks (含 page_no) 与 embeddings"]
    EMB --> TAGQ{"Space 开启 AI Auto-Tagging?"}
    TAGQ -->|关闭| DONE["状态=completed"]
    TAGQ -->|开启| LLM["抽取目录+前2000字调外部 LLM - 按全局 Tag Dictionary 追加去重合并"] --> DONE
```

##### （2）外部 Agent（MCP Server）与内部 `Cmd+K` 权限穿透检索流程

```mermaid
sequenceDiagram
    participant Client as 前端 Cmd+K / 外部 Agent (MCP)
    participant Auth as 鉴权与空间交集中间件
    participant PG as PostgreSQL (pg_trgm + ParadeDB)
    participant GPU as 本地 RTX 5060 (bge-m3 / reranker)

    Client->>Auth: 请求携带 JWT 或 Member API Key
    alt 内部工作台 (JWT)
        Auth->>PG: 计算 Member 可读 Space 集合
    else 外部 MCP / REST (API Key)
        Auth->>PG: 计算 Member 可读 Space ∩ external_api_enabled=true ∩ space_type!=personal_vault
    end
    par 元数据秒搜 (仅内部/显式调用)
        Auth->>PG: pg_trgm 匹配 filename/path/pinyin/tags WHERE space_id IN (allowed)
        PG-->>Client: <20ms 返回文件列表
    and 正文混合检索
        Auth->>GPU: bge-m3 向量化查询 (1024维)
        Auth->>PG: pgvector halfvec HNSW + ParadeDB BM25 WHERE knowledge_base_id IN (allowed)
        PG-->>Auth: 返回候选 Chunk (带 page_no / quote)
        Auth->>GPU: bge-reranker-v2-m3 精排
        Auth-->>Client: 返回精排切片与高亮锚点
    end
```

### 2.4 数据架构

> 注：本项目不涉及省级政务数据湖入湖，数据架构聚焦企业内部“非结构化原件 + 结构化元数据与拼音索引 + 混合向量/BM25 索引 + 标签知识治理”四类核心数据资产。

```mermaid
flowchart TD
    subgraph Source["数据来源层"]
        DS1["员工上传文档 (PDF/Word/PPT/Excel/MD/TXT/代码)"]
        DS2["空间/成员/角色管理数据"]
        DS3["System Admin 标准标签词典与外部打标结果"]
    end

    subgraph Storage["统一存储与索引层"]
        S1["MinIO 对象存储 - 原始文档 + Word/PPT 缓存预览 PDF + 提取图片"]
        S2["PostgreSQL 关系元数据域 - users / spaces(knowledge_bases) / members / knowledges(含 pinyin) / tags / api_keys / audit_logs"]
        S3["PostgreSQL ParadeDB 检索引擎域 - pg_trgm 元数据索引 + pgvector halfvec(1024) HNSW + pg_search BM25"]
        S4["Redis 运行态域 - Asynq 任务队列 + 令牌/限流缓存"]
    end

    subgraph Governance["数据治理与安全约束"]
        G1["单 Space 归属 + Space 级前置过滤 (ADR-0002)"]
        G2["Embedding 维度锁定 1024 维防索引漂移 (ADR-0006)"]
        G3["人工标签 provenance=manual 永不被 AI 覆盖"]
        G4["Personal Vault 物理级 API 排除 (ADR-0005)"]
    end

    Source --> Storage --> Governance
```

### 2.5 技术架构

#### 2.5.1 技术架构图

```mermaid
flowchart LR
    subgraph Sec["安全与治理体系"]
        SEC1["JWT + Member API Key 鉴权"]
        SEC2["四级 Role + Uploader 归属"]
        SEC3["AES-256-GCM 凭据加密"]
        SEC4["External API 空间白名单"]
        SEC5["append-only 审计日志"]
    end

    subgraph Layers["分层技术栈"]
        direction TB
        L1["应用层: Vue 3.5 + TS 6 + TDesign 1.19 + Pinia 3 + PDF.js 6.3 + SheetJS 0.20 + Marked/Highlight.js"]
        L2["平台服务层: Go 1.26 + Gin 1.12 + GORM 1.31 + Dig DI + Asynq 0.26 + robfig/cron + mark3labs/mcp-go"]
        L3["解析与算力层: Python 3.10 DocReader (gRPC / pypdfium2 / LibreOffice+CJK / RapidOCR CPU) + TEI/CUDA 12.8 (bge-m3 & bge-reranker-v2-m3)"]
        L4["数据与存储层: PostgreSQL 17 (ParadeDB 0.25.11 + pgvector 0.8.4 + pg_trgm) + Redis 7 + MinIO"]
        L5["基础设施层: Docker Compose + Linux/Windows WSL2 + 本地 RTX 5060 8GB (Blackwell sm_120)"]
        L1 --> L2 --> L3 --> L4 --> L5
    end

    Sec --- Layers
```

#### 2.5.2 技术选型清单

| 分类 | 项目 | 技术选型 | 版本 | 选型的理由 |
| --- | --- | --- | --- | --- |
| **开源基线** | 核心知识库底座 | `Tencent/WeKnora` | `v0.9.1` | MIT 协议无商用/Logo 限制，原生匹配 Go + Vue 3 + PG/ParadeDB + DocReader + 内置 MCP（ADR-0001） |
| **后端语言与框架** | 主业务与 API 服务 | Go / Gin / GORM / Dig | Go `1.26.0` / Gin `1.12.0` / GORM `1.31.1` | 高并发、低内存占用、与 WeKnora 上游无缝对齐 |
| **前端框架与 UI** | 工作台 SPA | Vue 3 / Vite / Pinia / TDesign Vue Next | Vue `3.5.34` / Vite `7.3.5` / TDesign `1.19.2` | 复用 WeKnora 现有组件与离线图标体系，支持虚拟滚动与抽屉预览 |
| **在线预览组件** | PDF / Word / PPT / Excel / MD | `pdfjs-dist` + SheetJS (`xlsx`) + `marked` + `highlight.js` | PDF.js `6.3.289` / xlsx `0.20.2` | Word/PPT 异步转 PDF 统一走 `PDF.js` 文本层黄色高亮，省去 2.5GB 的 kkFileView（ADR-0004） |
| **核心数据库** | 关系 + 向量 + 全文 + 拼音秒搜 | PostgreSQL + ParadeDB (`pg_search` + `pgvector` + `pg_trgm`) | PG `17` / ParadeDB `0.25.11` / pgvector `0.8.4` | 单库完成元数据事务、`<20ms` 拼音秒搜、1024 维 `halfvec` HNSW 检索与中文 BM25，零同步延迟（ADR-0003） |
| **缓存与队列** | 异步任务与调度 | Redis + Asynq + `robfig/cron` | Redis `7.0` / Asynq `0.26.0` | 原生 6 池队列隔离、死信落表与 Cron 批处理窗口 |
| **对象存储** | 原文件与缓存预览 PDF | MinIO（兼容 S3 / 本地卷） | `RELEASE.2026-08-04` | 稳定存管原件与转换 PDF，支持流式鉴权下载 |
| **文档解析服务** | 解析与 Office 转 PDF | Python DocReader (`gRPC` + `pypdfium2` + `LibreOffice` + `RapidOCR`) | Python `3.10.18` | 复用 WeKnora 隔离进程组 `soffice` 能力，补充 CJK 字体；CPU 解析限流 `1~2` 并发（ADR-0004, ADR-0006） |
| **GPU 推理服务** | Embedding & Rerank | `BAAI/bge-m3` + `BAAI/bge-reranker-v2-m3`（CUDA 12.8+ / `sm_120`） | FP16 / 1024 维 | 适配本地 RTX 5060 8GB 显存账本（常驻 ~4.0–4.6 GB），迁移正式 16G 显卡零重跑向量（ADR-0006） |
| **Agent 接入协议** | 内置 MCP Server | `github.com/mark3labs/mcp-go` | `v1.1.1` | 进程内直连 Go 检索与权限服务，HTTP/SSE 原生兼容 Antigravity/Codex/WorkBuddy/DeepSeek Harness（ADR-0005） |

### 2.6 部署架构

#### 2.6.1 总体部署架构图

一期采用**本地单机 Docker Compose + 本地 RTX 5060 8GB GPU** 部署（不强依赖 Colab 隧道）；二期可直接平移至 32G 内存 + 16G 独立显存正式服务器，保持 1024 维 `bge-m3` 向量零重跑。

```mermaid
flowchart TD
    subgraph ClientNet["企业内网客户端"]
        B["员工浏览器 (Chrome/Edge)"]
        AG["AI Agent 客户端 - (Antigravity / Codex / WorkBuddy / DeepSeek Harness)"]
    end

    subgraph Host["本地私有化宿主机 (Docker Compose / Phase 1: RTX 5060 8GB)"]
        NGX["frontend (Nginx :80 -> SPA + /api + /mcp 反代)"]
        APP["app (Go Mivo Core :8080 - REST + Built-in MCP + Asynq Workers + Cron)"]
        DR["docreader (Python gRPC :50051 - CPU 解析 + LibreOffice+CJK + CPU OCR 并发<=2)"]

        subgraph GPU["本地 RTX 5060 8GB (Blackwell sm_120 / CUDA 12.8+)"]
            G1["bge-m3 FP16 (~2.0-2.3 GB) - 严控 max_batch_tokens"]
            G2["bge-reranker-v2-m3 FP16 (~2.0-2.3 GB) - 严控 batch 上限"]
        end

        subgraph State["持久化数据卷 (Docker Volumes)"]
            PG["postgres (ParadeDB PG17 :5432)"]
            RD["redis (Redis 7 AOF :6379)"]
            MO["minio (MinIO :9000/:9001)"]
        end
    end

    subgraph External["可选外部出口 (HTTPS)"]
        EXTLLM["外部商业 LLM API (仅 Opt-in 打标)"]
        EXTMINERU["可选远程 MinerU HTTP (按需)"]
    end

    B --> NGX
    AG --> NGX
    NGX --> APP
    APP --> DR
    APP --> G1
    APP --> G2
    APP --> PG
    APP --> RD
    APP --> MO
    APP -.->|Opt-in 摘要| EXTLLM
    APP -.->|可选| EXTMINERU
```

**Phase 1 本地 RTX 5060（8 GB 显存）精细化显存账本**：

| 推理服务 | 模型与精度 | 预估常驻显存 | 并发与防 OOM 策略 |
| --- | --- | --- | --- |
| Embedding 服务 | `BAAI/bge-m3`（FP16, 1024 维） | `~2.0–2.3 GB` | 限制 `max_batch_tokens` 与最大并发批大小，避免长文批处理尖峰 |
| Rerank 服务 | `BAAI/bge-reranker-v2-m3`（FP16） | `~2.0–2.3 GB` | 单次精排上限 30–50 候选段，控制批处理长度 |
| 文档解析 / OCR | CPU（`pypdfium2` + `LibreOffice` + `RapidOCR` CPU） | `0 GB` GPU | 严禁占用 8GB GPU 显存；CPU Worker 并发上限 `1~2` |
| **显存合计与余量** | **总常驻 `~4.0–4.6 GB`** | **安全缓冲 `~2.4–3.0 GB`** | 扣除 Windows WDDM/系统开销（~0.5–1.0 GB）后仍稳定不 OOM |

#### 2.6.2 备份容灾设计

参照《信息系统灾难恢复规范》（GB/T 20988-2007），一期定位为**企业内部知识服务级容灾（RPO ≤ 24 小时，RTO ≤ 2 小时）**：

1. **PostgreSQL 数据备份**：每日凌晨通过 `pg_dump` 逻辑全量备份 + 归档至异盘/NAS，保留最近 14 天快照；关键变更迁移前执行人工快照。
2. **MinIO 原件与预览 PDF 备份**：原始上传文件桶（Bucket）通过 `mc mirror` 每日增量同步至外部备份盘/NAS；缓存预览 PDF 桶支持丢失后按原件重新触发转换重建。
3. **配置与密钥备份**：`.env`（含 `JWT_SECRET`、`SYSTEM_AES_KEY`）离线加密保管，防止密文凭证无法解密。
4. **GPU/解析容错降级**：若推理容器或解析容器短暂重启，文档保持 `pending_index`/`failed_index`，不影响元数据秒搜与原件下载，服务恢复后自动续跑。

### 2.7 安全设计

#### 2.7.1 安全设计内容

1. **物理与网络安全**：系统部署于企业内网受控宿主机；PostgreSQL（`5432`）、Redis（`6379`）、DocReader（`50051`）与本地 GPU 推理端口仅绑定 Docker 内网桥接或 `127.0.0.1`，仅对外暴露 Nginx HTTP/HTTPS 入口。
2. **身份认证与密钥保护**：Web 端使用 JWT Access/Refresh Token（密码经 bcrypt 哈希）；外部 Agent 使用 `Member` 级 **API Key**（数据库仅存 SHA-256 哈希与 AES-256-GCM 密文，明文仅创建时展示一次）。外部商业 LLM API Key 使用 `SYSTEM_AES_KEY` 加密落库。
3. **四级 RBAC 与权限穿透防线**：
   - 权限严格绑定 **Space + Role**（ADR-0002），所有元数据搜索（`pg_trgm`）与混合正文检索（`pgvector` + BM25）在 SQL `WHERE` 阶段前置过滤 `knowledge_base_id IN (authorized_spaces)`，杜绝越权召回。
   - *Contributor* 的文档编辑/删除请求额外校验 `knowledge.creator_id == caller.user_id`。
4. **对外 API / MCP 防泄密边界（ADR-0005）**：
   - 所有经由 **API Key** 进入的 REST 与 **MCP Server** 请求强制取交集：`Member 可读 Space ∩ external_api_enabled = true ∩ space_type != 'personal_vault'`。
   - **Personal Vault** 永久禁止开启 `External API Exposure`；MCP Server 一期仅开放只读检索工具，禁止写入、删除及对话工具。
5. **外部大模型摘要防泄漏边界**：**AI Auto-Tagging** 默认全局关闭（Opt-in），仅空间管理员显式确认开启后才发送“文档大纲 + 前 2000 字摘要”至外部商业大模型，不发送整篇机密全文。
6. **审计追溯**：复用 WeKnora `audit_logs` 不可篡改追加表，记录登录、角色变更、`External API Exposure` 开关变更、API Key 签发/吊销与批量删除操作。

#### 2.7.2 安全资源配置设计

> 注：模板中“政务云网页防篡改/APP加固/一体化安全资源”等本项目不涉及；以下为本项目私有化实际采用的安全组件配置：

| 序号 | 分类 | 安全资源名称 | 应用场景设计说明 |
| --- | --- | --- | --- |
| 1 | 网络安全 | Nginx 反向代理 + TLS / 内网隔离 | 统一收口 HTTP/HTTPS 与 `/mcp` 流量，屏蔽数据库、Redis、DocReader 与 GPU 端口 |
| 2 | 应用安全 | 四层正交鉴权中间件（JWT / API Key / RBAC / Space Pre-filter） | 防越权读取、防 Contributor 误改他人文档、防未授权外部 API 访问 |
| 3 | 应用安全 | MCP 限流与只读工具白名单 | 限制单 Key 每分钟请求频次，阻断非只读工具调用 |
| 4 | 数据安全 | `SYSTEM_AES_KEY`（AES-256-GCM）凭据加密 | 加密存储外部 LLM API Key 与系统敏感凭据 |
| 5 | 数据安全 | `audit_logs` 追加式安全审计 | 留存空间权限、API Key 与对外暴露开关变更轨迹（默认保留 90 天） |

### 2.8 集约化设计

#### 2.8.1 网络资源配置

| 序号 | 网络位置 | VLAN / 隔离规划 | 端口与 IP 需求 |
| --- | --- | --- | --- |
| 1 | 企业内网宿主机接入 | 复用公司现有内网办公网段 | 固定内网 IP，对外开放 `80`/`443`（Nginx） |
| 2 | Docker 内部桥接网 (`mivo-net`) | 容器间私有子网，禁止宿主机外直连 | `8080` (app)、`50051` (docreader)、`5432` (postgres)、`6379` (redis)、`9000` (minio)、GPU 推理内网端口 |

#### 2.8.2 云资源配置

> 注：本项目一期采用**本地私有化物理工作站/服务器**部署，不涉及政务云资源目录；二期可平滑扩容至独立机房服务器。

| 序号 | 阶段与设备类型 | 资源规模 | 相关说明 |
| --- | --- | --- | --- |
| 1 | Phase 1 开发与试用宿主机（利旧/现有） | 多核 x86_64 CPU / 16~32 GB 内存 / 200 GB+ NVMe SSD + **RTX 5060 8 GB GPU** | 承载全部容器；GPU 专跑 `bge-m3` + `bge-reranker-v2-m3`，CPU 承接解析 |
| 2 | Phase 2 正式私有化服务器（规划） | 8 核+ CPU / **32 GB 内存** / 1 TB+ SSD + **RTX 4060 Ti 16 GB / 4080 16 GB** | 零代码改动、零向量重跑平滑迁移；充裕内存与显存支撑高并发 |

#### 2.8.3 组件资源配置

> 注：本项目不涉及政务一体化平台组件；以下列明复用开源基础设施组件资源：

| 序号 | 组件分类 | 组件名称 | 使用频率与规模说明 | 使用场景 |
| --- | --- | --- | --- | --- |
| 1 | 数据与检索组件 | PostgreSQL 17 + ParadeDB | 高频常驻，约 1.5–3 GB 内存 | 业务数据、`<20ms` 拼音元数据搜索、1024 维向量与 BM25 混合检索 |
| 2 | 缓存与队列组件 | Redis 7 + Asynq | 高频常驻，约 256–512 MB 内存 | 异步解析/转 PDF/补打标队列与限流缓存 |
| 3 | 对象存储组件 | MinIO | 持续读写，按文档总量动态扩展 | 原始文件持久化与缓存预览 PDF 存储 |
| 4 | 解析组件 | Python DocReader + LibreOffice | 按上传频率异步触发，限制 1–2 并发 | 文档文本提取、Word/PPT 转 PDF、扫描件轻量 CPU OCR |

#### 2.8.4 备份资源配置

| 序号 | 备份需求 | 备份资源需求 | 相关说明 |
| --- | --- | --- | --- |
| 1 | 数据库备份 | 预留 50–100 GB 异盘/NAS 空间 | 每日 `pg_dump` 压缩全量备份，保留 14 天滚动副本 |
| 2 | 对象存储备份 | 按 MinIO 原件实际容量 1.2 倍预留 | 每日 `mc mirror` 同步原文件 Bucket（预览 PDF 桶可按需重建） |

#### 2.8.5 其他集约化说明

1. **架构瘦身集约**：一期通过 PostgreSQL 预计算拼音 + `pg_trgm` 省去独立 **Meilisearch** 服务（ADR-0003），通过复用 DocReader 内置 `LibreOffice` 转 PDF 省去占 2.5 GB 内存的 **kkFileView**（ADR-0004），显著降低 32G/16G 宿主机资源消耗与运维复杂度。
2. **算力利旧集约**：一期直接利旧本地 RTX 5060 8 GB 显卡，彻底避免 Colab 断连成本与额外云 GPU 租赁开支。

### 2.9 非功能设计

| 分类 | 指标定义 | 子项 | 描述 |
| --- | --- | --- | --- |
| **可用性** | 时间段要求 | — | 面向企业全天候办公使用（核心时段工作日 08:00–20:00），计划维护安排在非工作时段 |
| | 可用性指标 | — | 一期本地内测目标 99%，二期正式私有化目标 99.5%；GPU/解析短暂不可用时降级不影响原件浏览与文件名搜索 |
| **性能** | 前提条件 | 部署方案 | Phase 1：单机 Docker + RTX 5060 8 GB；Phase 2：32 GB 内存 + 16 GB 独立显存服务器 |
| | | 资源使用率限制 | CPU 常态 ≤ 80%；系统内存 ≤ 80%；RTX 5060 8 GB 显存常驻峰值 ≤ 6.0 GB（严禁 OOM） |
| | | 用户规模 | 一期支持企业内部 50–500 注册用户、20–50 并发在线、1 万–20 万级文档规模 |
| | | 使用场景 | `Cmd+K` 防抖 80ms 并发查询、日常抽屉阅读、零星/批量文档上传 |
| | 指标 | 响应时间 | 元数据/拼音秒搜 P95 **< 20ms**（服务端 SQL）；混合正文检索 + Rerank P95 **< 600ms**；上传 0 秒落盘可搜文件名 |
| | | 请求错误率 | 正常业务请求错误率 < 1% |
| | | 稳定性 | 连续 7×24 小时稳定运行，Asynq 失败任务进入死信可追溯重试 |
| **可伸缩性** | 是否可伸缩 | — | 无状态 Go API 与 DocReader Worker 支持水平扩容；文档破百万级时可外挂 Meilisearch |
| | 是否停机伸缩 | — | 推理层保持 OpenAI 兼容协议与 1024 维 `bge-m3`，升级 GPU 仅需切换推理地址配置，无需重跑向量 |
| **可扩展性** | 系统接入 | — | 预留标准 MCP Server、REST API，二期可扩展接入“智勤”OA SSO 及远程 MinerU 服务 |
| **可移植性** | 应用平台移植 | — | 全栈 Docker 容器化，支持 Linux（Ubuntu/Debian/国产信创 Linux）及 Windows WSL2 迁移，代码零修改 |
| **容错性** | 异常降级容错 | — | 解析/OCR/外部打标超时或失败仅记录 `failed_index` 并允许重试，绝不丢失原件或阻塞文件搜索与下载；前端乐观更新失败自动回滚 |
| **兼容性** | CPU / OS | — | x86_64（主流 Linux 发行版 / Windows 11 + Docker Desktop WSL2），NVIDIA Driver 支持 CUDA 12.8+（Blackwell `sm_120`） |
| | 数据库 / 中间件 | — | PostgreSQL 17（ParadeDB 0.25.11 + pgvector 0.8.4）、Redis 7、MinIO |
| | 浏览器 / 分辨率 | — | Chrome 110+ / Edge 110+ / Firefox 115+ / Safari 16+；适配 1280×720 及以上桌面分辨率 |
| **架构约束** | 硬件与模型约束 | — | 本地不部署生成式 LLM；Embedding 模型全库锁定 `BAAI/bge-m3`（1024 维）；CPU 解析并发上限 `1~2` |

### 2.10 运维监控设计

#### 2.10.1 基础设施监控

监控宿主机与核心容器（`app`、`docreader`、`postgres`、`redis`、`minio`、GPU 推理容器）的 CPU 使用率、内存使用率、磁盘容量与 I/O、最近 5 分钟负载；针对本地 **RTX 5060 8 GB** 重点通过 `nvidia-smi` / DCGM Exporter 采集显存占用（告警阈值 > 6.8 GB）、GPU 利用率与温度。

#### 2.10.2 数据库监控

监控 PostgreSQL 17 / ParadeDB 实例连接状态、活跃连接数与最大连接数占比、缓冲区命中率、表空间与磁盘增长速率、慢查询日志（阈值 > 100ms），以及 `embeddings` 表 HNSW 索引与 `knowledges` 表 `pg_trgm` 索引扫描命中情况。

#### 2.10.3 中间件监控

- **Nginx**：活跃连接数、请求速率、4xx/5xx 比例与上游反代延迟。
- **Redis & Asynq**：内存使用率、连接数、6 个队列池（`default`、`postprocess`、`summary`、`low` 等）待处理积压深度与 `task_dead_letters` 死信数量。
- **MinIO**：存储桶剩余容量、读写吞吐与错误率。

#### 2.10.4 统一日志

Go 后端与 Python DocReader 统一输出结构化 JSON 日志至容器标准输出（`stdout`/`stderr`），配置 Docker `json-file` 轮转策略（单文件上限 50 MB，最多保留 5 份）；关键安全与管理事件同步持久化至 PostgreSQL `audit_logs` 表（默认保留 90 天）。

#### 2.10.5 应用性能监控

通过 Go 中间件与健康探针（`/health`）持续统计：`/api/v1/knowledge/fast-search` 响应耗时（盯紧 `<20ms` 目标）、混合检索 + Rerank 耗时、DocReader 解析与 Word/PPT 转 PDF 耗时、AI 自动打标外部 LLM 成功率，以及 MCP 工具调用频次与拒绝率。

#### 2.10.6 网页监控

一期采用前端全局错误捕获（`window.onerror` / Vue `errorHandler`）与接口耗时埋点记录首屏加载耗时、`Cmd+K` 感知响应耗时、`PDF.js` 抽屉渲染失败率与 AJAX 异常量，便于研发排查浏览器端问题。

---

## 第三章 系统功能设计

### 3.1 整体功能结构

```mermaid
flowchart TD
    MIVO["Mivo (觅知) 企业级 AI 知识库"]
    MIVO --> S1["mivo-web 工作台前端"]
    MIVO --> S2["mivo-core 业务与检索引擎"]
    MIVO --> S3["mivo-docreader 解析与预览转换"]
    MIVO --> S4["mivo-gpu 本地推理服务"]
    MIVO --> S5["mivo-mcp Agent 接入服务"]

    S1 --> S1A["三栏工作台与虚拟列表"]
    S1 --> S1B["Cmd+K 双擎并发面板"]
    S1 --> S1C["同屏抽屉阅读与高亮锚点"]
    S1 --> S1D["空间/标签/API Key 设置"]

    S2 --> S2A["三层 Space 与四级 Role RBAC"]
    S2 --> S2B["PG 拼音 <20ms 秒搜与 ParadeDB 混合检索"]
    S2 --> S2C["异步/Cron 索引调度与失败重试"]
    S2 --> S2D["全局 Tag Dictionary 与 Opt-in 全量补打标"]

    S3 --> S3A["多格式文本解析与页码锚点提取"]
    S3 --> S3B["Word/PPT LibreOffice+CJK 转缓存 PDF"]
    S3 --> S3C["轻量 CPU OCR (并发<=2)"]

    S4 --> S4A["BAAI/bge-m3 1024维向量化"]
    S4 --> S4B["BAAI/bge-reranker-v2-m3 精排"]

    S5 --> S5A["Member API Key Bearer 鉴权"]
    S5 --> S5B["空间曝光交集过滤 + 只读 MCP 工具集"]
```

### 3.2 子系统清单

| 序号 | 子系统名称 | 功能描述 | 与其他子系统之间的关系 |
| --- | --- | --- | --- |
| 1 | **`mivo-web`（前端工作台）** | 基于 WeKnora Vue 3 前端改造的类 `ima` 三栏工作台、`Cmd+K` 双擎面板、同屏抽屉阅读与高亮定位、空间/标签/密钥设置 | 通过 Nginx 反向代理调用 `mivo-core` REST API，展示其返回的文件流、预览 PDF 与高亮锚点 |
| 2 | **`mivo-core`（核心业务与检索引擎）** | 基于 WeKnora Go 后端改造的账号认证、三层 Space 与四级 Role 权限控制、PG 拼音秒搜、ParadeDB 混合检索、Asynq/Cron 调度、全局标签词典与 AI 打标编排 | 承接 `mivo-web` 与外部 REST 请求；通过 gRPC 调用 `mivo-docreader`；通过 HTTP 调用 `mivo-gpu` 与外部打标 LLM；读写 PostgreSQL/Redis/MinIO |
| 3 | **`mivo-docreader`（文档解析与转 PDF 微服务）** | 基于 WeKnora Python DocReader 扩展的文档结构化提取、扫描件 CPU OCR（限流 1~2 并发）与 LibreOffice+CJK Word/PPT 异步转缓存 PDF 服务 | 被 `mivo-core` 异步 Worker 通过 gRPC（`:50051`）单向调用，返回 Markdown、页码锚点与预览 PDF 字节流 |
| 4 | **`mivo-gpu`（本地 GPU 推理算力层）** | 运行于本地 RTX 5060 8 GB（Blackwell `sm_120`）的 `BAAI/bge-m3` 与 `BAAI/bge-reranker-v2-m3` OpenAI 兼容推理服务 | 被 `mivo-core` 向量化 Worker 与实时检索引擎单向调用，绝不直接暴露给外部客户端 |
| 5 | **`mivo-mcp`（内置 Agent MCP 服务）** | 嵌于 `mivo-core` 进程内的 Go Streamable HTTP/SSE MCP Server（`/mcp`），向外部 AI Agent 暴露只读知识检索工具 | 直接复用 `mivo-core` 权限交集与检索服务，对外承接 Antigravity / Codex / WorkBuddy / DeepSeek Harness 调用 |

### 3.3 功能模块清单

| 序号 | 模块 ID | 模块名称 | 功能描述 | 发布渠道 | 复用组件 | 沉淀组件 | 开发模式 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | `MIVO-01` | 三层空间与四级权限模块 | Public Plaza / Department / Personal Vault 分类、Space Admin/Editor/Contributor/Viewer 权限、Uploader 归属校验与 Viewer 下载放开 | 企业内网 Web | WeKnora Auth / RBAC / `kb_shares` | Space-Role 权限守卫与 Uploader 校验中间件 | 源码二次开发 |
| 2 | `MIVO-02` | 类 `ima` 三栏工作台与 LLM 裁剪 | 隐藏 Chat/Agent/Wiki/Automations；三栏空间目录树、虚拟列表、乐观更新与 `Esc` 保持滚动位置的右侧抽屉 | 企业内网 Web | WeKnora Vue 3 / TDesign / `KbFolderTree` | Mivo 三栏工作台壳与乐观更新 Store | 源码二次开发 |
| 3 | `MIVO-03` | PG 拼音 `<20ms` 秒搜与 `Cmd+K` 双擎 | 自动生成全拼/拼音首字母 + `pg_trgm` 索引；`Cmd+K` 80ms 防抖并发请求元数据秒搜 + ParadeDB 混合语义召回 | 企业内网 Web | WeKnora `GlobalCommandPalette` / ParadeDB Retriever | PG 拼音元数据秒搜引擎 | 源码二次开发 |
| 4 | `MIVO-04` | Office 转 PDF 预览与高亮锚点 | DocReader LibreOffice+CJK 异步转缓存 PDF；PDF/Word/PPT 统一走 `PDF.js` 抽屉 + 文本层黄色高亮；Excel 轻量只读表 | 企业内网 Web | WeKnora `PdfSourceViewer` / SheetJS / `soffice` 沙箱 | `ConvertToPDF` gRPC 与统一高亮定位适配器 | 源码二次开发 |
| 5 | `MIVO-05` | 实时/Cron 索引调度与本地 5060 算力适配 | 0 秒落盘 `pending_index`、Space 级实时/Cron 切换、`failed_index` 优雅降级重试、CPU OCR 限流 `1~2` 与 8G GPU 显存配置 | 后台服务 | WeKnora Asynq 6 池 / `robfig/cron` / `docparser` | Space 级 Cron 批量索引调度器与 5060 8G Compose 配置 | 源码二次开发 |
| 6 | `MIVO-06` | 全局标签词典与 Opt-in AI 补打标 | System Admin 维护全局 `Tag Dictionary` 与外部 LLM 凭据；Space Admin 开启后全量补打标且与人工标签追加去重合并 | 企业内网 Web | WeKnora `KnowledgeAutoTagService` / `knowledge_tags` | 全局标签词典服务与全空间异步回溯补打标任务 | 源码二次开发 |
| 7 | `MIVO-07` | 对外 API 开关与 Member MCP 集成 | Space 级 `External API Exposure`（个人库永禁）、Member `API Key` 签发吊销、只读 MCP Server 工具集与客户端配置向导 | Web / HTTP / MCP | WeKnora `internal/mcpserver` (`mark3labs/mcp-go`) | Member 级权限交集 MCP 鉴权与只读工具裁剪器 | 源码二次开发 |

---

## 第四章 数据库设计

### 4.1 部门信创数据库设计

> **本项目不涉及**省级政务部门信创数据库实例统一规划。本项目为企业内部私有化知识库，一期统一使用单实例开源 **PostgreSQL 17（ParadeDB 0.25.11 发行版）** 同时承载关系数据、向量检索（`pgvector`）、中文 BM25（`pg_search`）与拼音模糊索引（`pg_trgm`）。若未来企业存在国产信创数据库替代需求，需重点评估目标数据库对高维向量（1024 维 HNSW）与中文 BM25 的扩展兼容性。

### 4.2 数据库详细设计

#### 4.2.1 数据库选型

| 序号 | 数据库产品型号 | 版本号 | 详细配置参数 | 选型理由 | 备注 |
| --- | --- | --- | --- | --- | --- |
| 1 | PostgreSQL（ParadeDB 镜像） | PG `17` / ParadeDB `v0.25.11` | UTF-8；扩展：`uuid-ossp`、`vector 0.8.4`、`pg_search 0.25.11`、`pg_trgm`；单机默认最大连接 200 | 复用 WeKnora 原生底座，单库零同步延迟完成关系、拼音秒搜、BM25 与 1024 维 `halfvec` 检索（ADR-0003） | 核心持久化主库 |
| 2 | Redis | `7.0-alpine` | 开启 AOF 持久化与密码认证；内存上限 512 MB | 承载 Asynq 6 池异步队列、限流计数与短期状态缓存 | 运行态队列/缓存 |
| 3 | MinIO（对象存储） | `RELEASE.2026-08-04` | 单机卷持久化，分设原件 Bucket 与预览 PDF 缓存 Bucket | S3 兼容接口，可靠存储大文件与异步生成的缓存 PDF | 非结构化文件存储 |

#### 4.2.2 逻辑结构（核心业务 ER 图）

```mermaid
erDiagram
    USERS ||--o{ SPACE_MEMBERS : "holds Role in"
    SPACES ||--o{ SPACE_MEMBERS : "grants access via"
    SPACES ||--o{ DOCUMENTS : "exclusively owns"
    USERS ||--o{ DOCUMENTS : "uploads (creator_id)"
    DOCUMENTS ||--o{ CHUNKS : "splits into"
    CHUNKS ||--o{ EMBEDDINGS : "indexed as 1024-dim"
    SPACES ||--o{ TAGS : "uses"
    GLOBAL_TAG_DICTIONARY ||--o{ TAGS : "standardizes"
    DOCUMENTS ||--o{ DOCUMENT_TAG_RELATIONS : "tagged with"
    TAGS ||--o{ DOCUMENT_TAG_RELATIONS : "linked via (manual/ai)"
    USERS ||--o{ MEMBER_API_KEYS : "issues"

    USERS {
        varchar id PK
        varchar username UK
        varchar email UK
        bool is_system_admin
        bool is_active
    }
    SPACES {
        varchar id PK "maps to knowledge_bases"
        varchar name
        varchar space_type "public_plaza|department_project|personal_vault"
        bool external_api_enabled "always false for personal_vault"
        jsonb auto_tag_config "opt-in default false"
        varchar index_schedule_mode "realtime|cron"
        varchar index_cron_expr
    }
    SPACE_MEMBERS {
        bigint id PK
        varchar user_id FK
        varchar space_id FK
        varchar role "space_admin|editor|contributor|viewer"
    }
    DOCUMENTS {
        varchar id PK "maps to knowledges"
        varchar knowledge_base_id FK
        varchar creator_id FK "uploader ownership"
        varchar file_name
        varchar folder_path "virtual path, no ACL"
        text pinyin "pg_trgm indexed"
        varchar pinyin_initials "pg_trgm indexed"
        varchar parse_status "pending_index|processing|completed|failed_index"
        text preview_pdf_path "cached PDF for Word/PPT"
        varchar preview_status
    }
    CHUNKS {
        varchar id PK
        varchar knowledge_base_id FK
        varchar knowledge_id FK
        text content
        json source_locators "page_no/quote/sheet/row"
    }
    EMBEDDINGS {
        serial id PK
        varchar knowledge_base_id FK
        varchar chunk_id FK
        int dimension "locked 1024 (bge-m3)"
        halfvec embedding "HNSW + ParadeDB BM25"
    }
    GLOBAL_TAG_DICTIONARY {
        varchar id PK
        varchar name UK
        varchar color
        varchar category
        text description
    }
    TAGS {
        varchar id PK "maps to knowledge_tags"
        varchar knowledge_base_id FK
        varchar dict_tag_id FK
        varchar name
        varchar color
    }
    DOCUMENT_TAG_RELATIONS {
        varchar knowledge_id PK
        varchar tag_id PK
        varchar source "manual|ai"
    }
    MEMBER_API_KEYS {
        bigint id PK
        varchar owner_user_id FK
        varchar name
        varchar key_hash UK
        timestamptz expires_at
        timestamptz revoked_at
    }
```

#### 4.2.3 库表清单

| 序号 | 表中文名称 | 表英文名称 | 来源与状态 | 核心字段与描述信息 |
| --- | --- | --- | --- | --- |
| 1 | 成员表 | `users` | 复用 WeKnora | 存储成员账号、密码哈希、`is_system_admin`、`is_active` 与个人偏好 |
| 2 | 空间表（知识库主表） | `knowledge_bases` | **改造扩展** | 承载 **Space**；新增 `space_type`、`external_api_enabled`、`index_schedule_mode`、`index_cron_expr`，复用 `auto_tag_config` |
| 3 | 租户/空间成员角色表 | `tenant_members` / `kb_shares` / `space_members` | **改造扩展** | 统一映射四级 **Role**（`space_admin` / `editor` / `contributor` / `viewer`），支撑三层空间与公共广场默认 *Contributor* 授权 |
| 4 | 文档表 | `knowledges` | **改造扩展** | 存储 **Document** 元数据与 `folder_path`；新增 `creator_id`、`pinyin`、`pinyin_initials`（建 `pg_trgm` GIN 索引）、`preview_pdf_path`、`preview_status` |
| 5 | 文档切片表 | `chunks` | 复用 WeKnora | 存储切分文本、`index_status` 与 `source_locators`（记录 `page_no`、短语摘录、MD 偏移或 Excel `sheet/row`） |
| 6 | 向量与全文索引表 | `embeddings` | 复用 WeKnora | 存储 1024 维 `halfvec`（HNSW 索引）与 ParadeDB `pg_search` 中文 BM25 索引，按 `knowledge_base_id` 强制前置过滤 |
| 7 | 全局标准标签词典表 | `global_tag_dictionary` | **Mivo 新增** | 由 **System Admin** 维护的公司级标准标签名称、颜色、分类与打标说明 |
| 8 | 空间标签表 | `knowledge_tags` | **改造扩展** | 存储空间内活跃标签，可关联 `dict_tag_id` 指向全局标准词典 |
| 9 | 文档标签关联表 | `knowledge_tag_relations` | **改造扩展** | 多对多挂载文档标签；新增 `source`（`manual` / `ai`）保障 AI 补打标不覆盖人工标签 |
| 10 | 成员 API 密钥表 | `member_api_keys`（或扩展 `tenant_api_keys`） | **Mivo 新增** | 绑定 `owner_user_id`，存储密钥 SHA-256 哈希、失效/吊销时间与最近使用时间，驱动 REST 与 MCP 权限交集鉴权 |
| 11 | 模型配置表 | `models` | 复用 WeKnora | 存储本地 `bge-m3`、`bge-reranker-v2-m3` 与全局外部商业打标 LLM 配置（密钥 AES-256-GCM 加密） |
| 12 | 审计日志与任务死信表 | `audit_logs` / `task_dead_letters` | 复用 WeKnora | 追加式记录安全操作轨迹与 Asynq 失败死信任务 |

### 4.3 数据共享设计

#### 4.3.1 数据需求清单

**本项目不涉及**安徽省一体化数据基础平台及跨政务部门数据资源获取需求（一期亦暂不对接“智勤”OA 组织架构同步，采用独立账号体系）。

#### 4.3.2 数据共享清单

**本项目不涉及**政务平台跨部门数据入湖或政务主题库共享；本项目面向企业内部 AI Agent 工具（Antigravity、Codex、WorkBuddy、DeepSeek Harness）的受控知识检索输出，统一通过第六章规定的内置 **MCP Server** 与受限 REST 检索接口实现，并严格执行 `External API Exposure` 与 `Personal Vault` 隔离边界。

---

## 第五章 组件设计

### 5.1 组件复用清单

本项目不涉及政务一体化平台组件；核心能力直接复用 `Tencent/WeKnora v0.9.1`（MIT）与成熟开源组件如下：

| 序号 | 组件名称 | 来源 | 应用模块 |
| --- | --- | --- | --- |
| 1 | ParadeDB 混合检索引擎（`pgvector` HNSW + `pg_search` BM25 + RRF + Rerank） | WeKnora 底座 | 双擎正文精准召回与重排模块 |
| 2 | Asynq 6 池异步队列与 `robfig/cron` 调度框架 | WeKnora 底座 | 异步文档解析、预览转换、定时批量索引与全量补打标 |
| 3 | MinIO / S3 统一文件存储抽象层 | WeKnora 底座 | 文档原件与缓存预览 PDF 存储与流式下载 |
| 4 | `PdfSourceViewer`（`pdfjs-dist` TextLayer 定位）、SheetJS（`xlsx`）与 Markdown/Highlight.js 渲染器 | WeKnora 前端 | 同屏抽屉在线阅读与搜索命中黄色高亮锚点定位 |
| 5 | `KbFolderTree` 与 `GlobalCommandPalette` 骨架 | WeKnora 前端 | 三栏工作台目录树与 `Cmd/Ctrl+K` 全局悬浮搜索面板 |
| 6 | DocReader `pypdfium2` 扫描页判定与 `soffice` 隔离进程组沙箱 | WeKnora DocReader | 多格式解析与 Word/PPT 并发安全转 PDF 底座 |
| 7 | 内置 Go MCP Server 框架（`mark3labs/mcp-go`） | WeKnora 底座 | 面向外部 AI Agent 工具的 Streamable HTTP/SSE 知识检索服务 |

### 5.2 组件沉淀清单

| 序号 | 组件类型 | 组件名称 | 简介及适用场景 | 使用形式 | 备注 |
| --- | --- | --- | --- | --- | --- |
| 1 | 技术组件 | PostgreSQL 拼音与元数据 `<20ms` 毫秒检索组件 | 在写路径自动计算中文全拼与拼音首字母并建 `pg_trgm` 索引，实现零同步延迟权限级 Everything 秒搜，适用于十万级以下企业文档库 | Go 服务包 / SQL 迁移 | 替代 Meilisearch（ADR-0003） |
| 2 | 技术组件 | Word/PPT 异步转缓存 PDF 预览组件 | 封装带中文字体的无头 LibreOffice `ConvertToPDF` gRPC 服务与 MinIO 缓存机制，使 Word/PPT 统一接入 `PDF.js` 抽屉与页码高亮 | gRPC 服务 / Go Worker | 替代 kkFileView（ADR-0004） |
| 3 | 业务组件 | 三层空间 + 四级角色权限与上传者归属守卫 | 统一实施 Space-Role 前置过滤、Public Plaza 默认 Contributor 与文档上传者改删校验，杜绝目录级 ACL 蔓延 | Go 中间件 / Access Service | 符合 ADR-0002 |
| 4 | 业务组件 | 全局标签词典与 Opt-in 全空间补打标组件 | 支持全局词典统一治理、空间合规显式开启触发存量全量补打标，并保证人工标签永不被 AI 覆盖 | Go Service + Asynq Task | 符合 Q5/Q8 |
| 5 | 业务组件 | 空间级 External API 交集与只读 MCP 适配组件 | 凭 Member `API Key` 实时计算 `可读 Space ∩ 允许对外 API ∩ 非个人私密库` 并裁剪 MCP 只读工具集 | 内置 HTTP/SSE MCP 端点 | 符合 ADR-0005 |

---

## 第六章 集成与接口设计

### 6.1 集成系统及硬件一览

| 序号 | 集成系统 / 硬件名称 | 类型 | 集成方式 | 备注 |
| --- | --- | --- | --- | --- |
| 1 | 本地 RTX 5060 8 GB GPU 推理服务（`bge-m3` / `bge-reranker-v2-m3`） | 硬件与本地推理服务 | 内网 HTTP（OpenAI 兼容 `/v1/embeddings`、`/rerank`） | 常驻 FP16 推理，支持未来无感切换 16G 正式服务器（ADR-0006） |
| 2 | 外部商业大模型 API（如 OpenAI / DeepSeek / 兼容端点） | 外部软件服务 | HTTPS（OpenAI Chat Completions 协议） | 仅用于已显式开启 `AI Auto-Tagging` 空间的摘要打标 |
| 3 | AI Agent 客户端（Antigravity / Codex / WorkBuddy / DeepSeek Harness） | 外部 Agent 客户端 | **MCP Server（Streamable HTTP / SSE）** + REST API | 使用 Member `API Key` Bearer 鉴权，只读检索 |
| 4 | 远程 MinerU 版面解析服务（可选） | 外部/云端服务 | HTTPS（可插拔 URL 配置） | 默认关闭，仅在需要重型学术/复杂表格 GPU 版面解析时由管理员配置启用 |
| 5 | “智勤”OA 系统 | 企业内部软件系统 | **一期暂不集成** | 规划于二期按需评估 SSO 与组织架构同步 |

### 6.2 接口清单

| 序号 | 接口路径 / 协议 | 方法 / 传输 | 鉴权与权限约束 | 功能说明 |
| --- | --- | --- | --- | --- |
| 1 | `/api/v1/auth/login`、`/refresh`、`/register` | `POST` | 公开 / Refresh Token | 成员登录、注册（自动赋予 **Public Plaza** *Contributor* 角色并初始化 **Personal Vault**） |
| 2 | `/api/v1/spaces`（扩展 `/knowledge-bases`） | `GET/POST/PUT/DELETE` | JWT + `Space Admin` / `Member` | 按三层分类查询/创建/更新 **Space**（含 `space_type`、`external_api_enabled`、`auto_tag_config`、`index_schedule_mode`） |
| 3 | `/api/v1/spaces/:id/members` | `GET/POST/PUT/DELETE` | JWT + `Space Admin` | 管理空间成员与四级 **Role**（`space_admin` / `editor` / `contributor` / `viewer`） |
| 4 | `/api/v1/spaces/:id/documents/file` | `POST` | JWT + `Contributor+` | 上传文档：0 秒落 MinIO 与 PG（写 `creator_id` 与拼音索引，状态 `pending_index`），按策略实时或 Cron 入队解析 |
| 5 | `/api/v1/documents/:id`、`/folder`、`/tags` | `GET/PUT/DELETE` | JWT + `Viewer+`（读）/ `Editor+` 或 `Contributor 且本人上传`（改删） | 文档详情、移动目录、更新手动标签、编辑与删除 |
| 6 | `/api/v1/documents/:id/download`、`/batch-download` | `GET` / `POST` | JWT + **`Viewer+`** | 单文件流式下载与批量 ZIP 下载（一期对所有有读权限成员开放） |
| 7 | `/api/v1/documents/:id/preview`、`/preview-pdf` | `GET` | JWT + `Viewer+` | 预览原始文件（PDF/MD/TXT/Excel/代码）或流式返回 Word/PPT 异步转换缓存 PDF |
| 8 | `/api/v1/documents/:id/reindex` | `POST` | JWT + `Contributor(本人)` / `Editor+` | 对 `failed_index` 或 `pending_index` 文档触发手动重新解析与向量化 |
| 9 | `/api/v1/search/fast-metadata` | `GET` | JWT 或 `Member API Key`（加空间曝光交集） | 基于 PostgreSQL `pg_trgm` 的 `<20ms` 文件名/路径/后缀/标签/全拼/拼音首字母秒搜 |
| 10 | `/api/v1/search/hybrid` | `POST` | JWT 或 `Member API Key`（加空间曝光交集） | 跨授权空间 ParadeDB `pgvector` + BM25 + RRF + `bge-reranker-v2-m3` 精排检索，返回含 `page_no`/摘录锚点的切片 |
| 11 | `/api/v1/admin/tag-dictionary` | `GET/POST/PUT/DELETE` | JWT + `System Admin`（写）/ `Member`（读） | 维护公司级全局 **Tag Dictionary** |
| 12 | `/api/v1/spaces/:id/auto-tag/backfill` | `POST` | JWT + `Space Admin` | 空间开启 `AI Auto-Tagging` 时自动或手动触发全空间存量文档异步补打标（追加合并，不覆写人工标签） |
| 13 | `/api/v1/me/api-keys` | `GET/POST/DELETE` | JWT（本人） | 签发、查看与吊销 **Member** 个人 **API Key**，并提供 MCP 客户端配置片段 |
| 14 | `/mcp`（内置 Go **MCP Server**） | `POST/GET/DELETE`（Streamable HTTP / SSE） | `Authorization: Bearer <member-api-key>` + 严格空间曝光交集 | 面向 AI Agent 暴露只读工具：`list_spaces`、`search_knowledge`、`grep_chunks`、`list_documents`、`read_document` |
| 15 | `docreader.DocReader/ConvertToPDF` | gRPC（内部 `:50051`） | 仅 Docker 内网 | DocReader 新增内部 RPC：无头 LibreOffice + CJK 字体将 `.doc`/`.docx`/`.ppt`/`.pptx` 转为缓存 PDF |

---

## 第七章 附件

1. 领域词典：[GLOSSARY.md](../../GLOSSARY.md)
2. 架构决策记录（ADR-0001 至 ADR-0006）：
   - [0001-base-on-weknora.md](../adr/0001-base-on-weknora.md)
   - [0002-space-level-acl-without-folder-overrides.md](../adr/0002-space-level-acl-without-folder-overrides.md)
   - [0003-postgres-metadata-search-instead-of-meilisearch.md](../adr/0003-postgres-metadata-search-instead-of-meilisearch.md)
   - [0004-pdf-conversion-instead-of-kkfileview.md](../adr/0004-pdf-conversion-instead-of-kkfileview.md)
   - [0005-external-api-mcp-and-space-exposure-boundary.md](../adr/0005-external-api-mcp-and-space-exposure-boundary.md)
   - [0006-local-rtx-5060-8gb-gpu-budget-and-cpu-parsing.md](../adr/0006-local-rtx-5060-8gb-gpu-budget-and-cpu-parsing.md)
3. 源码盘点与改动清单：[weknora-modification-inventory.md](./weknora-modification-inventory.md)
4. 需求规格说明书与垂直切片工单：
   - `.scratch/mivo-phase1/spec.md`
   - `.scratch/mivo-phase1/issues/01` 至 `09`
5. Agent 工程规范配置：[AGENTS.md](../../AGENTS.md) 与 [docs/agents/](../agents/)
