# Qwen3-Reranker-4B 替换部署操作手册（14GB 显存服务器）

本文档说明如何将已微调完成的 **`reranker-qwen3-4b-v20261221`**（基于 `Qwen/Qwen3-Reranker-4B`）部署到预留 **14GB 显存**的 Mivo 服务器，替换原 `bge-reranker-v2-m3`。

- **模型版本**：`reranker-qwen3-4b-v20261221`
- **推理显存实测（BF16, `max_length=1024`, `max_batch_tokens=4096`）**：常驻 `7.54 GB`，32 条长条款满载峰值预留 `8.36 GB`（远低于 14GB 预算）
- **核心指标**：807 条留出硬负例验证集 `MRR@10 = 0.9864` / `Recall@1 = 0.9752` / `Recall@3 = 0.9988`；29 条 Golden 基准 `MRR@10 = 1.0000`（陷阱题 `9/9`）

---

## 一、需要从 Google Drive 下载哪些文件到服务器

打开 Google Drive 目录：`MyDrive/Mivo-Qwen3-Reranker-4B/`。

**只需要下载以下 2 个文件（共约 `5.97 GiB`）：**

| 文件名 | 大小 | 用途 |
| :--- | ---: | :--- |
| `weights.tar.gz` | `5.97 GiB`（`6,406,436,961` 字节） | 合并完成、可直接加载的纯净 BF16 权重包 |
| `weights.tar.gz.sha256` | `< 1 KB` | 校验下载完整性 |

> **不需要下载的文件**（均为训练备份）：
> - `checkpoint/`：与 `weights.tar.gz` 内容完全一致的未压缩副本（`7.50 GB`），二选一即可，优先下载体积更小的 `weights.tar.gz`。
> - `stages/`、`best_lora_adapter/`、`inputs/`、`train.log`、`train_summary.json`：训练阶段留档，部署无需下载。

假设你将这 2 个文件下载或 `scp` 上传到了服务器的 `/tmp/qwen3-reranker/` 目录。

---

## 二、服务器部署操作步骤（Ubuntu / Linux）

以下命令默认在 **Mivo 项目根目录**（例如 `/opt/mivo` 或 `~/Mivo`，包含 `docker-compose.mivo.yml` 的目录）下执行。

### 步骤 1：校验权重包完整性

```bash
cd /tmp/qwen3-reranker
sha256sum -c weights.tar.gz.sha256
```

必须输出 `weights.tar.gz: OK`（SHA-256 应为 `1b9adf26235b364255dac0aa11578619e5d7e56cc920c668d17d17f1db6e94f3`）。若不匹配请重新下载。

---

### 步骤 2：拉取最新 Mivo 代码

新代码包含 `mivo-reranker` 对 `Qwen3ForCausalLM` 的原生支持（`transformers>=4.51.0`、官方 `<think>\n\n</think>\n\n` 模板、`yes/no` 对数几率打分、14GB 顺序卸载重载保护）以及后端 10GB 权重包上传限制：

```bash
cd /path/to/Mivo
git pull origin main
```

---

### 步骤 3：解压权重并设置 `.active_version`

```bash
# 1. 创建目标版本目录并解压
mkdir -p ./models/reranker/reranker-qwen3-4b-v20261221
tar -xzf /tmp/qwen3-reranker/weights.tar.gz -C ./models/reranker/reranker-qwen3-4b-v20261221

# 2. 确认关键文件齐全（应包含 manifest.json、config.json、tokenizer.json、model.safetensors.index.json 及 3 个 .safetensors 分片）
ls -lh ./models/reranker/reranker-qwen3-4b-v20261221

# 3. 赋予容器内非 root 用户 (mivo) 可读权限
chmod -R a+rX ./models/reranker/reranker-qwen3-4b-v20261221

# 4. 写入激活版本标记（纯文本无 BOM，单行版本号）
printf 'reranker-qwen3-4b-v20261221\n' > ./models/reranker/.active_version
cat ./models/reranker/.active_version
```

> **Windows PowerShell 环境注意**：如在 Windows 宿主机测试，切勿使用带 BOM 的 `Set-Content -Encoding UTF8`，请改用：
> ```powershell
> Set-Content -Path ".\models\reranker\.active_version" -Value "reranker-qwen3-4b-v20261221" -Encoding Ascii
> ```

---

### 步骤 4：更新服务器 `.env.mivo` 配置

编辑服务器上的 `.env.mivo`，更新/新增以下重排参数（针对 14GB 显存和 Qwen3-Reranker-4B 优化）：

