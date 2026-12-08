"""Cloud GPU FlagEmbedding reranker fine-tuning CLI for Mivo (ADR-0007).

Validates a Mivo export bundle zip, prepares FlagEmbedding-compatible JSONL,
launches ``FlagEmbedding.finetune.reranker.encoder_only.base`` on a rented cloud
GPU, and packages the output checkpoint into ``weights.tar.gz`` + ``.sha256``.

Use ``--dry-run`` on CPU (without ``torch`` or ``FlagEmbedding`` installed) to
validate the export bundle, inspect the generated training command, and verify
the weights packaging pipeline end-to-end.
"""

from __future__ import annotations

import argparse
import importlib.util
import json
import os
import shlex
import shutil
import subprocess
import sys
import tempfile
from collections.abc import Mapping
from dataclasses import dataclass
from pathlib import Path
from typing import Any

try:
    from trainer.dataset import PreparedDataset, prepare_flagembedding_dataset
    from trainer.package_weights import (
        default_version_tag,
        package_weights,
        validate_version_tag,
        verify_weights_archive,
    )
except ImportError:
    from dataset import PreparedDataset, prepare_flagembedding_dataset
    from package_weights import (
        default_version_tag,
        package_weights,
        validate_version_tag,
        verify_weights_archive,
    )


# Disable TensorFlow/Flax auto-imports inside transformers so pre-installed
# cloud image TensorFlow packages (e.g. protobuf 6.x on Google Colab) do not
# collide with trainer/requirements.txt's protobuf<6 constraint.
DEFAULT_TRAINING_ENV: dict[str, str] = {
    "USE_TF": "0",
    "USE_FLAX": "0",
    "USE_TORCH": "1",
    "TRANSFORMERS_NO_TF": "1",
    "TRANSFORMERS_NO_FLAX": "1",
}


def build_training_env(base_env: Mapping[str, str] | None = None) -> dict[str, str]:
    """Build subprocess environment variables for FlagEmbedding PyTorch runs."""
    env = dict(os.environ if base_env is None else base_env)
    for key, value in DEFAULT_TRAINING_ENV.items():
        env.setdefault(key, value)
    return env


def _resolve_torchrun_executable(python_executable: str | None = None) -> str:
    """Resolve ``torchrun`` from PATH or alongside the active Python binary."""
    if shutil.which("torchrun"):
        return "torchrun"
    py_dir = Path(python_executable or sys.executable).parent
    for candidate_name in ("torchrun", "torchrun.exe"):
        candidate = py_dir / candidate_name
        if candidate.is_file():
            return str(candidate)
    return "torchrun"


@dataclass(frozen=True)
class TrainConfig:
    """Normalized fine-tuning configuration."""

    bundle: Path
    output_dir: Path
    base_model: str
    version: str
    precision: str  # "bf16" | "fp16" | "fp32"
    batch_size: int
    grad_accum: int
    lr: float
    epochs: int
    train_group_size: int
    max_len: int
    val_ratio: float
    seed: int
    deduplicate: bool
    nproc_per_node: int
    deepspeed: str | None
    dry_run: bool


