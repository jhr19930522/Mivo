"""Mivo training export bundle reader, validator, and FlagEmbedding JSONL converter.

Locked export zip contract (produced by Mivo ``POST /api/v1/training/exports``):
- ``manifest.json``:
  ``{"export_id": "...", "created_at": "...", "sample_count": N,
    "base_model": "BAAI/bge-reranker-v2-m3", "schema_version": 1,
    "sha256_samples": "<64-hex>"}``
- ``samples.jsonl``:
  one JSON object per line:
  ``{"id": "...", "query": "...", "pos": ["..."], "neg": ["...", ...],
    "origin": "synthetic"|"correction"}``
"""

from __future__ import annotations

import hashlib
import hmac
import json
import os
import posixpath
import random
import re
import stat
import zipfile
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

SUPPORTED_SCHEMA_VERSION = 1
REQUIRED_BUNDLE_FILES = ("manifest.json", "samples.jsonl")
VALID_ORIGINS = frozenset({"synthetic", "correction"})
_HEX64_RE = re.compile(r"^[0-9a-fA-F]{64}$")
_DRIVE_RE = re.compile(r"^[A-Za-z]:")
_WHITESPACE_RE = re.compile(r"\s+")


class BundleValidationError(ValueError):
    """Raised when a Mivo training export bundle fails security or schema validation."""


@dataclass(frozen=True)
class ExportManifest:
    """Validated metadata from ``manifest.json`` inside a Mivo export bundle."""

    export_id: str
    created_at: str
    sample_count: int
    base_model: str
    schema_version: int
    sha256_samples: str
    raw: dict[str, Any] = field(default_factory=dict)


@dataclass(frozen=True)
class TrainingSample:
    """Validated single training sample ready for FlagEmbedding conversion."""

    sample_id: str
    query: str
    pos: tuple[str, ...]
    neg: tuple[str, ...]
    origin: str = "synthetic"

    def to_flagembedding_record(self) -> dict[str, Any]:
        """Serialize into the JSONL schema consumed by FlagEmbedding reranker training."""
        return {
            "query": self.query,
            "pos": list(self.pos),
            "neg": list(self.neg),
        }


@dataclass(frozen=True)
class DatasetStats:
    """Summary counters produced while parsing, filtering, and splitting a bundle."""

    raw_rows: int
    kept_rows: int
    dropped_empty_query: int
    dropped_empty_pos: int
    dropped_empty_neg: int
    dropped_malformed: int
    deduplicated_rows: int
    train_rows: int
    val_rows: int
    synthetic_rows: int
    correction_rows: int

    def to_dict(self) -> dict[str, int]:
        return {
            "raw_rows": self.raw_rows,
            "kept_rows": self.kept_rows,
            "dropped_empty_query": self.dropped_empty_query,
            "dropped_empty_pos": self.dropped_empty_pos,
            "dropped_empty_neg": self.dropped_empty_neg,
            "dropped_malformed": self.dropped_malformed,
            "deduplicated_rows": self.deduplicated_rows,
            "train_rows": self.train_rows,
            "val_rows": self.val_rows,
            "synthetic_rows": self.synthetic_rows,
            "correction_rows": self.correction_rows,
        }


@dataclass(frozen=True)
class PreparedDataset:
    """Result of validating and converting an export bundle into FlagEmbedding JSONL."""

    manifest: ExportManifest
    train_path: Path
    val_path: Path | None
    stats: DatasetStats


def _is_zip_symlink(info: zipfile.ZipInfo) -> bool:
    mode = (info.external_attr >> 16) & 0o170000
    return mode == stat.S_IFLNK


def validate_zip_member_name(name: str) -> str:
    """Validate a zip member path against zip-slip, absolute paths, and traversal.

    Returns the normalized POSIX relative path (without leading ``./``).
    Raises :class:`BundleValidationError` on any unsafe path.
    """
    if not name or "\x00" in name:
        raise BundleValidationError(f"Unsafe empty or NUL zip entry name: {name!r}")

    if "\\" in name:
        raise BundleValidationError(f"Backslash path separator rejected in zip entry: {name!r}")

    if name.startswith("/") or _DRIVE_RE.match(name):
        raise BundleValidationError(f"Absolute path rejected in zip entry: {name!r}")

    parts = name.split("/")
    for part in parts:
        if part == "..":
            raise BundleValidationError(f"Path traversal rejected in zip entry: {name!r}")

    normalized = posixpath.normpath(name)
    if normalized in ("", ".", "..") or normalized.startswith("../") or normalized.startswith("/"):
        raise BundleValidationError(f"Normalized zip entry escapes root: {name!r}")

    return normalized


