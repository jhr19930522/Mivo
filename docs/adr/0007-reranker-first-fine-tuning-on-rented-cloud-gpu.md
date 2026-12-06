# Fine-Tune the Reranker First, on Rented Cloud GPUs, and Defer bge-m3 Fine-Tuning

Retrieval fine-tuning targets `BAAI/bge-reranker-v2-m3` first and runs on a rented cloud GPU, never on the local RTX 5060 Laptop (8 GB). Swapping reranker weights needs no re-indexing, and cross-encoder reranking is where confusable regulatory terms (e.g., 风险参与 vs 信贷资产转让) gain the most. Swapping `bge-m3` weights would invalidate every stored vector: the `embeddings` table holds one vector per **Chunk** with no model-version column, so embedder fine-tuning needs a separate blue/green full re-embedding project.

## Considered Options

- **Fine-tune on the local GPU beside the resident services**: Rejected. Both models are ~568M-parameter XLM-R large; full fine-tuning with AdamW needs ~9 GB, beyond the ~5.4 GB left after the ~2.6 GB idle serving footprint. A laptop GPU under sustained training load is also thermally and power constrained.
- **Freeze lower layers or use LoRA, and train locally**: Rejected in favor of cloud GPUs. It would fit in ~3 GB but would compete with interactive retrieval and cap model quality.
- **Fine-tune `bge-m3` in the same wave**: Deferred. It needs versioned embeddings plus a background full re-embed before cutover.

## Consequences

- ADR-0006 still holds: the local GPU serves only the resident inference models.
- Training corpora (**Clause** text plus synthesized queries) leave the premises for the cloud GPU. By explicit decision, every **Space**'s content is currently exportable, with no per-**Space** training consent switch. Revisit this before onboarding confidential internal policies. The **Golden Dataset** is never exported, so evaluation stays uncontaminated.
