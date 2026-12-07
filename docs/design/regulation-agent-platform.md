# Mivo 垂直领域监管合规 Agent 平台架构与落地记录（Wave 1 & Wave 2）

> 关联文档：[GLOSSARY.md](../../GLOSSARY.md) · [ADR-0005](../adr/0005-external-api-mcp-and-space-exposure-boundary.md) · [ADR-0006](../adr/0006-local-rtx-5060-8gb-gpu-budget-and-cpu-parsing.md) · [ADR-0007](../adr/0007-reranker-first-fine-tuning-on-rented-cloud-gpu.md) · [ADR-0008](../adr/0008-custom-hot-reloadable-reranker-service.md) · [codebase-map.md](../agents/codebase-map.md)

## 1. 算力与模型职责边界

- **本地 GPU（RTX 5060 Laptop / 8 GB VRAM，Blackwell `sm_120`）**：禁止本地部署生成式 LLM 或 QLoRA；常驻运行 `BAAI/bge-m3`（TEI）与 `BAAI/bge-reranker-v2-m3`（自研可热重载 `mivo-reranker/`），实测推理后合计显存 **~2.57 / 8.15 GB**。
- **云端外部 LLM API 矩阵**：区分 **打标模型（Labeling Model，空间 `SummaryModelID`）**、**推理模型（Reasoning Model）** 与 **教师模型（Teacher Model，全局 `regulation.teacher_model_id`）**。
- **云端 GPU 半自动微调**：先微调 **`BAAI/bge-reranker-v2-m3`**（`ADR-0007`），不改 1024 维 `bge-m3` 向量空间（免全库重算）。

## 2. 已落地能力与核心不变量

### Wave 1：法理切片、元数据硬过滤与双栏溯源审查（迁移 `000144`）

- **空间级 opt-in `制度模式`（`regulation_config.enabled`）**：默认关闭，仅 `Space Admin` 可开关；首次开启触发 `regulation:backfill`（遵循空间 `realtime` / `cron` 索引调度）。
- **Go 侧法理结构化切片（`StrategyRegulation`）**：落在 `internal/infrastructure/chunker/regulation_splitter.go`（不改 vendored Rust `anydoc`），兼容法规条文（`第X条`）、1104 填报说明（`[1.1.1 ...]`）与规范性通知（`一、`/`（一）`）；生成章节无关的稳定 `ClauseKey`（`a20.k2.x3`、`att1.a3`、`i1.1.1`），自动跳过目录、剥离网页 `javascript:void(0);`（保持 rune 偏移）与 Word 删除线 `~~`，并对 `ContentHash` 做 Markdown 格式归一化。
- **效力状态硬过滤**：枚举 `effective | partially_amended | repealed | not_yet_effective`；检索默认排除 `repealed` 与 `not_yet_effective`，`NULL` 永远可检索；`manual` 来源字段永不被定时日期规则或 LLM 覆盖。
- **双栏溯源审查工作台**：在 `VITE_MIVO_WORKBENCH_ONLY=true` 下仅放开 Chat 路由用于审查问答，强制输出引文锚点，右侧联动跳转高亮原文（PDF/Word 缓存 PDF/Excel/Markdown）。

### Wave 2：语义增强、条款图谱、确定性规则工具与微调闭环（迁移 `000145`）

- **新增 6 张表**：`clause_relations`、`citation_corrections`、`training_samples`、`golden_items`、`training_exports`、`model_versions`（同步维护 `mivosqlite` 16 表契约测试）。
- **异步语义增强 & 附件双层表格**：
  - `regulation:enrich`：为条款补全业务场景标签与通俗口径释义。
  - `regulation:tables`：原始表格存为非索引 `regulation_table` 切片，业务摘要存为可检索 `table_summary` 切片并通过 `ParentChunkID` 回溯完整原表。