def safe_extract_zip(bundle_path: str | os.PathLike[str], dest_dir: str | os.PathLike[str]) -> list[Path]:
    """Safely extract a zip bundle into ``dest_dir``, refusing zip-slip and symlinks."""
    bundle = Path(bundle_path)
    if not bundle.is_file():
        raise BundleValidationError(f"Export bundle does not exist: {bundle}")

    dest = Path(dest_dir).resolve()
    dest.mkdir(parents=True, exist_ok=True)
    extracted: list[Path] = []

    try:
        zf_ctx = zipfile.ZipFile(bundle, "r")
    except zipfile.BadZipFile as exc:
        raise BundleValidationError(f"Invalid zip archive {bundle}: {exc}") from exc

    with zf_ctx as zf:
        infos = zf.infolist()
        # First pass: validate EVERY entry before writing any bytes to disk.
        validated_entries: list[tuple[zipfile.ZipInfo, str, Path]] = []
        for info in infos:
            if _is_zip_symlink(info):
                raise BundleValidationError(f"Symlink entry rejected in export bundle: {info.filename!r}")
            norm_name = validate_zip_member_name(info.filename)
            if info.is_dir():
                target = (dest / norm_name).resolve()
                if not target.is_relative_to(dest):
                    raise BundleValidationError(f"Directory entry escapes destination: {info.filename!r}")
                continue
            target = (dest / norm_name).resolve()
            if not target.is_relative_to(dest):
                raise BundleValidationError(f"Zip entry escapes destination: {info.filename!r}")
            validated_entries.append((info, norm_name, target))

        # Second pass: extract validated files.
        for info, _norm_name, target in validated_entries:
            target.parent.mkdir(parents=True, exist_ok=True)
            with zf.open(info, "r") as src, open(target, "wb") as dst:
                while True:
                    chunk = src.read(65536)
                    if not chunk:
                        break
                    dst.write(chunk)
            extracted.append(target)

    return extracted


def _parse_manifest(raw_bytes: bytes) -> ExportManifest:
    try:
        data = json.loads(raw_bytes.decode("utf-8"))
    except (UnicodeDecodeError, json.JSONDecodeError) as exc:
        raise BundleValidationError(f"Invalid manifest.json: {exc}") from exc

    if not isinstance(data, dict):
        raise BundleValidationError("manifest.json must be a JSON object")

    export_id = data.get("export_id")
    if not isinstance(export_id, str) or not export_id.strip():
        raise BundleValidationError("manifest.json missing non-empty string 'export_id'")

    created_at = data.get("created_at")
    if not isinstance(created_at, str) or not created_at.strip():
        raise BundleValidationError("manifest.json missing non-empty string 'created_at'")

    sample_count = data.get("sample_count")
    if isinstance(sample_count, bool) or not isinstance(sample_count, int) or sample_count < 0:
        raise BundleValidationError("manifest.json 'sample_count' must be a non-negative integer")

    base_model = data.get("base_model")
    if not isinstance(base_model, str) or not base_model.strip():
        raise BundleValidationError("manifest.json missing non-empty string 'base_model'")

    schema_version = data.get("schema_version")
    if isinstance(schema_version, bool) or schema_version != SUPPORTED_SCHEMA_VERSION:
        raise BundleValidationError(
            f"Unsupported manifest schema_version {schema_version!r}; expected {SUPPORTED_SCHEMA_VERSION}"
        )

    sha256_samples = data.get("sha256_samples")
    if not isinstance(sha256_samples, str) or not _HEX64_RE.match(sha256_samples.strip()):
        raise BundleValidationError("manifest.json 'sha256_samples' must be a 64-character hex SHA-256 digest")

    return ExportManifest(
        export_id=export_id.strip(),
        created_at=created_at.strip(),
        sample_count=sample_count,
        base_model=base_model.strip(),
        schema_version=schema_version,
        sha256_samples=sha256_samples.strip().lower(),
        raw=data,
    )


def _normalize_text_for_key(text: str) -> str:
    return _WHITESPACE_RE.sub(" ", text.strip()).lower()


def _clean_text_list(values: Any) -> list[str]:
    if not isinstance(values, list):
        return []
    cleaned: list[str] = []
    seen: set[str] = set()
    for item in values:
        if not isinstance(item, str):
            continue
        stripped = item.strip()
        if not stripped:
            continue
        if stripped not in seen:
            seen.add(stripped)
            cleaned.append(stripped)
    return cleaned