def build_flagembedding_command(
    config: TrainConfig,
    train_data_path: Path,
    checkpoint_dir: Path,
    train_samples: int,
    python_executable: str | None = None,
) -> list[str]:
    """Build the FlagEmbedding encoder-only reranker fine-tuning CLI command.

    Always launches via ``torchrun --standalone`` (even when ``nproc_per_node == 1``)
    because ``FlagEmbedding==1.3.4`` calls ``torch.distributed.get_rank()``
    unconditionally inside ``AbsDataset``.
    """
    _ = python_executable  # Retained for signature compatibility.
    cmd: list[str] = [
        "torchrun",
        "--standalone",
        "--nproc_per_node",
        str(config.nproc_per_node),
        "-m",
        "FlagEmbedding.finetune.reranker.encoder_only.base",
    ]

    query_max_len = min(256, config.max_len)
    effective_batch = config.batch_size * config.grad_accum * max(1, config.nproc_per_node)
    drop_last = "True" if train_samples >= effective_batch else "False"

    cmd.extend(
        [
            "--model_name_or_path",
            config.base_model,
            "--train_data",
            str(train_data_path),
            "--output_dir",
            str(checkpoint_dir),
            "--train_group_size",
            str(config.train_group_size),
            "--query_max_len",
            str(query_max_len),
            "--passage_max_len",
            str(config.max_len),
            "--max_len",
            str(config.max_len),
            "--pad_to_multiple_of",
            "8",
            "--knowledge_distillation",
            "False",
            "--overwrite_output_dir",
            "--learning_rate",
            str(config.lr),
            "--num_train_epochs",
            str(config.epochs),
            "--per_device_train_batch_size",
            str(config.batch_size),
            "--gradient_accumulation_steps",
            str(config.grad_accum),
            "--dataloader_drop_last",
            drop_last,
            "--warmup_ratio",
            "0.1",
            "--gradient_checkpointing",
            "--gradient_checkpointing_kwargs",
            '{"use_reentrant": false}',
            "--ddp_find_unused_parameters",
            "False",
            "--weight_decay",
            "0.01",
            "--logging_steps",
            "10",
            "--save_strategy",
            "epoch",
            "--save_total_limit",
            "1",
            "--seed",
            str(config.seed),
            "--report_to",
            "none",
        ]
    )

    if config.precision == "bf16":
        cmd.append("--bf16")
    elif config.precision == "fp16":
        cmd.append("--fp16")

    if config.deepspeed:
        cmd.extend(["--deepspeed", config.deepspeed])

    return cmd


def _extract_trainer_metrics(checkpoint_dir: Path) -> dict[str, Any]:
    state_file = checkpoint_dir / "trainer_state.json"
    if not state_file.is_file():
        return {}
    try:
        state = json.loads(state_file.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError):
        return {}

    metrics: dict[str, Any] = {}
    if isinstance(state.get("global_step"), int):
        metrics["global_step"] = state["global_step"]
    if isinstance(state.get("epoch"), (int, float)):
        metrics["epoch"] = float(state["epoch"])
    log_history = state.get("log_history")
    if isinstance(log_history, list):
        for entry in reversed(log_history):
            if not isinstance(entry, dict):
                continue
            if "train_loss" in entry and "train_loss" not in metrics:
                metrics["train_loss"] = entry["train_loss"]
            if "loss" in entry and "final_step_loss" not in metrics:
                metrics["final_step_loss"] = entry["loss"]
            if "train_loss" in metrics and "final_step_loss" in metrics:
                break
    return metrics


def _verify_packager_dry_run(config: TrainConfig, prepared: PreparedDataset) -> dict[str, Any]:
    """Run an offline end-to-end packaging verification using a synthetic checkpoint."""
    with tempfile.TemporaryDirectory(prefix="mivo-dry-run-ckpt-") as tmp_dir:
        tmp_root = Path(tmp_dir)
        mock_ckpt = tmp_root / "checkpoint"
        mock_ckpt.mkdir(parents=True, exist_ok=True)
        (mock_ckpt / "config.json").write_text(
            json.dumps(
                {
                    "architectures": ["XLMRobertaForSequenceClassification"],
                    "model_type": "xlm-roberta",
                    "num_labels": 1,
                    "dry_run": True,
                }
            ),
            encoding="utf-8",
        )
        (mock_ckpt / "tokenizer_config.json").write_text(
            json.dumps({"tokenizer_class": "XLMRobertaTokenizerFast"}),
            encoding="utf-8",
        )
        (mock_ckpt / "model.safetensors").write_bytes(b"MIVO_DRY_RUN_WEIGHTS_PLACEHOLDER")

        pkg_out = tmp_root / "packaged"
        packaged = package_weights(
            checkpoint_dir=mock_ckpt,
            output_dir=pkg_out,
            version=config.version,
            base_model=config.base_model,
            export_id=prepared.manifest.export_id,
            train_samples=prepared.stats.train_rows,
            metrics={"dry_run": True},
        )
        verified = verify_weights_archive(packaged.archive_path, packaged.sha256_path)
        return {
            "packager_verified": True,
            "sample_archive_files": verified["files"],
            "sample_manifest": verified["manifest"],
        }