```env
# 使用 BF16（Qwen3-Reranker 原生训练精度，避免 FP16 数值溢出）
BGE_RERANKER_DTYPE=bfloat16

# 放宽单条最大长度到 1024（覆盖 95% 长制度条款，避免 512 截断）
BGE_RERANKER_MAX_LENGTH=1024

# 微批 token 上限（4096 对应峰值预留显存约 8.4GB，14GB 预算下充裕）
BGE_RERANKER_MAX_BATCH_TOKENS=4096
BGE_RERANKER_MAX_CLIENT_BATCH_SIZE=32

# 热切换 4B 模型时先释放旧显存再加载新权重，防止双 4B 并发 OOM
MIVO_RERANKER_UNLOAD_BEFORE_RELOAD=true

# （可选）支持通过前端上传 4B 级别权重包（默认 4096M -> 10240M）
MAX_MODEL_ARCHIVE_SIZE=10240M
```

---

### 步骤 5：重新构建镜像并重启服务

`bge-reranker` **必须重新构建**以安装 `transformers>=4.51.0` 和新版 `model_manager.py`；如果本次也一并拉取了前端/后端更新，建议同时重建 `app` 与 `frontend`：

```bash
# 1. 重建并重启重排服务（必须）
docker compose --env-file .env.mivo -f docker-compose.mivo.yml build bge-reranker
docker compose --env-file .env.mivo -f docker-compose.mivo.yml up -d --no-deps --force-recreate --wait bge-reranker

# 2. （如同步更新了 Mivo 前后端代码）重建 app 与 frontend 并重启
docker build -f docker/Dockerfile.app --build-arg WITH_ANYDOC=0 -t mivo/app:local .
docker compose --env-file .env.mivo -f docker-compose.mivo.yml build frontend
docker compose --env-file .env.mivo -f docker-compose.mivo.yml up -d --no-build --no-deps --wait app frontend
```

> **提示**：如服务器在国内网络环境下构建，确保 `.env.mivo` 中的 `PIP_INDEX_URL` / `APT_MIRROR` / `NPM_REGISTRY` 与之前保持一致以复用缓存层。若服务器的 GPU 不是 Blackwell（如 A10 / L4 / 4090 / A100），当前 `mivo-reranker/Dockerfile` 默认的 PyTorch `cu128` 仍向下兼容 Ampere/Ada/Hopper 架构（要求宿主机 NVIDIA 驱动支持 CUDA 12.8+）；如驱动版本较低，可在构建时指定 `--build-arg TORCH_INDEX_URL=https://download.pytorch.org/whl/cu124`。

---

### 步骤 6：上线验证

1. **检查服务健康与加载架构**：
   ```bash
   curl -s http://127.0.0.1:8092/health
   echo ""
   curl -s http://127.0.0.1:8092/info
   ```
   预期返回包含：
   - `"status": "ok"`
   - `"active_version": "reranker-qwen3-4b-v20261221"`
   - `"architecture": "qwen3_reranker"`

2. **执行一次真实 `/rerank` 打分验证**：
   ```bash
   curl -s -X POST http://127.0.0.1:8092/rerank \
     -H "Content-Type: application/json" \
     -d '{
       "query": "同业交易对手项下衍生品业务收取的保证金应计入什么科目？",
       "texts": [
         "同业交易对手项下衍生品业务收取的保证金，应纳入同业存款（同业存放）统计报送，不在单位保证金存款项下统计。",
         "个人住房贷款利率定价机制及首付比例相关规定。"
       ]
     }'
   ```
   预期第 0 条得分接近 `0.95~1.00`，第 1 条得分接近 `0.00~0.05`，且排序第 0 条在前。

3. **核查 GPU 显存占用**：
   ```bash
   nvidia-smi
   ```
   确认 `Mivo-bge-reranker` 进程常驻显存约 `7.5~8.5 GB`（≤ 14 GB 预算）。

4. **检查 Mivo 后台日志与问答端到端联调**：
   ```bash
   docker logs --tail 50 Mivo-bge-reranker
   docker logs --tail 50 Mivo-app
   ```
   然后在 Mivo Web 页面执行一次问答检索，确认召回重排与正文引用均正常。

5. **（可选）清理临时下载包**：
   验证无误后可删除 `/tmp/qwen3-reranker/weights.tar.gz`，节省 ~6 GB 磁盘空间。

---

## 三、如需一键回滚到旧版 `bge-reranker-v2-m3`

由于旧模型目录（如 `./models/reranker/reranker-v20261209-all-l3/`）仍保留在原位，`mivo-reranker` 自动兼容两种架构，回滚只需两行命令：

```bash
printf 'reranker-v20261209-all-l3\n' > ./models/reranker/.active_version
docker compose --env-file .env.mivo -f docker-compose.mivo.yml restart bge-reranker
```