def load_export_bundle(
    bundle_path: str | os.PathLike[str],
    *,
    strict_sample_count: bool = True,
    require_negatives: bool = True,
    deduplicate: bool = True,
) -> tuple[ExportManifest, list[TrainingSample], DatasetStats]:
    """Read and validate a Mivo export zip directly without unsafe extraction.

    Verifies:
    1. All zip entries are free of zip-slip traversal and symlinks.
    2. ``manifest.json`` and ``samples.jsonl`` exist at archive root.
    3. ``manifest.json`` conforms to ``schema_version == 1``.
    4. SHA-256 of raw ``samples.jsonl`` bytes matches ``manifest.sha256_samples``.
    5. Raw JSONL line count matches ``manifest.sample_count`` (when ``strict_sample_count`` is True).
    6. Degenerate rows (empty query, empty pos, or empty neg) are filtered out,
       negatives duplicating positives are removed, and optional deduplication merges
       negatives while preserving ``correction`` precedence.
    """
    bundle = Path(bundle_path)
    if not bundle.is_file():
        raise BundleValidationError(f"Export bundle not found: {bundle}")

    try:
        zf_ctx = zipfile.ZipFile(bundle, "r")
    except zipfile.BadZipFile as exc:
        raise BundleValidationError(f"Invalid zip archive {bundle}: {exc}") from exc

    with zf_ctx as zf:
        entries_by_name: dict[str, zipfile.ZipInfo] = {}
        for info in zf.infolist():
            if _is_zip_symlink(info):
                raise BundleValidationError(f"Symlink entry rejected in export bundle: {info.filename!r}")
            norm_name = validate_zip_member_name(info.filename)
            if info.is_dir():
                continue
            if norm_name in entries_by_name:
                raise BundleValidationError(f"Duplicate entry in export bundle: {norm_name!r}")
            entries_by_name[norm_name] = info

        for required in REQUIRED_BUNDLE_FILES:
            if required not in entries_by_name:
                raise BundleValidationError(f"Export bundle missing required file: {required}")

        manifest_bytes = zf.read(entries_by_name["manifest.json"])
        samples_bytes = zf.read(entries_by_name["samples.jsonl"])

    manifest = _parse_manifest(manifest_bytes)

    actual_sha256 = hashlib.sha256(samples_bytes).hexdigest().lower()
    if not hmac.compare_digest(actual_sha256, manifest.sha256_samples):
        raise BundleValidationError(
            f"samples.jsonl SHA-256 mismatch: manifest expects {manifest.sha256_samples}, got {actual_sha256}"
        )

    try:
        samples_text = samples_bytes.decode("utf-8")
    except UnicodeDecodeError as exc:
        raise BundleValidationError(f"samples.jsonl is not valid UTF-8: {exc}") from exc

    non_empty_lines = [line for line in samples_text.splitlines() if line.strip()]
    raw_rows = len(non_empty_lines)
    if strict_sample_count and raw_rows != manifest.sample_count:
        raise BundleValidationError(
            f"manifest.sample_count ({manifest.sample_count}) does not match samples.jsonl row count ({raw_rows})"
        )

    dropped_empty_query = 0
    dropped_empty_pos = 0
    dropped_empty_neg = 0
    dropped_malformed = 0
    parsed: list[TrainingSample] = []

    for idx, line in enumerate(non_empty_lines, start=1):
        try:
            row = json.loads(line)
        except json.JSONDecodeError:
            dropped_malformed += 1
            continue

        if not isinstance(row, dict):
            dropped_malformed += 1
            continue

        raw_query = row.get("query")
        if not isinstance(raw_query, str) or not raw_query.strip():
            dropped_empty_query += 1
            continue
        query = raw_query.strip()

        pos_list = _clean_text_list(row.get("pos"))
        if not pos_list:
            dropped_empty_pos += 1
            continue

        pos_norm_set = {_normalize_text_for_key(p) for p in pos_list}
        neg_list = [
            neg
            for neg in _clean_text_list(row.get("neg"))
            if _normalize_text_for_key(neg) not in pos_norm_set
        ]
        if require_negatives and not neg_list:
            dropped_empty_neg += 1
            continue

        sample_id = row.get("id")
        if not isinstance(sample_id, str) or not sample_id.strip():
            sample_id = f"row-{idx}"
        else:
            sample_id = sample_id.strip()

        origin = row.get("origin", "synthetic")
        if not isinstance(origin, str) or origin.strip() not in VALID_ORIGINS:
            origin = "synthetic"
        else:
            origin = origin.strip()

        parsed.append(
            TrainingSample(
                sample_id=sample_id,
                query=query,
                pos=tuple(pos_list),
                neg=tuple(neg_list),
                origin=origin,
            )
        )

    deduplicated_rows = 0
    if deduplicate:
        merged_order: list[tuple[str, tuple[str, ...]]] = []
        merged_map: dict[tuple[str, tuple[str, ...]], TrainingSample] = {}
        for sample in parsed:
            key = (
                _normalize_text_for_key(sample.query),
                tuple(_normalize_text_for_key(p) for p in sample.pos),
            )
            existing = merged_map.get(key)
            if existing is None:
                merged_order.append(key)
                merged_map[key] = sample
            else:
                deduplicated_rows += 1
                combined_neg = list(existing.neg)
                seen_neg = {_normalize_text_for_key(n) for n in combined_neg}
                for neg in sample.neg:
                    norm_neg = _normalize_text_for_key(neg)
                    if norm_neg not in seen_neg:
                        seen_neg.add(norm_neg)
                        combined_neg.append(neg)
                # Preserve citation correction origin precedence over synthetic.
                preferred_origin = (
                    "correction"
                    if "correction" in (existing.origin, sample.origin)
                    else existing.origin
                )
                merged_map[key] = TrainingSample(
                    sample_id=existing.sample_id,
                    query=existing.query,
                    pos=existing.pos,
                    neg=tuple(combined_neg),
                    origin=preferred_origin,
                )
        final_samples = [merged_map[k] for k in merged_order]
    else:
        final_samples = parsed

    synthetic_rows = sum(1 for s in final_samples if s.origin == "synthetic")
    correction_rows = sum(1 for s in final_samples if s.origin == "correction")

    stats = DatasetStats(
        raw_rows=raw_rows,
        kept_rows=len(final_samples),
        dropped_empty_query=dropped_empty_query,
        dropped_empty_pos=dropped_empty_pos,
        dropped_empty_neg=dropped_empty_neg,
        dropped_malformed=dropped_malformed,
        deduplicated_rows=deduplicated_rows,
        train_rows=len(final_samples),
        val_rows=0,
        synthetic_rows=synthetic_rows,
        correction_rows=correction_rows,
    )
    return manifest, final_samples, stats


