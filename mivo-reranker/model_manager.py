"""Thread-safe dual-slot reranker model manager with hot-reload and VRAM caps.

Implements ADR-0006 & ADR-0008:
- Serves ``BAAI/bge-reranker-v2-m3`` (FP16) on RTX 5060 8 GB (Blackwell sm_120)
  or CPU fallback.
- Dual slots: ``active`` (serving live traffic) and optional ``candidate``
  (loaded from ``/models/reranker/<version>/`` for zero-downtime Golden Dataset
  evaluation before atomic promotion).
- Strict version-name sanitization (``^[a-zA-Z0-9._-]+$``, no traversal or hidden
  names), atomic ``.active_version`` persistence across restarts, micro-batching
  bounded by ``MAX_BATCH_TOKENS`` (default 2048), and explicit VRAM release
  (``gc.collect()`` + ``torch.cuda.empty_cache()``).
"""

from __future__ import annotations

import gc
import logging
import math
import os
import re
import sys
import threading
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, Callable, Protocol, Sequence

logger = logging.getLogger("mivo_reranker.model_manager")

VERSION_RE = re.compile(r"^[a-zA-Z0-9._-]+$")
MAX_VERSION_LEN = 64
ACTIVE_VERSION_FILENAME = ".active_version"
VALID_SLOTS = frozenset({"active", "candidate"})
DEFAULT_BASE_VERSION = "base"


class RerankerError(Exception):
    """Base error for reranker manager operations."""


class InvalidVersionError(RerankerError, ValueError):
    """Raised when a model version name fails sanitization or path safety checks."""


class ModelNotFoundError(RerankerError, FileNotFoundError):
    """Raised when a requested model version directory does not exist."""


class InvalidSlotError(RerankerError, ValueError):
    """Raised when an unsupported slot name is requested."""


class SlotUnavailableError(RerankerError, RuntimeError):
    """Raised when the requested slot (active or candidate) has no model loaded."""

    def __init__(self, slot: str, message: str) -> None:
        super().__init__(message)
        self.slot = slot


class BatchLimitExceededError(RerankerError, ValueError):
    """Raised when len(texts) exceeds MAX_CLIENT_BATCH_SIZE."""


class TokenizationError(RerankerError, ValueError):
    """Raised when truncate=False and an input exceeds max_length."""


class RerankerBackend(Protocol):
    """Pluggable scoring backend interface (production Transformers or offline mock)."""

    def score_batch(
        self,
        query: str,
        texts: list[str],
        *,
        truncate: bool = True,
        truncation_direction: str = "Right",
    ) -> list[float]:
        """Return raw cross-encoder logits for each text in ``texts``."""

    def close(self) -> None:
        """Release model/tokenizer references."""


ModelLoader = Callable[[str, str, str, int], RerankerBackend]


def sigmoid(x: float) -> float:
    """Numerically stable logistic sigmoid matching TEI raw_scores=false."""
    if x >= 0.0:
        z = math.exp(-x)
        return 1.0 / (1.0 + z)
    z = math.exp(x)
    return z / (1.0 + z)


def validate_version_name(version: str) -> str:
    """Validate version tag strictly against ``^[a-zA-Z0-9._-]+$`` with zero traversal."""
    if not isinstance(version, str):
        raise InvalidVersionError("version must be a string")
    v = version.strip()
    if not v or len(v) > MAX_VERSION_LEN:
        raise InvalidVersionError(f"version must be 1..{MAX_VERSION_LEN} characters")
    if v in (".", "..") or v.startswith(".") or ".." in v:
        raise InvalidVersionError(f"unsafe version name rejected: {version!r}")
    if not VERSION_RE.match(v):
        raise InvalidVersionError(f"version name {version!r} must match {VERSION_RE.pattern}")
    return v