- **轻量条款关联图谱（1–2 跳）**：第 1 跳覆盖全部 5 类关系边，第 2 跳仅沿 `amends` / `repeals` 扩展；严格 fail-closed 空间 ACL 与效力过滤，单次查询最多补充 **5 条**关联条款；`amends`/`repeals` 仅作提示，绝不自动改写文档 `effectiveness_status`。
- **纯 Go 确定性规则工具 `rule_calc`**：无 Python 沙箱；提供 `ratio_threshold`（`math/big.Rat` 精确有理数）、`date_window`（闰年/月末/季末收敛）与有界递归下降 `formula_verify`（支持 `[G01_1.1]` 变量与 `ABS`/`ROUND`/`MIN`/`MAX`/`SUM`/`IF`）。
- **专家引用纠偏与自动化造数**：
  - `POST /api/v1/citation-corrections`：要求错召回文档空间 `Editor+`、正确条款空间 `Viewer+`（排除在 Member API Key 白名单外）。
  - `regulation:synthesize` + `regulation:mine_negatives`：教师模型合成口语化场景提问；难负样本经 **3 层假负例过滤**（同条款/替代链 → Reranker `>= pos * 0.95` → 打标模型可答性复核，最多保留 3 条）。
  - 导出训练语料支持全部开启制度模式的空间（含个人私密库），但 **黄金集（`golden_items`）严格禁止导出**（防评估污染）。
- **黄金集门禁与双槽热重载（`trainer/` + `mivo-reranker/`）**：
  - 全部 17 个 `/api/v1/training/*` 接口锁定 `System Admin`；上传权重包校验 tar-slip/符号链接/硬链接/4 GiB 上限/版本标签/常量时间 SHA-256，并在原子 `rename` 前 `chmod 0755` 适配非 root `USER mivo`。
  - Nginx 对 `^/api/v1/training/models/?$` 单独放宽至 `MAX_MODEL_ARCHIVE_SIZE`（默认 `4096M`）并关闭请求缓冲；前端评估/激活/回滚超时 `600s`、导出超时 `300s`，大于 `128 MiB` 的权重包跳过浏览器端自动 SHA-256 防标签页 OOM。
  - 门禁通过条件：`trap_regressions == 0` 且 `candidate_mrr10 >= active_mrr10` 且 `candidate_recall5 >= active_recall5`；禁止重复评估当前 `active` 版本。

### 替代候选治理规则（上线打磨）

- **串行防竞态**：`knowledge_post_process.go` 与 `handleBackfill` 不再并行入队 `regulation:supersede`，统一由 `handleMetadata` 在持久化 `effective_date` / `doc_number` 后链式触发。
- **双向排序与自愈**：`orderSupersedePair` 在双方均有 `effective_date` 且不同时始终以**生效日期较晚**者为新文档；`UpsertSupersedeCandidate` 按无序文档对去重，原地翻转反向 `pending` 行，绝不覆盖或重复生成已人工处理的记录；手动 PATCH `effective_date` 后自动重排关联 `pending` 候选。
- **前端推荐与防竞态对调**：接口水合 `new/old_effective_date`、`new/old_doc_number` 与 `recommended_new_knowledge_id`；抽屉自动将较晚生效文档置顶并标注「推荐（生效较晚）」，提供 **「对调新旧」** 按钮，提交时显式传 `old_knowledge_id`（`OrientSupersedeCandidate` 事务幂等翻转，防并发误废新规）。
- **同文号默认同一文档 & 自动去重**：`DocNumberStemMatch` 命中且 `title_similarity >= 0.60` 一律归类为 `duplicate`；其中 **`title_similarity > 0.90`** 时按严格可传递全序 `chooseDuplicateKeeper` 保留最优副本，同步停用另一份的 `knowledges.enable_status`、`chunks.is_enabled` 与 `embeddings.is_enabled`（不删源文件、不改 `effectiveness_status`），候选置为 `dismissed`（`resolved_by = 'system:auto_dedup'`）。

### 工作台界面裁剪（`mivoMode.ts`）

- 在 `VITE_MIVO_WORKBENCH_ONLY=true` 下保留上游源码，隐藏 `weknoracloud` 及全部 7 项上游「发布集成」（`integration-{im,embed,api,mcpserver,cli,chrome,claw}`）；外部只读检索统一使用 `账户 → 个人 API Key` 内置 Go MCP Server（`/mcp`，`ADR-0005`）。

## 3. 待办与 Wave 3 规划

- **运维待操作**：
  1. 在系统设置 → **制度训练与模型** 配置全局 **教师模型（Teacher Model）**。
  2. 单独重建重启 `Mivo-frontend` 使隐藏 `WeKnora Cloud` 与全部「发布集成」的改动生效（无需重启 `Mivo-app`）。
- **Wave 3（暂未排期）**：`BAAI/bge-m3` 向量模型对比学习微调（需同步规划 1024 维索引灰度重建策略）、全自动云 GPU 训练调度与跨文档冲突图谱增强。