def run_training(config: TrainConfig) -> dict[str, Any]:
    """Execute dataset preparation, training (or dry-run verification), and packaging."""
    output_dir = config.output_dir
    dataset_dir = output_dir / "dataset"
    checkpoint_dir = output_dir / "checkpoint"
    output_dir.mkdir(parents=True, exist_ok=True)

    prepared = prepare_flagembedding_dataset(
        bundle_path=config.bundle,
        output_dir=dataset_dir,
        val_ratio=config.val_ratio,
        seed=config.seed,
        deduplicate=config.deduplicate,
    )

    cmd = build_flagembedding_command(
        config=config,
        train_data_path=prepared.train_path,
        checkpoint_dir=checkpoint_dir,
        train_samples=prepared.stats.train_rows,
    )

    plan: dict[str, Any] = {
        "mode": "dry_run" if config.dry_run else "train",
        "version": config.version,
        "base_model": config.base_model,
        "export_id": prepared.manifest.export_id,
        "bundle_base_model": prepared.manifest.base_model,
        "train_data": str(prepared.train_path),
        "val_data": str(prepared.val_path) if prepared.val_path else None,
        "checkpoint_dir": str(checkpoint_dir),
        "dataset_stats": prepared.stats.to_dict(),
        "command": cmd,
        "command_shell": " ".join(shlex.quote(part) for part in cmd),
        "env_overrides": dict(DEFAULT_TRAINING_ENV),
    }

    if config.dry_run:
        plan["packager_check"] = _verify_packager_dry_run(config, prepared)
        (output_dir / "train_plan.json").write_text(
            json.dumps(plan, ensure_ascii=False, indent=2) + "\n",
            encoding="utf-8",
        )
        return plan

    missing_deps = [
        dep for dep in ("torch", "FlagEmbedding") if importlib.util.find_spec(dep) is None
    ]
    if missing_deps:
        raise RuntimeError(
            f"Missing cloud GPU training dependencies: {', '.join(missing_deps)}. "
            "Install trainer/requirements.txt on a rented cloud GPU (ADR-0007) "
            "or pass --dry-run for offline validation."
        )

    checkpoint_dir.mkdir(parents=True, exist_ok=True)
    launch_cmd = [_resolve_torchrun_executable(), *cmd[1:]]
    subprocess.run(launch_cmd, check=True, env=build_training_env())

    metrics = _extract_trainer_metrics(checkpoint_dir)
    metrics.update(
        {
            "epochs": config.epochs,
            "learning_rate": config.lr,
            "train_group_size": config.train_group_size,
            "max_len": config.max_len,
            "precision": config.precision,
        }
    )

    packaged = package_weights(
        checkpoint_dir=checkpoint_dir,
        output_dir=output_dir,
        version=config.version,
        base_model=config.base_model,
        export_id=prepared.manifest.export_id,
        train_samples=prepared.stats.train_rows,
        metrics=metrics,
    )
    verify_weights_archive(packaged.archive_path, packaged.sha256_path)

    plan["artifact"] = {
        "weights_archive": str(packaged.archive_path),
        "sha256_file": str(packaged.sha256_path),
        "sha256": packaged.sha256,
        "manifest": packaged.manifest,
        "files": list(packaged.packaged_files),
    }
    (output_dir / "train_plan.json").write_text(
        json.dumps(plan, ensure_ascii=False, indent=2) + "\n",
        encoding="utf-8",
    )
    return plan


