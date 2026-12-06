"""Mivo cloud GPU reranker fine-tuning package (ADR-0007).

Provides offline-verifiable dataset validation/conversion, FlagEmbedding
cross-encoder fine-tuning orchestration, and safe weights packaging for
uploading trained reranker checkpoints back to Mivo.
"""

__all__ = [
    "dataset",
    "package_weights",
    "train_reranker",
]
