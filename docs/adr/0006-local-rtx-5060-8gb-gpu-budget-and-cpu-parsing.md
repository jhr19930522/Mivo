# Keep Embedding and Rerank Resident on Local RTX 5060 8GB and Offload Parsing to CPU

Phase 1 will run locally on an **RTX 5060 (8 GB VRAM, Blackwell `sm_120`)** instead of relying on Google Colab tunnels. The 8 GB VRAM budget is dedicated exclusively to keeping `BAAI/bge-m3` (1024-dim, FP16) and `BAAI/bge-reranker-v2-m3` (FP16) resident (~4.0–4.6 GB combined with strict batch-token caps), while document parsing and OCR run on CPU/lightweight workers so parsing spikes never trigger GPU OOM or interrupt interactive search.

## Considered Options

- **Colab GPU + Cloudflare Tunnel in Phase 1**: Rejected as a hard dependency because session disconnects and cold starts destabilize daily development and internal trials; an external MinerU/GPU parser remains optional via HTTP config.
- **Running MinerU/Docling layout models on the 8 GB GPU**: Rejected because combining `bge-m3`, `bge-reranker-v2-m3`, and CUDA layout/OCR models exceeds safe headroom on an 8 GB card (especially under Windows WDDM overhead).

## Consequences

- Serving containers for `bge-m3` and `bge-reranker-v2-m3` must support Blackwell (`sm_120` / CUDA 12.8+) and enforce tight `max_batch_tokens` limits.
- Embedding vector dimensions remain locked to `BAAI/bge-m3` (1024-dim), enabling zero-re-embedding migration if hardware later upgrades to a 16 GB/24 GB GPU server.