def build_arg_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description="Fine-tune BAAI/bge-reranker-v2-m3 on a rented cloud GPU from a Mivo export bundle (ADR-0007)."
    )
    parser.add_argument("--bundle", required=True, help="Path to Mivo training export .zip bundle.")
    parser.add_argument("--output-dir", required=True, help="Output directory for prepared data, checkpoint, and weights.tar.gz.")
    parser.add_argument("--base-model", default="BAAI/bge-reranker-v2-m3", help="Base HuggingFace model ID or local path.")
    parser.add_argument("--version", default=None, help="Output model version tag (default: reranker-vYYYYMMDD-HHMMSS).")

    precision_group = parser.add_mutually_exclusive_group()
    precision_group.add_argument("--bf16", action="store_true", help="Train in bfloat16 (recommended on RTX 4090 / A100 / L40S).")
    precision_group.add_argument("--fp16", action="store_true", help="Train in float16.")

    parser.add_argument("--batch-size", type=int, default=2, help="Per-device training batch size (default: 2).")
    parser.add_argument("--grad-accum", type=int, default=8, help="Gradient accumulation steps (default: 8).")
    parser.add_argument("--lr", type=float, default=1e-5, help="Learning rate (default: 1e-5).")
    parser.add_argument("--epochs", type=int, default=3, help="Number of training epochs (default: 3).")
    parser.add_argument("--train-group-size", type=int, default=8, help="Positive + hard negative group size (default: 8).")
    parser.add_argument("--max-len", type=int, default=512, help="Maximum sequence length (default: 512).")
    parser.add_argument("--val-ratio", type=float, default=0.0, help="Optional holdout validation ratio in [0, 1) (default: 0.0).")
    parser.add_argument("--seed", type=int, default=42, help="Random seed (default: 42).")
    parser.add_argument("--no-dedup", action="store_true", help="Disable query+positive deduplication.")
    parser.add_argument(
        "--nproc-per-node",
        type=int,
        default=1,
        help="Number of GPUs per node (always launched via torchrun --standalone for FlagEmbedding 1.3.4).",
    )
    parser.add_argument("--deepspeed", default=None, help="Optional DeepSpeed config JSON path.")
    parser.add_argument(
        "--dry-run",
        action="store_true",
        help="Validate bundle, generate FlagEmbedding JSONL, build command, and verify packager without requiring GPU/torch.",
    )
    return parser


def parse_config(argv: list[str] | None = None) -> TrainConfig:
    parser = build_arg_parser()
    args = parser.parse_args(argv)

    if args.batch_size < 1:
        parser.error("--batch-size must be >= 1")
    if args.grad_accum < 1:
        parser.error("--grad-accum must be >= 1")
    if args.lr <= 0:
        parser.error("--lr must be > 0")
    if args.epochs < 1:
        parser.error("--epochs must be >= 1")
    if args.train_group_size < 2:
        parser.error("--train-group-size must be >= 2")
    if args.max_len < 32:
        parser.error("--max-len must be >= 32")
    if args.nproc_per_node < 1:
        parser.error("--nproc-per-node must be >= 1")

    version = validate_version_tag(args.version or default_version_tag())
    if args.fp16:
        precision = "fp16"
    elif args.bf16:
        precision = "bf16"
    else:
        precision = "bf16"

    return TrainConfig(
        bundle=Path(args.bundle),
        output_dir=Path(args.output_dir),
        base_model=args.base_model,
        version=version,
        precision=precision,
        batch_size=args.batch_size,
        grad_accum=args.grad_accum,
        lr=args.lr,
        epochs=args.epochs,
        train_group_size=args.train_group_size,
        max_len=args.max_len,
        val_ratio=args.val_ratio,
        seed=args.seed,
        deduplicate=not args.no_dedup,
        nproc_per_node=args.nproc_per_node,
        deepspeed=args.deepspeed,
        dry_run=args.dry_run,
    )


def main(argv: list[str] | None = None) -> int:
    config = parse_config(argv)
    result = run_training(config)
    print(json.dumps(result, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