def split_samples(
    samples: list[TrainingSample],
    val_ratio: float = 0.0,
    seed: int = 42,
) -> tuple[list[TrainingSample], list[TrainingSample]]:
    """Deterministically split samples into train and optional validation lists."""
    if not (0.0 <= val_ratio < 1.0):
        raise BundleValidationError(f"val_ratio must be in [0.0, 1.0), got {val_ratio}")

    if val_ratio == 0.0 or len(samples) < 2:
        return list(samples), []

    shuffled = list(samples)
    rng = random.Random(seed)
    rng.shuffle(shuffled)

    val_count = max(1, int(round(len(shuffled) * val_ratio)))
    if val_count >= len(shuffled):
        val_count = len(shuffled) - 1

    val_samples = shuffled[:val_count]
    train_samples = shuffled[val_count:]
    return train_samples, val_samples


def write_flagembedding_jsonl(samples: list[TrainingSample], output_path: str | os.PathLike[str]) -> Path:
    """Write samples to a UTF-8 FlagEmbedding JSONL file."""
    path = Path(output_path)
    path.parent.mkdir(parents=True, exist_ok=True)
    with open(path, "w", encoding="utf-8", newline="\n") as fh:
        for sample in samples:
            fh.write(json.dumps(sample.to_flagembedding_record(), ensure_ascii=False))
            fh.write("\n")
    return path


def prepare_flagembedding_dataset(
    bundle_path: str | os.PathLike[str],
    output_dir: str | os.PathLike[str],
    *,
    val_ratio: float = 0.0,
    seed: int = 42,
    deduplicate: bool = True,
    strict_sample_count: bool = True,
    require_negatives: bool = True,
) -> PreparedDataset:
    """Validate a Mivo export bundle and write FlagEmbedding-ready JSONL files."""
    manifest, samples, base_stats = load_export_bundle(
        bundle_path,
        strict_sample_count=strict_sample_count,
        require_negatives=require_negatives,
        deduplicate=deduplicate,
    )
    if not samples:
        raise BundleValidationError("No valid training samples remained after filtering")

    train_samples, val_samples = split_samples(samples, val_ratio=val_ratio, seed=seed)

    out_dir = Path(output_dir)
    out_dir.mkdir(parents=True, exist_ok=True)
    train_path = write_flagembedding_jsonl(train_samples, out_dir / "train.jsonl")
    val_path: Path | None = None
    if val_samples:
        val_path = write_flagembedding_jsonl(val_samples, out_dir / "val.jsonl")

    stats = DatasetStats(
        raw_rows=base_stats.raw_rows,
        kept_rows=base_stats.kept_rows,
        dropped_empty_query=base_stats.dropped_empty_query,
        dropped_empty_pos=base_stats.dropped_empty_pos,
        dropped_empty_neg=base_stats.dropped_empty_neg,
        dropped_malformed=base_stats.dropped_malformed,
        deduplicated_rows=base_stats.deduplicated_rows,
        train_rows=len(train_samples),
        val_rows=len(val_samples),
        synthetic_rows=base_stats.synthetic_rows,
        correction_rows=base_stats.correction_rows,
    )
    return PreparedDataset(
        manifest=manifest,
        train_path=train_path,
        val_path=val_path,
        stats=stats,
    )
