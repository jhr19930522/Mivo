# Mivo Cloud GPU Reranker Trainer (ADR-0007)

Self-contained fine-tuning package for `BAAI/bge-reranker-v2-m3` running on a **rented cloud GPU** (AutoDL, RunPod, Lambda Labs, etc.).

> **Policy & Hardware Guardrails (ADR-0006 & ADR-0007)**
> - **Never** fine-tune on the local RTX 5060 8 GB serving GPU; full cross-encoder fine-tuning requires ~9–18 GB VRAM and must not compete with interactive retrieval.
> - Only active synthetic queries (from the configured **Teacher Model**) and **Citation Correction** samples are exported by Mivo. The **Golden Dataset** is **never** exported and stays strictly local for Gatekeeper evaluation before live promotion.

## Recommended Cloud GPU Spec

- **GPU**: 1x RTX 4090 (24 GB), L40S (48 GB), or A100 (40/80 GB) with CUDA 12.x
- **Python**: 3.10 – 3.12 (PyTorch 2.5+ image)
- **Disk**: >= 30 GB free (base model weights + checkpoint + packaged `weights.tar.gz`)

---

## Step-by-Step Runbook

### 1. Export Training Bundle from Mivo

As a **System Admin**, open **System Settings -> Training & Models** in Mivo and export active training samples (`POST /api/v1/training/exports`), then download the resulting `.zip` bundle (e.g. `mivo-training-export-<id>.zip`).

Locked bundle contents:
- `manifest.json`: `export_id`, `created_at`, `sample_count`, `base_model`, `schema_version` (`1`), `sha256_samples`
- `samples.jsonl`: one JSON line per active sample (`id`, `query`, `pos`, `neg`, `origin`)

### 2. Provision Cloud GPU & Upload Files

Copy the `trainer/` directory and the downloaded export zip onto the cloud GPU instance (e.g. via `scp`, AutoDL JupyterLab upload, or RunPod volume):

```bash
# Example on AutoDL / RunPod / Lambda
mkdir -p /root/mivo-train
# Upload trainer/ and export.zip into /root/mivo-train/
cd /root/mivo-train
```

### 3. Install Dependencies

```bash
python -m venv .venv
source .venv/bin/activate
pip install --upgrade pip
pip install -r trainer/requirements.txt
```

If running on AutoDL or another China-region cloud GPU where HuggingFace Hub access is slow, set the mirror before launching training:

```bash
export HF_ENDPOINT=https://hf-mirror.com
```

### 4. Preflight Dry-Run (CPU-Safe)

Validate zip integrity, `sha256_samples`, FlagEmbedding JSONL conversion, CLI command assembly, and weights packager verification before spending GPU time:

```bash
python -m trainer.train_reranker \
  --bundle ./export.zip \
  --output-dir ./out/run1 \
  --version reranker-v20261206-120000 \
  --dry-run
```

Inspect `./out/run1/train_plan.json` to confirm sample counts, deduplication stats, and the exact `FlagEmbedding` command.

### 5. Launch Fine-Tuning on Cloud GPU

Single-GPU run (RTX 4090 / A100 / L40S with `--bf16`):

```bash
python -m trainer.train_reranker \
  --bundle ./export.zip \
  --output-dir ./out/run1 \
  --base-model BAAI/bge-reranker-v2-m3 \
  --version reranker-v20261206-120000 \
  --bf16 \
  --batch-size 2 \
  --grad-accum 8 \
  --lr 1e-5 \
  --epochs 3 \
  --train-group-size 8 \
  --max-len 512
```

Notes:
- Use `--fp16` instead of `--bf16` on older Turing/Volta GPUs without BF16 support.
- `train_reranker.py` always launches via `torchrun --standalone --nproc_per_node <N>` (including single-GPU runs, as `FlagEmbedding==1.3.4` calls `torch.distributed.get_rank()` unconditionally in `AbsDataset`), passes `--gradient_checkpointing_kwargs '{"use_reentrant": false}'` and `--ddp_find_unused_parameters False` for DDP compatibility, and defaults `USE_TF=0` / `TRANSFORMERS_NO_TF=1` / `USE_FLAX=0` / `TRANSFORMERS_NO_FLAX=1` / `USE_TORCH=1` so pre-installed TensorFlow packages (e.g. protobuf `6.x` on Colab) do not break `transformers` imports.
- Pass `--nproc-per-node <N>` to scale across multi-GPU nodes.
- When training completes, `train_reranker.py` automatically packages the flat HuggingFace checkpoint + `manifest.json` into:
  - `./out/run1/weights.tar.gz`
  - `./out/run1/weights.tar.gz.sha256`

To repackage an existing checkpoint manually:

```bash
python -m trainer.package_weights \
  --checkpoint-dir ./out/run1/checkpoint \
  --output-dir ./out/run1 \
  --version reranker-v20261206-120000 \
  --export-id <export_id> \
  --train-samples <N>
```

### 6. Download Artifacts & Upload Back to Mivo

Download both `./out/run1/weights.tar.gz` and `./out/run1/weights.tar.gz.sha256` from the cloud GPU, then terminate the cloud rental.

In Mivo (**System Settings -> Training & Models -> Reranker Versions**):
1. Upload `weights.tar.gz`, entering the matching `version` tag and 64-char SHA-256 hex digest from `weights.tar.gz.sha256` (and optional `export_id`).
2. Click **Evaluate**: Mivo loads the artifact into `mivo-reranker`'s `candidate` slot beside the running `active` model and scores both against the local **Golden Dataset**.
3. Once the Gatekeeper passes (zero trap regressions + metric thresholds met), click **Activate** to atomically swap `candidate -> active` with zero downtime (ADR-0008).

---

## Offline Unit Tests (CPU, No PyTorch Required)

```bash
python -m compileall -q trainer
python -m unittest discover -s trainer/tests -v
```
