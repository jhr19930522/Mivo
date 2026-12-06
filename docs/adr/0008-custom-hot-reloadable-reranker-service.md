# Serve the Reranker from a Custom Hot-Reloadable Service Instead of TEI

The fine-tunable reranker (`BAAI/bge-reranker-v2-m3`) moves from the HuggingFace TEI container to a custom `mivo-reranker` service (Python + FlagEmbedding, PyTorch cu128 for Blackwell `sm_120`). The service exposes a TEI-compatible `POST /rerank`, so the Go provider does not change. It loads versioned weights from `/models/reranker/<version>/`, and it can hold a *candidate* slot beside the *active* slot, so a candidate can be scored against the **Golden Dataset** and then promoted with zero downtime. `bge-m3` stays on TEI until embedder fine-tuning (ADR-0007) is taken up.

## Considered Options

- **Keep TEI and restart the container on each new version**: Rejected. Reranking would be unavailable for 20–40 s per swap, there would be no side-by-side candidate evaluation, and Mivo-app would need the Docker socket to restart containers, a host-level privilege escalation.
- **Replace both TEI containers**: Rejected for now. `bge-m3` weights do not change until versioned re-embedding exists, so TEI's throughput stays the better fit for it.

## Consequences

- Loading a candidate temporarily adds ~1.1 GB FP16 beside the ~2.6 GB idle footprint, which still fits the ADR-0006 budget.
- Mivo now owns a small Python serving image. Its batching caps must mirror the old TEI `--max-batch-tokens` limits.