def estimate_pair_tokens(query: str, text: str) -> int:
    """Conservative tokenizer-free token count estimator for micro-batch planning.

    Counts CJK characters at ~1 token each and whitespace-delimited ASCII/Latin
    words at ~1.3 tokens each, plus special-token overhead.
    """
    combined = f"{query} {text}"
    cjk_chars = sum(1 for ch in combined if "\u4e00" <= ch <= "\u9fff")
    non_cjk = len(combined) - cjk_chars
    approx_non_cjk = max(1, (non_cjk + 3) // 4) if non_cjk > 0 else 0
    return cjk_chars + approx_non_cjk + 4


def plan_micro_batches(
    query: str,
    texts: Sequence[str],
    *,
    max_batch_tokens: int,
    max_length: int,
    truncate: bool = True,
    token_estimator: Callable[[str, str], int] | None = None,
) -> list[list[int]]:
    """Partition text indices into VRAM-bounded micro-batches.

    Mirrors TEI's padded-batch token budget (``batch_size * max_seq_len <= max_batch_tokens``)
    so peak activation memory stays bounded on an 8 GB GPU. Always advances by at
    least one item per micro-batch.
    """
    if not texts:
        return []

    budget = max(1, int(max_batch_tokens))
    estimator = token_estimator or estimate_pair_tokens
    batches: list[list[int]] = []
    current_indices: list[int] = []
    current_max_len = 0

    for idx, text in enumerate(texts):
        est = max(1, int(estimator(query, text)))
        if truncate:
            est = min(est, max_length)

        if not current_indices:
            current_indices.append(idx)
            current_max_len = est
            continue

        candidate_max_len = max(current_max_len, est)
        candidate_padded_tokens = (len(current_indices) + 1) * candidate_max_len
        if candidate_padded_tokens <= budget:
            current_indices.append(idx)
            current_max_len = candidate_max_len
        else:
            batches.append(current_indices)
            current_indices = [idx]
            current_max_len = est

    if current_indices:
        batches.append(current_indices)
    return batches


def release_vram() -> None:
    """Collect Python garbage and release cached CUDA memory when PyTorch CUDA is active."""
    gc.collect()
    torch_mod = sys.modules.get("torch")
    if torch_mod is None:
        return
    cuda = getattr(torch_mod, "cuda", None)
    if cuda is None:
        return
    try:
        if cuda.is_available():
            cuda.empty_cache()
            ipc_collect = getattr(cuda, "ipc_collect", None)
            if callable(ipc_collect):
                ipc_collect()
    except Exception:  # pragma: no cover - defensive against driver teardown
        logger.debug("Ignoring CUDA cache cleanup error", exc_info=True)


class TransformersRerankerBackend:
    """Production HuggingFace AutoModelForSequenceClassification backend (FP16 CUDA / CPU)."""

    def __init__(
        self,
        model_source: str,
        *,
        device: str = "auto",
        dtype: str = "float16",
        max_length: int = 512,
    ) -> None:
        import torch
        from transformers import AutoModelForSequenceClassification, AutoTokenizer

        if device == "auto":
            resolved_device = "cuda:0" if torch.cuda.is_available() else "cpu"
        else:
            resolved_device = device

        is_cuda = resolved_device.startswith("cuda")
        dtype_norm = dtype.strip().lower()
        if dtype_norm == "float16" and is_cuda:
            resolved_dtype = torch.float16
        elif dtype_norm == "bfloat16":
            resolved_dtype = torch.bfloat16
        else:
            resolved_dtype = torch.float32

        self._torch = torch
        self.device = resolved_device
        self.dtype = str(resolved_dtype)
        self.max_length = max_length
        resolved_source, local_only = resolve_cached_hf_snapshot(model_source)
        if resolved_source != model_source:
            logger.info(
                "Resolved HuggingFace model %s to cached local snapshot %s (local_files_only=True)",
                model_source,
                resolved_source,
            )
        self._tokenizer = AutoTokenizer.from_pretrained(
            resolved_source,
            local_files_only=local_only,
        )
        self._model = AutoModelForSequenceClassification.from_pretrained(
            resolved_source,
            torch_dtype=resolved_dtype,
            local_files_only=local_only,
        )
        self._model.to(resolved_device)
        self._model.eval()

    def estimate_tokens(self, query: str, text: str) -> int:
        if self._tokenizer is None:
            return estimate_pair_tokens(query, text)
        encoded = self._tokenizer(
            query,
            text,
            truncation=False,
            add_special_tokens=True,
            return_attention_mask=False,
            return_token_type_ids=False,
        )
        return len(encoded["input_ids"])

    def score_batch(
        self,
        query: str,
        texts: list[str],
        *,
        truncate: bool = True,
        truncation_direction: str = "Right",
    ) -> list[float]:
        if not texts:
            return []
        if self._model is None or self._tokenizer is None:
            raise RuntimeError("Reranker backend has been closed")

        self._tokenizer.truncation_side = (
            "left" if str(truncation_direction).strip().lower() == "left" else "right"
        )
        pairs = [[query, t] for t in texts]

        if not truncate:
            untruncated = self._tokenizer(
                pairs,
                padding=False,
                truncation=False,
                return_attention_mask=False,
            )
            for idx, ids in enumerate(untruncated["input_ids"]):
                if len(ids) > self.max_length:
                    raise TokenizationError(
                        f"Input at index {idx} has {len(ids)} tokens, exceeding max_length={self.max_length} with truncate=false"
                    )

        inputs = self._tokenizer(
            pairs,
            padding=True,
            truncation=truncate,
            max_length=self.max_length,
            return_tensors="pt",
        )
        inputs = {k: v.to(self.device) for k, v in inputs.items()}

        with self._torch.inference_mode():
            outputs = self._model(**inputs, return_dict=True)
            logits = outputs.logits
            if logits.ndim > 1 and logits.shape[-1] == 1:
                logits = logits.squeeze(-1)
            elif logits.ndim > 1:
                logits = logits[:, 0]
            scores = logits.detach().float().cpu().tolist()

        if isinstance(scores, (int, float)):
            return [float(scores)]
        return [float(s) for s in scores]

    def close(self) -> None:
        self._model = None
        self._tokenizer = None


_WEIGHT_FILENAMES = (
    "model.safetensors",
    "model.safetensors.index.json",
    "pytorch_model.bin",
    "pytorch_model.bin.index.json",
)
_TOKENIZER_FILENAMES = (
    "tokenizer.json",
    "sentencepiece.bpe.model",
    "tokenizer_config.json",
)


def _is_complete_snapshot_dir(path: Path) -> bool:
    if not path.is_dir():
        return False
    if not (path / "config.json").is_file():
        return False
    has_weights = any((path / name).is_file() for name in _WEIGHT_FILENAMES)
    has_tokenizer = any((path / name).is_file() for name in _TOKENIZER_FILENAMES)
    return has_weights and has_tokenizer


def resolve_cached_hf_snapshot(
    model_source: str,
    env: dict[str, str] | None = None,
) -> tuple[str, bool]:
    """Resolve ``model_source`` to a read-only local snapshot directory when cached.

    Supports both standard ``huggingface_hub`` cache layouts (``$HF_HOME/hub/models--*``)
    and TEI's direct root layout (``$HF_HOME/models--*``) so non-root ``USER mivo``
    can load pre-cached weights from a shared root-owned ``hf-cache`` volume without
    creating ``.locks`` directories or re-downloading from HuggingFace Hub.
    """
    src = model_source.strip()
    if not src:
        return model_source, False
    local_path = Path(src)
    if local_path.is_dir():
        return str(local_path), True

    # Only probe Hub caches for simple `org/repo` or `repo` identifiers.
    if os.path.isabs(src) or ".." in Path(src).parts:
        return model_source, False

    environ = os.environ if env is None else env
    roots: list[Path] = []
    seen: set[str] = set()
    for raw in (
        environ.get("HF_HUB_CACHE", ""),
        environ.get("HUGGINGFACE_HUB_CACHE", ""),
    ):
        trimmed = raw.strip()
        if trimmed and trimmed not in seen:
            seen.add(trimmed)
            roots.append(Path(trimmed))
    hf_home = environ.get("HF_HOME", "").strip()
    if hf_home:
        for candidate_root in (str(Path(hf_home) / "hub"), hf_home):
            if candidate_root not in seen:
                seen.add(candidate_root)
                roots.append(Path(candidate_root))

    repo_folder = f"models--{src.replace('/', '--')}"
    for root in roots:
        repo_dir = root / repo_folder
        snapshots_dir = repo_dir / "snapshots"
        if not snapshots_dir.is_dir():
            continue

        # Prefer revision pinned by refs/main when present and complete.
        ref_main = repo_dir / "refs" / "main"
        if ref_main.is_file():
            try:
                rev = ref_main.read_text(encoding="utf-8").strip()
            except OSError:
                rev = ""
            if rev and "/" not in rev and "\\" not in rev and rev not in (".", ".."):
                pinned = snapshots_dir / rev
                if _is_complete_snapshot_dir(pinned):
                    return str(pinned), True

        try:
            candidates = sorted(
                (p for p in snapshots_dir.iterdir() if p.is_dir()),
                key=lambda p: p.stat().st_mtime,
                reverse=True,
            )
        except OSError:
            continue
        for snap in candidates:
            if _is_complete_snapshot_dir(snap):
                return str(snap), True

    return model_source, False


def load_transformers_backend(
    model_source: str,
    device: str,
    dtype: str,
    max_length: int,
) -> RerankerBackend:
    """Default production loader backed by HuggingFace Transformers + PyTorch."""
    return TransformersRerankerBackend(
        model_source=model_source,
        device=device,
        dtype=dtype,
        max_length=max_length,
    )


@dataclass
class _LoadedSlot:
    version: str
    source: str
    backend: RerankerBackend
    infer_lock: threading.Lock = field(default_factory=threading.Lock)
    closed: bool = False


class RerankerSlotManager:
    """Thread-safe dual-slot manager supporting zero-downtime candidate evaluation & hot-swap."""

    def __init__(
        self,
        *,
        models_dir: str | os.PathLike[str] = "/models/reranker",
        default_model_id: str = "BAAI/bge-reranker-v2-m3",
        default_active_version: str = DEFAULT_BASE_VERSION,
        device: str = "auto",
        dtype: str = "float16",
        max_batch_tokens: int = 2048,
        max_client_batch_size: int = 32,
        max_length: int = 512,
        loader: ModelLoader | None = None,
        vram_cleaner: Callable[[], None] | None = None,
    ) -> None:
        self.models_dir = Path(models_dir)
        self.default_model_id = default_model_id
        self.default_active_version = validate_version_name(default_active_version)
        self.device = device
        self.dtype = dtype
        self.max_batch_tokens = max(1, int(max_batch_tokens))
        self.max_client_batch_size = max(1, int(max_client_batch_size))
        self.max_length = max(16, int(max_length))
        self._loader: ModelLoader = loader or load_transformers_backend
        self._vram_cleaner: Callable[[], None] = vram_cleaner or release_vram

        self._slot_lock = threading.RLock()
        self._lifecycle_lock = threading.Lock()
        self._active: _LoadedSlot | None = None
        self._candidate: _LoadedSlot | None = None

    @property
    def active_marker_path(self) -> Path:
        return self.models_dir / ACTIVE_VERSION_FILENAME

    def resolved_device(self) -> str:
        with self._slot_lock:
            if self._active is not None:
                dev = getattr(self._active.backend, "device", None)
                if isinstance(dev, str) and dev:
                    return dev
        if self.device != "auto":
            return self.device
        torch_mod = sys.modules.get("torch")
        if torch_mod is not None:
            cuda = getattr(torch_mod, "cuda", None)
            if cuda is not None:
                try:
                    return "cuda:0" if cuda.is_available() else "cpu"
                except Exception:
                    return "cpu"
        return "cpu"

    def resolve_version_dir(self, version: str) -> Path:
        """Sanitize version tag and resolve ``<models_dir>/<version>/`` without path traversal."""
        safe_version = validate_version_name(version)
        base_dir = self.models_dir.resolve()
        candidate_dir = self.models_dir / safe_version
        if candidate_dir.is_symlink():
            raise InvalidVersionError(f"Model version directory must not be a symlink: {safe_version!r}")
        resolved = candidate_dir.resolve()
        if resolved.parent != base_dir:
            raise InvalidVersionError(f"Model version path escapes models directory: {safe_version!r}")
        if not resolved.exists() or not resolved.is_dir():
            raise ModelNotFoundError(f"Model version {safe_version!r} not found under {self.models_dir}")
        return resolved

    def read_persisted_active_version(self) -> str | None:
        """Read ``.active_version`` marker if present and valid."""
        marker = self.active_marker_path
        if not marker.is_file() or marker.is_symlink():
            return None
        try:
            raw = marker.read_text(encoding="utf-8").strip()
        except OSError:
            return None
        if not raw:
            return None
        try:
            return validate_version_name(raw)
        except InvalidVersionError:
            logger.warning("Ignoring unsafe persisted .active_version value: %r", raw)
            return None

    def _write_persisted_active_version(self, version: str) -> None:
        safe_version = validate_version_name(version)
        self.models_dir.mkdir(parents=True, exist_ok=True)
        tmp_path = self.models_dir / f".active_version.tmp.{os.getpid()}.{threading.get_ident()}"
        try:
            tmp_path.write_text(f"{safe_version}\n", encoding="utf-8", newline="\n")
            os.replace(tmp_path, self.active_marker_path)
        finally:
            if tmp_path.exists():
                try:
                    tmp_path.unlink()
                except OSError:
                    pass

    def _dispose_slot(self, entry: _LoadedSlot | None) -> None:
        if entry is None:
            return
        with entry.infer_lock:
            entry.closed = True
            try:
                entry.backend.close()
            finally:
                entry.backend = None  # type: ignore[assignment]
        self._vram_cleaner()

    def startup_load(self) -> str:
        """Load persisted ``.active_version`` if available, else fall back to base model."""
        with self._lifecycle_lock:
            persisted = self.read_persisted_active_version()
            if persisted is not None:
                try:
                    version_dir = self.resolve_version_dir(persisted)
                    backend = self._loader(str(version_dir), self.device, self.dtype, self.max_length)
                    entry = _LoadedSlot(version=persisted, source=str(version_dir), backend=backend)
                    with self._slot_lock:
                        old_active = self._active
                        self._active = entry
                    self._dispose_slot(old_active)
                    logger.info("Loaded persisted active reranker version %s from %s", persisted, version_dir)
                    return persisted
                except Exception as exc:
                    logger.warning(
                        "Persisted active reranker version %r failed to load (%s); falling back to default model %s",
                        persisted,
                        exc,
                        self.default_model_id,
                    )

            backend = self._loader(self.default_model_id, self.device, self.dtype, self.max_length)
            entry = _LoadedSlot(
                version=self.default_active_version,
                source=self.default_model_id,
                backend=backend,
            )
            with self._slot_lock:
                old_active = self._active
                self._active = entry
            self._dispose_slot(old_active)
            logger.info("Loaded default reranker %s as active version %s", self.default_model_id, entry.version)
            return entry.version

    def shutdown(self) -> None:
        """Unload all slots cleanly on process shutdown."""
        with self._lifecycle_lock:
            with self._slot_lock:
                old_candidate = self._candidate
                old_active = self._active
                self._candidate = None
                self._active = None
            self._dispose_slot(old_candidate)
            self._dispose_slot(old_active)

    def health(self) -> tuple[bool, dict[str, Any]]:
        with self._slot_lock:
            active_version = self._active.version if self._active is not None else None
        if active_version is None:
            return False, {"status": "loading", "active_version": None}
        return True, {"status": "ok", "active_version": active_version}

    def info(self) -> dict[str, Any]:
        with self._slot_lock:
            active_version = self._active.version if self._active is not None else None
            candidate_version = self._candidate.version if self._candidate is not None else None
        return {
            "model_id": self.default_model_id,
            "active_version": active_version,
            "candidate_version": candidate_version,
            "device": self.resolved_device(),
            "max_batch_tokens": self.max_batch_tokens,
            "max_client_batch_size": self.max_client_batch_size,
        }

    def load_candidate(self, version: str, *, slot: str = "candidate") -> dict[str, Any]:
        """Load ``/models/reranker/<version>/`` into the candidate slot without disturbing active."""
        slot_norm = str(slot).strip().lower()
        if slot_norm != "candidate":
            raise InvalidSlotError(
                f"load only targets the 'candidate' slot for zero-downtime evaluation; got {slot!r}"
            )
        safe_version = validate_version_name(version)
        version_dir = self.resolve_version_dir(safe_version)

        with self._lifecycle_lock:
            # Release any previous candidate BEFORE loading the new candidate so 8 GB VRAM
            # never holds three copies simultaneously.
            with self._slot_lock:
                previous_candidate = self._candidate
                self._candidate = None
            self._dispose_slot(previous_candidate)

            backend = self._loader(str(version_dir), self.device, self.dtype, self.max_length)
            new_entry = _LoadedSlot(version=safe_version, source=str(version_dir), backend=backend)
            with self._slot_lock:
                self._candidate = new_entry
                active_version = self._active.version if self._active is not None else None

        return {
            "status": "loaded",
            "slot": "candidate",
            "version": safe_version,
            "active_version": active_version,
            "candidate_version": safe_version,
        }

    def promote_candidate(self) -> dict[str, Any]:
        """Atomically swap ``candidate -> active``, unload old active, and persist ``.active_version``."""
        with self._lifecycle_lock:
            with self._slot_lock:
                if self._candidate is None:
                    raise SlotUnavailableError("candidate", "no candidate model loaded to promote")
                new_active = self._candidate
                old_active = self._active

            # Persist marker before dropping old active so rollback is clean if disk fails.
            self._write_persisted_active_version(new_active.version)

            with self._slot_lock:
                self._active = new_active
                self._candidate = None

            previous_version = old_active.version if old_active is not None else None
            self._dispose_slot(old_active)

        return {
            "status": "promoted",
            "active_version": new_active.version,
            "previous_version": previous_version,
            "candidate_version": None,
        }

    def unload_slot(self, slot: str) -> dict[str, Any]:
        """Unload the candidate slot cleanly; rejects unloading ``active``."""
        slot_norm = str(slot).strip().lower()
        if slot_norm == "active":
            raise InvalidSlotError("cannot unload active slot")
        if slot_norm != "candidate":
            raise InvalidSlotError(f"unsupported slot {slot!r}; expected 'candidate'")

        with self._lifecycle_lock:
            with self._slot_lock:
                old_candidate = self._candidate
                self._candidate = None
            unloaded_version = old_candidate.version if old_candidate is not None else None
            self._dispose_slot(old_candidate)

        return {
            "status": "unloaded",
            "slot": "candidate",
            "unloaded_version": unloaded_version,
        }

    def reload_version(self, version: str) -> dict[str, Any]:
        """Convenience atomic reload: ``load(version, 'candidate')`` followed by ``promote()``."""
        safe_version = validate_version_name(version)
        version_dir = self.resolve_version_dir(safe_version)

        with self._lifecycle_lock:
            with self._slot_lock:
                previous_candidate = self._candidate
                self._candidate = None
            self._dispose_slot(previous_candidate)

            backend = self._loader(str(version_dir), self.device, self.dtype, self.max_length)
            new_entry = _LoadedSlot(version=safe_version, source=str(version_dir), backend=backend)

            self._write_persisted_active_version(safe_version)

            with self._slot_lock:
                old_active = self._active
                self._active = new_entry
                self._candidate = None

            previous_version = old_active.version if old_active is not None else None
            self._dispose_slot(old_active)

        return {
            "status": "reloaded",
            "active_version": safe_version,
            "previous_version": previous_version,
            "candidate_version": None,
        }

    def rerank(
        self,
        query: str,
        texts: Sequence[str],
        *,
        slot: str = "active",
        raw_scores: bool = False,
        truncate: bool = True,
        return_text: bool = False,
        truncation_direction: str = "Right",
    ) -> list[dict[str, Any]]:
        """Score ``texts`` against ``query`` using TEI-compatible micro-batched inference."""
        slot_norm = str(slot).strip().lower() or "active"
        if slot_norm not in VALID_SLOTS:
            raise InvalidSlotError(f"invalid X-Model-Slot {slot!r}; expected 'active' or 'candidate'")

        if len(texts) > self.max_client_batch_size:
            raise BatchLimitExceededError(
                f"batch size {len(texts)} exceeds MAX_CLIENT_BATCH_SIZE ({self.max_client_batch_size})"
            )

        if not texts:
            # Still verify the requested slot is loaded so callers see 409/503 consistently.
            with self._slot_lock:
                entry = self._active if slot_norm == "active" else self._candidate
                if entry is None:
                    raise SlotUnavailableError(slot_norm, f"no {slot_norm} model loaded")
            return []

        raw_logits: list[float] | None = None
        for _attempt in range(2):
            with self._slot_lock:
                entry = self._active if slot_norm == "active" else self._candidate
            if entry is None:
                raise SlotUnavailableError(slot_norm, f"no {slot_norm} model loaded")

            with entry.infer_lock:
                if entry.closed:
                    # Active slot swapped between pointer read and lock acquisition; retry once.
                    if slot_norm == "active":
                        continue
                    raise SlotUnavailableError(slot_norm, "candidate model was unloaded during request")

                estimator = getattr(entry.backend, "estimate_tokens", None)
                batches = plan_micro_batches(
                    query,
                    texts,
                    max_batch_tokens=self.max_batch_tokens,
                    max_length=self.max_length,
                    truncate=truncate,
                    token_estimator=estimator if callable(estimator) else None,
                )
                scored = [0.0] * len(texts)
                for batch_indices in batches:
                    batch_texts = [texts[i] for i in batch_indices]
                    batch_scores = entry.backend.score_batch(
                        query,
                        batch_texts,
                        truncate=truncate,
                        truncation_direction=truncation_direction,
                    )
                    if len(batch_scores) != len(batch_indices):
                        raise RuntimeError(
                            f"backend returned {len(batch_scores)} scores for {len(batch_indices)} texts"
                        )
                    for idx, score in zip(batch_indices, batch_scores):
                        scored[idx] = float(score)
                raw_logits = scored
                break

        if raw_logits is None:
            raise SlotUnavailableError(slot_norm, f"no {slot_norm} model loaded")

        results: list[dict[str, Any]] = []
        for idx, logit in enumerate(raw_logits):
            final_score = float(logit) if raw_scores else sigmoid(float(logit))
            item: dict[str, Any] = {
                "index": idx,
                "score": final_score,
            }
            if return_text:
                item["text"] = texts[idx]
            results.append(item)

        results.sort(key=lambda r: (-r["score"], r["index"]))
        return results
