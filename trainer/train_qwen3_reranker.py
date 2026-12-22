"""Cloud GPU LoRA fine-tuning CLI for Qwen3-Reranker (CausalLM yes/no logits).

Trains ``Qwen/Qwen3-Reranker-4B`` (or 0.6B / 8B) from a Mivo export bundle zip
using the official Qwen3-Reranker chat template and yes/no log-odds margin
``logit("yes") - logit("no")``. Combines listwise InfoNCE over each query's
(1 positive + hard negatives) group with an auxiliary balanced binary
cross-entropy loss so both ranking order (MRR/Recall) and absolute sigmoid
probabilities stay well-calibrated for Mivo's ``rerank_threshold``.

At the end of training, the best validation LoRA adapter is merged back into a
clean, zero-PEFT HuggingFace ``Qwen3ForCausalLM`` checkpoint (BF16 safetensors)
and packaged via :mod:`trainer.package_weights` into ``weights.tar.gz`` +
``weights.tar.gz.sha256`` with ``architecture="qwen3_reranker"`` and
``rerank_instruction`` recorded in ``manifest.json``.
"""

from __future__ import annotations

import argparse
import json
import math
import os
import random
import shutil
import time
from dataclasses import dataclass
from pathlib import Path
from typing import Any

try:
    from trainer.dataset import (
        PreparedDataset,
        TrainingSample,
        load_export_bundle,
        split_samples,
    )
    from trainer.package_weights import (
        default_version_tag,
        package_weights,
        validate_version_tag,
        verify_weights_archive,
    )
except ImportError:
    from dataset import (  # type: ignore[no-redef]
        PreparedDataset,
        TrainingSample,
        load_export_bundle,
        split_samples,
    )
    from package_weights import (  # type: ignore[no-redef]
        default_version_tag,
        package_weights,
        validate_version_tag,
        verify_weights_archive,
    )

QWEN3_SYSTEM_PREFIX = (
    "<|im_start|>system\n"
    "Judge whether the Document meets the requirements based on the Query and the Instruct provided. "
    'Note that the answer can only be "yes" or "no".<|im_end|>\n'
    "<|im_start|>user\n"
)
QWEN3_ASSISTANT_SUFFIX = "<|im_end|>\n<|im_start|>assistant\n<think>\n\n</think>\n\n"
DEFAULT_QWEN3_INSTRUCTION = (
    "Given a web search query, retrieve relevant passages that answer the query"
)
DEFAULT_LORA_TARGET_MODULES = (
    "q_proj",
    "k_proj",
    "v_proj",
    "o_proj",
    "gate_proj",
    "up_proj",
    "down_proj",
)


@dataclass(frozen=True)
class Qwen3TrainConfig:
    bundle: Path
    output_dir: Path
    base_model: str
    version: str
    instruction: str
    golden_eval: Path | None
    precision: str  # "bf16" | "fp16"
    groups_per_step: int
    grad_accum: int
    max_tokens_per_fwd: int
    grad_checkpointing: bool
    skip_base_eval: bool
    lr: float
    weight_decay: float
    warmup_ratio: float
    epochs: int
    train_group_size: int
    max_len: int
    val_ratio: float
    eval_batch_size: int
    evals_per_epoch: int
    lora_r: int
    lora_alpha: int
    lora_dropout: float
    temperature: float
    bce_weight: float
    seed: int
    deduplicate: bool
    skip_package: bool
    dry_run: bool


def format_qwen3_body(query: str, document: str, instruction: str = DEFAULT_QWEN3_INSTRUCTION) -> str:
    """Format the user-turn body matching official Qwen3-Reranker chat_template.jinja."""
    return f"<Instruct>: {instruction}\n<Query>: {query}\n<Document>: {document}"


def encode_qwen3_pair(
    tokenizer: Any,
    query: str,
    document: str,
    *,
    prefix_ids: list[int],
    suffix_ids: list[int],
    max_len: int,
    instruction: str = DEFAULT_QWEN3_INSTRUCTION,
) -> list[int]:
    """Encode (instruction, query, document) keeping prefix & assistant suffix intact."""
    budget = max(16, max_len - len(prefix_ids) - len(suffix_ids))
    body = format_qwen3_body(query, document, instruction=instruction)
    body_ids = tokenizer.encode(
        body,
        add_special_tokens=False,
        truncation=True,
        max_length=budget,
    )
    return prefix_ids + body_ids + suffix_ids


def left_pad_sequences(
    sequences: list[list[int]],
    pad_token_id: int,
    pad_to_multiple_of: int = 8,
) -> tuple[list[list[int]], list[list[int]]]:
    """Left-pad token ID lists so position -1 is always the final suffix token."""
    if not sequences:
        return [], []
    max_seq = max(len(s) for s in sequences)
    if pad_to_multiple_of > 1:
        rem = max_seq % pad_to_multiple_of
        if rem:
            max_seq += pad_to_multiple_of - rem
    padded_ids: list[list[int]] = []
    masks: list[list[int]] = []
    for seq in sequences:
        pad_len = max_seq - len(seq)
        padded_ids.append([pad_token_id] * pad_len + seq)
        masks.append([0] * pad_len + [1] * len(seq))
    return padded_ids, masks


def compute_group_ranking_loss(
    margins: Any,
    valid_mask: Any,
    *,
    temperature: float = 1.0,
    bce_weight: float = 0.25,
) -> tuple[Any, float, float]:
    """Listwise InfoNCE + balanced auxiliary BCE over yes/no margins ``[B, G]``.

    Index 0 in each group is the positive passage; indices 1..G-1 are hard negatives.
    Invalid padded slots have ``valid_mask == False`` and are masked out of both terms.
    """
    import torch
    import torch.nn.functional as F

    scaled = margins / max(temperature, 1e-6)
    masked_scaled = scaled.masked_fill(~valid_mask, -1e4)
    targets = torch.zeros(margins.size(0), dtype=torch.long, device=margins.device)
    infonce = F.cross_entropy(masked_scaled, targets)

    pos_margins = margins[:, 0]
    pos_bce = F.binary_cross_entropy_with_logits(pos_margins, torch.ones_like(pos_margins))

    neg_margins = margins[:, 1:]
    neg_mask = valid_mask[:, 1:].float()
    neg_bce_raw = F.binary_cross_entropy_with_logits(
        neg_margins,
        torch.zeros_like(neg_margins),
        reduction="none",
    )
    neg_denom = neg_mask.sum().clamp_min(1.0)
    neg_bce = (neg_bce_raw * neg_mask).sum() / neg_denom
    bce = 0.5 * pos_bce + 0.5 * neg_bce

    total = infonce + bce_weight * bce
    return total, float(infonce.detach().item()), float(bce.detach().item())


def _forward_margins(
    model: Any,
    input_ids: Any,
    attention_mask: Any,
    yes_id: int,
    no_id: int,
) -> Any:
    """Compute final-token ``logit(yes) - logit(no)`` using logits_to_keep=1 when supported."""
    try:
        outputs = model(
            input_ids=input_ids,
            attention_mask=attention_mask,
            use_cache=False,
            logits_to_keep=1,
            return_dict=True,
        )
    except TypeError:
        outputs = model(
            input_ids=input_ids,
            attention_mask=attention_mask,
            use_cache=False,
            return_dict=True,
        )
    last_logits = outputs.logits[:, -1, :]
    return last_logits[:, yes_id].float() - last_logits[:, no_id].float()


def score_pairs(
    model: Any,
    tokenizer: Any,
    pairs: list[tuple[str, str]],
    *,
    prefix_ids: list[int],
    suffix_ids: list[int],
    yes_id: int,
    no_id: int,
    max_len: int,
    instruction: str,
    batch_size: int,
    device: Any,
    amp_dtype: Any,
) -> list[float]:
    """Score a flat list of (query, document) pairs returning raw yes-no margins."""
    import torch

    if not pairs:
        return []
    encoded = [
        encode_qwen3_pair(
            tokenizer,
            q,
            d,
            prefix_ids=prefix_ids,
            suffix_ids=suffix_ids,
            max_len=max_len,
            instruction=instruction,
        )
        for q, d in pairs
    ]
    # Sort by sequence length to minimize left-padding waste during evaluation.
    order = sorted(range(len(encoded)), key=lambda i: len(encoded[i]))
    pad_id = tokenizer.pad_token_id if tokenizer.pad_token_id is not None else tokenizer.eos_token_id
    scores = [0.0] * len(pairs)

    model.eval()
    with torch.inference_mode():
        for start in range(0, len(order), batch_size):
            idxs = order[start : start + batch_size]
            seqs = [encoded[i] for i in idxs]
            ids_list, mask_list = left_pad_sequences(seqs, pad_id, pad_to_multiple_of=8)
            input_ids = torch.tensor(ids_list, dtype=torch.long, device=device)
            attention_mask = torch.tensor(mask_list, dtype=torch.long, device=device)
            with torch.amp.autocast(device_type="cuda", dtype=amp_dtype, enabled=device.type == "cuda"):
                margins = _forward_margins(model, input_ids, attention_mask, yes_id, no_id)
            vals = margins.detach().float().cpu().tolist()
            for orig_idx, val in zip(idxs, vals):
                scores[orig_idx] = float(val)
    return scores


def _sigmoid(x: float) -> float:
    if x >= 0.0:
        return 1.0 / (1.0 + math.exp(-x))
    z = math.exp(x)
    return z / (1.0 + z)


def evaluate_val_samples(
    model: Any,
    tokenizer: Any,
    val_samples: list[TrainingSample],
    *,
    prefix_ids: list[int],
    suffix_ids: list[int],
    yes_id: int,
    no_id: int,
    max_len: int,
    instruction: str,
    batch_size: int,
    device: Any,
    amp_dtype: Any,
) -> dict[str, float]:
    """Evaluate MRR@10, Recall@1, Recall@3, and probability calibration on held-out samples."""
    if not val_samples:
        return {}
    pairs: list[tuple[str, str]] = []
    spans: list[tuple[int, int, int]] = []  # (start, pos_count, total_count)
    for sample in val_samples:
        start = len(pairs)
        for p in sample.pos:
            pairs.append((sample.query, p))
        for n in sample.neg:
            pairs.append((sample.query, n))
        spans.append((start, len(sample.pos), len(sample.pos) + len(sample.neg)))

    margins = score_pairs(
        model,
        tokenizer,
        pairs,
        prefix_ids=prefix_ids,
        suffix_ids=suffix_ids,
        yes_id=yes_id,
        no_id=no_id,
        max_len=max_len,
        instruction=instruction,
        batch_size=batch_size,
        device=device,
        amp_dtype=amp_dtype,
    )

    mrr10_sum = 0.0
    r1_sum = 0.0
    r3_sum = 0.0
    pos_probs: list[float] = []
    neg_probs: list[float] = []
    for start, pos_cnt, total_cnt in spans:
        group_scores = margins[start : start + total_cnt]
        for idx, sc in enumerate(group_scores):
            prob = _sigmoid(sc)
            if idx < pos_cnt:
                pos_probs.append(prob)
            else:
                neg_probs.append(prob)
        ranked = sorted(range(total_cnt), key=lambda i: group_scores[i], reverse=True)
        best_rank = 0
        for rank_idx, orig in enumerate(ranked, start=1):
            if orig < pos_cnt:
                best_rank = rank_idx
                break
        if 1 <= best_rank <= 10:
            mrr10_sum += 1.0 / best_rank
        if best_rank == 1:
            r1_sum += 1.0
        if 1 <= best_rank <= 3:
            r3_sum += 1.0

    n = float(len(spans))
    return {
        "val_samples": len(spans),
        "val_mrr10": round(mrr10_sum / n, 6),
        "val_recall1": round(r1_sum / n, 6),
        "val_recall3": round(r3_sum / n, 6),
        "val_mean_pos_prob": round(sum(pos_probs) / max(1, len(pos_probs)), 4),
        "val_mean_neg_prob": round(sum(neg_probs) / max(1, len(neg_probs)), 4),
    }


def evaluate_golden_file(
    model: Any,
    tokenizer: Any,
    golden_path: Path | None,
    *,
    prefix_ids: list[int],
    suffix_ids: list[int],
    yes_id: int,
    no_id: int,
    max_len: int,
    instruction: str,
    batch_size: int,
    device: Any,
    amp_dtype: Any,
) -> dict[str, Any]:
    """Read-only evaluation on exported Mivo golden_items (never used in training)."""
    if golden_path is None or not golden_path.is_file():
        return {}
    items = json.loads(golden_path.read_text(encoding="utf-8"))
    if not isinstance(items, list) or not items:
        return {}

    pairs: list[tuple[str, str]] = []
    meta: list[tuple[int, int, int, bool, str]] = []
    for item in items:
        query = (item.get("query") or "").strip()
        exp_texts = [
            (e.get("text") or "").strip()
            for e in (item.get("expected") or [])
            if (e.get("text") or "").strip()
        ]
        dist_texts = [
            (d.get("text") or "").strip()
            for d in (item.get("distractors") or [])
            if (d.get("text") or "").strip()
        ]
        if not query or not exp_texts:
            continue
        start = len(pairs)
        for t in exp_texts:
            pairs.append((query, t))
        for t in dist_texts:
            pairs.append((query, t))
        meta.append((start, len(exp_texts), len(exp_texts) + len(dist_texts), bool(item.get("is_trap")), query))

    if not meta:
        return {}
    margins = score_pairs(
        model,
        tokenizer,
        pairs,
        prefix_ids=prefix_ids,
        suffix_ids=suffix_ids,
        yes_id=yes_id,
        no_id=no_id,
        max_len=max_len,
        instruction=instruction,
        batch_size=batch_size,
        device=device,
        amp_dtype=amp_dtype,
    )

    mrr10_sum = 0.0
    r1_sum = 0.0
    trap_total = 0
    trap_top1 = 0
    misses: list[dict[str, Any]] = []
    for start, exp_cnt, total_cnt, is_trap, query in meta:
        group_scores = margins[start : start + total_cnt]
        ranked = sorted(range(total_cnt), key=lambda i: group_scores[i], reverse=True)
        best_rank = next((r for r, idx in enumerate(ranked, start=1) if idx < exp_cnt), 0)
        if 1 <= best_rank <= 10:
            mrr10_sum += 1.0 / best_rank
        if best_rank == 1:
            r1_sum += 1.0
        else:
            misses.append({"query": query[:60], "rank": best_rank, "is_trap": is_trap})
        if is_trap:
            trap_total += 1
            if best_rank == 1:
                trap_top1 += 1

    n = float(len(meta))
    return {
        "golden_items": len(meta),
        "golden_mrr10": round(mrr10_sum / n, 6),
        "golden_recall1": round(r1_sum / n, 6),
        "golden_trap_top1": trap_top1,
        "golden_trap_total": trap_total,
        "golden_misses": misses[:10],
    }


def _select_group_passages(
    sample: TrainingSample,
    group_size: int,
    rng: random.Random,
) -> tuple[list[str], list[bool]]:
    """Build [pos, neg_1, ..., neg_{G-1}] plus valid_mask for a single query group."""
    pos = rng.choice(sample.pos)
    negs = list(sample.neg)
    need_neg = max(1, group_size - 1)
    if len(negs) >= need_neg:
        chosen_negs = rng.sample(negs, need_neg)
        valid = [True] * group_size
    else:
        chosen_negs = list(negs)
        valid = [True] * (1 + len(chosen_negs))
        while len(chosen_negs) < need_neg:
            chosen_negs.append("")
            valid.append(False)
    return [pos, *chosen_negs], valid


def _build_length_bucketed_batches(
    samples: list[TrainingSample],
    *,
    effective_groups_per_step: int,
    max_tokens_per_fwd: int,
    group_size: int,
    max_len: int,
    rng: random.Random,
    megabatch_multiplier: int = 16,
) -> list[list[list[TrainingSample]]]:
    """Build optimizer-step batches containing length-bucketed, token-capped micro-batches.

    Sorting within megabatches before slicing cuts padding waste by ~3x on
    variable-length regulatory corpora while preserving cross-step randomness.
    Each returned item is one optimizer step (a list of micro-batches whose
    total group count equals ``effective_groups_per_step``, except possibly the
    final step).
    """

    def approx_group_tokens(s: TrainingSample) -> int:
        # Fast deterministic proxy (~0.75 tok/char for mixed CJK + ASCII) + prompt overhead.
        longest_chars = max(
            [len(p) for p in s.pos] + [len(n) for n in s.neg[: max(1, group_size - 1)]],
            default=128,
        )
        return min(max_len, max(64, int((len(s.query) + longest_chars) * 0.8) + 64))

    shuffled = list(samples)
    rng.shuffle(shuffled)
    mega_size = max(effective_groups_per_step, effective_groups_per_step * megabatch_multiplier)

    opt_steps: list[list[list[TrainingSample]]] = []
    for start in range(0, len(shuffled), mega_size):
        mega = shuffled[start : start + mega_size]
        mega.sort(key=approx_group_tokens)
        for step_start in range(0, len(mega), effective_groups_per_step):
            step_groups = mega[step_start : step_start + effective_groups_per_step]
            micro_batches: list[list[TrainingSample]] = []
            cur: list[TrainingSample] = []
            cur_max_tok = 0
            for s in step_groups:
                tok = approx_group_tokens(s)
                cand_max = max(cur_max_tok, tok)
                cand_tokens = (len(cur) + 1) * group_size * cand_max
                if cur and cand_tokens > max_tokens_per_fwd:
                    micro_batches.append(cur)
                    cur = [s]
                    cur_max_tok = tok
                else:
                    cur.append(s)
                    cur_max_tok = cand_max
            if cur:
                micro_batches.append(cur)
            opt_steps.append(micro_batches)

    rng.shuffle(opt_steps)
    return opt_steps


def run_qwen3_training(config: Qwen3TrainConfig) -> dict[str, Any]:
    output_dir = config.output_dir
    output_dir.mkdir(parents=True, exist_ok=True)

    manifest, samples, base_stats = load_export_bundle(
        config.bundle,
        strict_sample_count=True,
        require_negatives=True,
        deduplicate=config.deduplicate,
    )
    if not samples:
        raise ValueError("No valid training samples remained after filtering")

    train_samples, val_samples = split_samples(
        samples,
        val_ratio=config.val_ratio,
        seed=config.seed,
    )

    plan: dict[str, Any] = {
        "mode": "dry_run" if config.dry_run else "train",
        "architecture": "qwen3_reranker",
        "version": config.version,
        "base_model": config.base_model,
        "export_id": manifest.export_id,
        "instruction": config.instruction,
        "dataset": {
            "raw_rows": base_stats.raw_rows,
            "kept_rows": base_stats.kept_rows,
            "train_rows": len(train_samples),
            "val_rows": len(val_samples),
        },
        "hyperparams": {
            "precision": config.precision,
            "groups_per_step": config.groups_per_step,
            "grad_accum": config.grad_accum,
            "effective_groups_per_opt_step": config.groups_per_step * config.grad_accum,
            "max_tokens_per_fwd": config.max_tokens_per_fwd,
            "grad_checkpointing": config.grad_checkpointing,
            "train_group_size": config.train_group_size,
            "max_len": config.max_len,
            "epochs": config.epochs,
            "lr": config.lr,
            "weight_decay": config.weight_decay,
            "warmup_ratio": config.warmup_ratio,
            "lora_r": config.lora_r,
            "lora_alpha": config.lora_alpha,
            "lora_dropout": config.lora_dropout,
            "temperature": config.temperature,
            "bce_weight": config.bce_weight,
            "seed": config.seed,
        },
    }

    if config.dry_run:
        (output_dir / "train_plan.json").write_text(
            json.dumps(plan, ensure_ascii=False, indent=2) + "\n",
            encoding="utf-8",
        )
        return plan

    import torch
    from peft import LoraConfig, TaskType, get_peft_model
    from transformers import AutoModelForCausalLM, AutoTokenizer, get_cosine_schedule_with_warmup

    random.seed(config.seed)
    torch.manual_seed(config.seed)
    if torch.cuda.is_available():
        torch.cuda.manual_seed_all(config.seed)
        torch.backends.cuda.matmul.allow_tf32 = True
        torch.backends.cudnn.allow_tf32 = True

    device = torch.device("cuda:0" if torch.cuda.is_available() else "cpu")
    amp_dtype = torch.bfloat16 if config.precision == "bf16" else torch.float16

    t_start = time.time()
    print(f"[Qwen3-Reranker] Loading tokenizer & base model: {config.base_model}", flush=True)
    tokenizer = AutoTokenizer.from_pretrained(config.base_model, padding_side="left")
    if tokenizer.pad_token_id is None:
        tokenizer.pad_token = tokenizer.eos_token
    prefix_ids = tokenizer.encode(QWEN3_SYSTEM_PREFIX, add_special_tokens=False)
    suffix_ids = tokenizer.encode(QWEN3_ASSISTANT_SUFFIX, add_special_tokens=False)
    yes_id = tokenizer.convert_tokens_to_ids("yes")
    no_id = tokenizer.convert_tokens_to_ids("no")
    if not isinstance(yes_id, int) or not isinstance(no_id, int) or yes_id < 0 or no_id < 0:
        raise RuntimeError(f"Failed to resolve yes/no token ids: yes={yes_id}, no={no_id}")
    print(
        f"[Qwen3-Reranker] prefix={len(prefix_ids)} tok, suffix={len(suffix_ids)} tok, "
        f"yes_id={yes_id}, no_id={no_id}, device={device}, dtype={amp_dtype}",
        flush=True,
    )

    model = AutoModelForCausalLM.from_pretrained(
        config.base_model,
        dtype=amp_dtype,
        attn_implementation="sdpa",
    )
    model.config.use_cache = False
    model.to(device)

    # Step 0 baseline evaluation BEFORE adding/training LoRA.
    eval_history: list[dict[str, Any]] = []
    if config.skip_base_eval:
        base_eval: dict[str, Any] = {"step": 0, "epoch": 0.0, "skipped": True}
        print("[Eval][Step 0 - Base] Skipped via --skip-base-eval", flush=True)
    else:
        print("[Eval][Step 0 - Base] Running baseline evaluation...", flush=True)
        t_eval = time.time()
        base_val = evaluate_val_samples(
            model,
            tokenizer,
            val_samples,
            prefix_ids=prefix_ids,
            suffix_ids=suffix_ids,
            yes_id=yes_id,
            no_id=no_id,
            max_len=config.max_len,
            instruction=config.instruction,
            batch_size=config.eval_batch_size,
            device=device,
            amp_dtype=amp_dtype,
        )
        base_golden = evaluate_golden_file(
            model,
            tokenizer,
            config.golden_eval,
            prefix_ids=prefix_ids,
            suffix_ids=suffix_ids,
            yes_id=yes_id,
            no_id=no_id,
            max_len=config.max_len,
            instruction=config.instruction,
            batch_size=config.eval_batch_size,
            device=device,
            amp_dtype=amp_dtype,
        )
        base_eval = {
            "step": 0,
            "epoch": 0.0,
            "elapsed_s": round(time.time() - t_eval, 1),
            **base_val,
            **base_golden,
        }
        eval_history.append(base_eval)
        print(f"[Eval][Step 0 - Base] {json.dumps(base_eval, ensure_ascii=False)}", flush=True)

    # Optional gradient checkpointing (disabled on 96 GB GPUs for ~35% speedup).
    if config.grad_checkpointing:
        model.gradient_checkpointing_enable(gradient_checkpointing_kwargs={"use_reentrant": False})
        model.enable_input_require_grads()

    lora_cfg = LoraConfig(
        task_type=TaskType.CAUSAL_LM,
        r=config.lora_r,
        lora_alpha=config.lora_alpha,
        lora_dropout=config.lora_dropout,
        target_modules=list(DEFAULT_LORA_TARGET_MODULES),
        bias="none",
    )
    model = get_peft_model(model, lora_cfg)
    model.print_trainable_parameters()

    # Build optimizer & cosine schedule.
    trainable_params = [p for p in model.parameters() if p.requires_grad]
    optimizer = torch.optim.AdamW(
        trainable_params,
        lr=config.lr,
        weight_decay=config.weight_decay,
        betas=(0.9, 0.999),
    )

    effective_groups = config.groups_per_step * config.grad_accum
    opt_steps_per_epoch = math.ceil(len(train_samples) / effective_groups)
    total_opt_steps = opt_steps_per_epoch * config.epochs
    warmup_steps = max(1, int(round(total_opt_steps * config.warmup_ratio)))
    scheduler = get_cosine_schedule_with_warmup(
        optimizer,
        num_warmup_steps=warmup_steps,
        num_training_steps=total_opt_steps,
    )
    eval_interval_steps = max(1, opt_steps_per_epoch // max(1, config.evals_per_epoch))

    print(
        f"[Train] train_samples={len(train_samples)}, val_samples={len(val_samples)}, "
        f"effective_groups={effective_groups}, max_tokens_per_fwd={config.max_tokens_per_fwd}, "
        f"grad_ckpt={config.grad_checkpointing}, opt_steps_per_epoch={opt_steps_per_epoch}, "
        f"total_opt_steps={total_opt_steps}, warmup={warmup_steps}, eval_every={eval_interval_steps} steps",
        flush=True,
    )

    best_adapter_dir = output_dir / "best_lora_adapter"
    best_score_key = (-1.0, -1.0)
    best_eval_record = dict(base_eval)
    saved_best = False

    pad_id = tokenizer.pad_token_id
    rng = random.Random(config.seed)
    global_step = 0
    accum_loss = 0.0
    accum_infonce = 0.0
    accum_bce = 0.0
    accum_count = 0
    log_start = time.time()

    def run_and_track_eval(epoch_progress: float) -> None:
        nonlocal best_score_key, best_eval_record, saved_best
        t_ev = time.time()
        val_m = evaluate_val_samples(
            model,
            tokenizer,
            val_samples,
            prefix_ids=prefix_ids,
            suffix_ids=suffix_ids,
            yes_id=yes_id,
            no_id=no_id,
            max_len=config.max_len,
            instruction=config.instruction,
            batch_size=config.eval_batch_size,
            device=device,
            amp_dtype=amp_dtype,
        )
        gold_m = evaluate_golden_file(
            model,
            tokenizer,
            config.golden_eval,
            prefix_ids=prefix_ids,
            suffix_ids=suffix_ids,
            yes_id=yes_id,
            no_id=no_id,
            max_len=config.max_len,
            instruction=config.instruction,
            batch_size=config.eval_batch_size,
            device=device,
            amp_dtype=amp_dtype,
        )
        rec = {
            "step": global_step,
            "epoch": round(epoch_progress, 3),
            "elapsed_s": round(time.time() - t_ev, 1),
            **val_m,
            **gold_m,
        }
        eval_history.append(rec)
        print(f"[Eval][Step {global_step} / Ep {epoch_progress:.2f}] {json.dumps(rec, ensure_ascii=False)}", flush=True)

        score_key = (
            float(val_m.get("val_mrr10", gold_m.get("golden_mrr10", 0.0))),
            float(val_m.get("val_recall1", gold_m.get("golden_recall1", 0.0))),
        )
        if not saved_best or score_key >= best_score_key:
            best_score_key = score_key
            best_eval_record = dict(rec)
            if best_adapter_dir.exists():
                shutil.rmtree(best_adapter_dir)
            model.save_pretrained(best_adapter_dir)
            saved_best = True
            print(
                f"[Checkpoint] New best LoRA adapter saved at step {global_step} "
                f"(val_mrr10={score_key[0]:.6f}, val_recall1={score_key[1]:.6f})",
                flush=True,
            )
        model.train()

    model.train()
    optimizer.zero_grad(set_to_none=True)

    for epoch in range(config.epochs):
        opt_batches = _build_length_bucketed_batches(
            train_samples,
            effective_groups_per_step=effective_groups,
            max_tokens_per_fwd=config.max_tokens_per_fwd,
            group_size=config.train_group_size,
            max_len=config.max_len,
            rng=rng,
        )
        num_steps_epoch = len(opt_batches)

        for step_idx, micro_batches in enumerate(opt_batches):
            step_total_groups = sum(len(mb) for mb in micro_batches)
            # Encode each group once and enforce an exact padded-token ceiling
            # so approximate char-length estimates can never cause a CUDA OOM.
            encoded_step: list[tuple[list[list[int]], list[bool]]] = []
            for batch_groups in micro_batches:
                for sample in batch_groups:
                    passages, valid = _select_group_passages(sample, config.train_group_size, rng)
                    g_seqs = [
                        encode_qwen3_pair(
                            tokenizer,
                            sample.query,
                            p_text,
                            prefix_ids=prefix_ids,
                            suffix_ids=suffix_ids,
                            max_len=config.max_len,
                            instruction=config.instruction,
                        )
                        for p_text in passages
                    ]
                    encoded_step.append((g_seqs, valid))

            # Pack encoded groups into exact token-capped micro-batches.
            exact_micros: list[list[tuple[list[list[int]], list[bool]]]] = []
            cur_mb: list[tuple[list[list[int]], list[bool]]] = []
            cur_max_seq = 0
            for g_seqs, valid in encoded_step:
                g_max = max(len(s) for s in g_seqs)
                cand_max = max(cur_max_seq, g_max)
                rem = cand_max % 8
                padded_max = cand_max + (8 - rem if rem else 0)
                cand_tok = (len(cur_mb) + 1) * config.train_group_size * padded_max
                if cur_mb and cand_tok > config.max_tokens_per_fwd:
                    exact_micros.append(cur_mb)
                    cur_mb = [(g_seqs, valid)]
                    cur_max_seq = g_max
                else:
                    cur_mb.append((g_seqs, valid))
                    cur_max_seq = cand_max
            if cur_mb:
                exact_micros.append(cur_mb)

            for mb in exact_micros:
                flat_seqs = [seq for g_seqs, _ in mb for seq in g_seqs]
                valid_rows = [valid for _, valid in mb]

                ids_list, mask_list = left_pad_sequences(flat_seqs, pad_id, pad_to_multiple_of=8)
                input_ids = torch.tensor(ids_list, dtype=torch.long, device=device)
                attention_mask = torch.tensor(mask_list, dtype=torch.long, device=device)
                valid_mask = torch.tensor(valid_rows, dtype=torch.bool, device=device)

                weight = float(len(mb)) / float(max(1, step_total_groups))
                with torch.amp.autocast(device_type="cuda", dtype=amp_dtype, enabled=device.type == "cuda"):
                    flat_margins = _forward_margins(model, input_ids, attention_mask, yes_id, no_id)
                    margins = flat_margins.view(len(mb), config.train_group_size)
                    loss, infonce_val, bce_val = compute_group_ranking_loss(
                        margins,
                        valid_mask,
                        temperature=config.temperature,
                        bce_weight=config.bce_weight,
                    )
                    scaled_loss = loss * weight

                scaled_loss.backward()
                accum_loss += float(loss.detach().item()) * weight
                accum_infonce += infonce_val * weight
                accum_bce += bce_val * weight

            accum_count += 1
            torch.nn.utils.clip_grad_norm_(trainable_params, max_norm=1.0)
            optimizer.step()
            scheduler.step()
            optimizer.zero_grad(set_to_none=True)
            global_step += 1

            if global_step % 10 == 0 or global_step == 1 or global_step == total_opt_steps:
                dt = max(1e-6, time.time() - log_start)
                lr_now = scheduler.get_last_lr()[0]
                avg_l = accum_loss / max(1, accum_count)
                avg_nce = accum_infonce / max(1, accum_count)
                avg_bce = accum_bce / max(1, accum_count)
                vram_gb = (
                    torch.cuda.max_memory_allocated(device) / (1024**3)
                    if torch.cuda.is_available()
                    else 0.0
                )
                pct = 100.0 * global_step / max(1, total_opt_steps)
                sec_per_step = dt / max(1, global_step)
                eta_min = sec_per_step * max(0, total_opt_steps - global_step) / 60.0
                print(
                    f"[Step {global_step:4d}/{total_opt_steps} ({pct:5.1f}%)] "
                    f"loss={avg_l:.4f} (nce={avg_nce:.4f}, bce={avg_bce:.4f}) "
                    f"lr={lr_now:.2e} vram_peak={vram_gb:.1f}GB "
                    f"speed={sec_per_step:.2f}s/step eta={eta_min:.1f}m",
                    flush=True,
                )
                accum_loss = 0.0
                accum_infonce = 0.0
                accum_bce = 0.0
                accum_count = 0

            is_last_step_in_epoch = step_idx == num_steps_epoch - 1
            if (
                global_step % eval_interval_steps == 0
                and not is_last_step_in_epoch
                and global_step < total_opt_steps
            ):
                run_and_track_eval(epoch + (step_idx + 1) / float(num_steps_epoch))

        # Always evaluate at the end of every epoch.
        run_and_track_eval(float(epoch + 1))

    # Reload best adapter if saved, verify parity, merge LoRA -> clean HuggingFace checkpoint.
    print("[Merge] Loading best LoRA adapter and merging into clean BF16 checkpoint...", flush=True)
    if saved_best and best_adapter_dir.is_dir():
        from peft import PeftModel

        # Capture pre-merge reference scores on a few validation pairs to verify merge parity.
        probe_pairs = [(s.query, s.pos[0]) for s in (val_samples[:4] or train_samples[:4])]
        del model
        if torch.cuda.is_available():
            torch.cuda.empty_cache()

        base_fresh = AutoModelForCausalLM.from_pretrained(
            config.base_model,
            dtype=amp_dtype,
            attn_implementation="sdpa",
        )
        base_fresh.to(device)
        peft_loaded = PeftModel.from_pretrained(base_fresh, best_adapter_dir)
        pre_merge_scores = score_pairs(
            peft_loaded,
            tokenizer,
            probe_pairs,
            prefix_ids=prefix_ids,
            suffix_ids=suffix_ids,
            yes_id=yes_id,
            no_id=no_id,
            max_len=config.max_len,
            instruction=config.instruction,
            batch_size=len(probe_pairs),
            device=device,
            amp_dtype=amp_dtype,
        )
        merged_model = peft_loaded.merge_and_unload()
    else:
        probe_pairs = [(s.query, s.pos[0]) for s in (val_samples[:4] or train_samples[:4])]
        pre_merge_scores = score_pairs(
            model,
            tokenizer,
            probe_pairs,
            prefix_ids=prefix_ids,
            suffix_ids=suffix_ids,
            yes_id=yes_id,
            no_id=no_id,
            max_len=config.max_len,
            instruction=config.instruction,
            batch_size=len(probe_pairs),
            device=device,
            amp_dtype=amp_dtype,
        )
        merged_model = model.merge_and_unload()

    merged_model.eval()
    post_merge_scores = score_pairs(
        merged_model,
        tokenizer,
        probe_pairs,
        prefix_ids=prefix_ids,
        suffix_ids=suffix_ids,
        yes_id=yes_id,
        no_id=no_id,
        max_len=config.max_len,
        instruction=config.instruction,
        batch_size=len(probe_pairs),
        device=device,
        amp_dtype=amp_dtype,
    )
    max_merge_diff = max(
        (abs(a - b) for a, b in zip(pre_merge_scores, post_merge_scores)),
        default=0.0,
    )
    print(f"[Merge] Parity check max_abs_diff={max_merge_diff:.6f}", flush=True)

    checkpoint_dir = output_dir / "checkpoint"
    if checkpoint_dir.exists():
        shutil.rmtree(checkpoint_dir)
    checkpoint_dir.mkdir(parents=True, exist_ok=True)
    merged_model.save_pretrained(checkpoint_dir, safe_serialization=True, max_shard_size="4GB")
    tokenizer.save_pretrained(checkpoint_dir)

    metrics: dict[str, Any] = {
        "architecture": "qwen3_reranker",
        "rerank_instruction": config.instruction,
        "epochs": config.epochs,
        "learning_rate": config.lr,
        "train_group_size": config.train_group_size,
        "max_len": config.max_len,
        "precision": config.precision,
        "lora_r": config.lora_r,
        "lora_alpha": config.lora_alpha,
        "bce_weight": config.bce_weight,
        "total_opt_steps": total_opt_steps,
        "train_seconds": round(time.time() - t_start, 1),
        "merge_max_abs_diff": round(max_merge_diff, 6),
        "baseline_eval": base_eval,
        "best_eval": best_eval_record,
    }

    # Write manifest.json directly inside checkpoint_dir as well so directory-copy deployments work too.
    manifest_in_ckpt = {
        "version": config.version,
        "model_role": "reranker",
        "architecture": "qwen3_reranker",
        "rerank_instruction": config.instruction,
        "base_model": config.base_model,
        "export_id": manifest.export_id,
        "train_samples": len(train_samples),
        "metrics": metrics,
        "created_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
    }

    plan["eval_history"] = eval_history
    plan["best_eval"] = best_eval_record
    plan["metrics"] = metrics
    plan["checkpoint_dir"] = str(checkpoint_dir)

    if not config.skip_package:
        print("[Package] Packaging merged checkpoint into weights.tar.gz + .sha256...", flush=True)
        packaged = package_weights(
            checkpoint_dir=checkpoint_dir,
            output_dir=output_dir,
            version=config.version,
            base_model=config.base_model,
            export_id=manifest.export_id,
            train_samples=len(train_samples),
            metrics=metrics,
        )
        verify_weights_archive(packaged.archive_path, packaged.sha256_path)
        plan["artifact"] = {
            "weights_archive": str(packaged.archive_path),
            "sha256_file": str(packaged.sha256_path),
            "sha256": packaged.sha256,
            "size_mb": round(packaged.archive_path.stat().st_size / (1024 * 1024), 2),
            "manifest": packaged.manifest,
            "files": list(packaged.packaged_files),
        }

    # Persist manifest.json inside checkpoint_dir AFTER package_weights (which excludes manifest.json from source).
    (checkpoint_dir / "manifest.json").write_text(
        json.dumps(manifest_in_ckpt, ensure_ascii=False, indent=2, sort_keys=True) + "\n",
        encoding="utf-8",
    )

    (output_dir / "train_summary.json").write_text(
        json.dumps(plan, ensure_ascii=False, indent=2) + "\n",
        encoding="utf-8",
    )
    print(f"[Done] Training & packaging complete in {time.time() - t_start:.1f}s!", flush=True)
    return plan


def build_arg_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description="Fine-tune Qwen3-Reranker-4B with LoRA on a cloud GPU from a Mivo export bundle."
    )
    parser.add_argument("--bundle", required=True, help="Path to Mivo training export .zip bundle.")
    parser.add_argument("--output-dir", required=True, help="Output directory for checkpoint and weights.tar.gz.")
    parser.add_argument("--base-model", default="Qwen/Qwen3-Reranker-4B", help="Base HuggingFace model ID.")
    parser.add_argument("--version", default=None, help="Output model version tag.")
    parser.add_argument("--instruction", default=DEFAULT_QWEN3_INSTRUCTION, help="Qwen3 reranker instruction string.")
    parser.add_argument("--golden-eval", default=None, help="Optional read-only golden_eval.json for tracking metrics.")

    prec = parser.add_mutually_exclusive_group()
    prec.add_argument("--bf16", action="store_true", help="Train in bfloat16 (default, recommended).")
    prec.add_argument("--fp16", action="store_true", help="Train in float16.")

    parser.add_argument("--groups-per-step", type=int, default=4, help="Query groups per micro-step (default: 4).")
    parser.add_argument("--grad-accum", type=int, default=8, help="Gradient accumulation steps (default: 8).")
    parser.add_argument(
        "--max-tokens-per-fwd",
        type=int,
        default=12288,
        help="Max padded tokens per forward pass in length-bucketed batching (default: 12288).",
    )
    parser.add_argument(
        "--no-grad-ckpt",
        action="store_true",
        help="Disable gradient checkpointing for ~35% higher throughput on >=80 GB GPUs.",
    )
    parser.add_argument(
        "--skip-base-eval",
        action="store_true",
        help="Skip Step 0 baseline evaluation when already recorded.",
    )
    parser.add_argument("--lr", type=float, default=1e-4, help="LoRA learning rate (default: 1e-4).")
    parser.add_argument("--weight-decay", type=float, default=0.01, help="AdamW weight decay (default: 0.01).")
    parser.add_argument("--warmup-ratio", type=float, default=0.06, help="Cosine warmup ratio (default: 0.06).")
    parser.add_argument("--epochs", type=int, default=2, help="Number of training epochs (default: 2).")
    parser.add_argument("--train-group-size", type=int, default=8, help="1 pos + hard negs per group (default: 8).")
    parser.add_argument("--max-len", type=int, default=1024, help="Max token length per pair (default: 1024).")
    parser.add_argument("--val-ratio", type=float, default=0.05, help="Held-out validation ratio (default: 0.05).")
    parser.add_argument("--eval-batch-size", type=int, default=32, help="Evaluation micro-batch size (default: 32).")
    parser.add_argument("--evals-per-epoch", type=int, default=2, help="Validation checkpoints per epoch (default: 2).")
    parser.add_argument("--lora-r", type=int, default=32, help="LoRA rank (default: 32).")
    parser.add_argument("--lora-alpha", type=int, default=64, help="LoRA alpha (default: 64).")
    parser.add_argument("--lora-dropout", type=float, default=0.05, help="LoRA dropout (default: 0.05).")
    parser.add_argument("--temperature", type=float, default=1.0, help="InfoNCE temperature on margins (default: 1.0).")
    parser.add_argument("--bce-weight", type=float, default=0.25, help="Auxiliary balanced BCE weight (default: 0.25).")
    parser.add_argument("--seed", type=int, default=42, help="Random seed (default: 42).")
    parser.add_argument("--no-dedup", action="store_true", help="Disable query+pos deduplication.")
    parser.add_argument("--skip-package", action="store_true", help="Skip weights.tar.gz creation.")
    parser.add_argument("--dry-run", action="store_true", help="Validate bundle and write plan without GPU.")
    return parser


def parse_config(argv: list[str] | None = None) -> Qwen3TrainConfig:
    parser = build_arg_parser()
    args = parser.parse_args(argv)
    version = validate_version_tag(args.version or default_version_tag())
    precision = "fp16" if args.fp16 else "bf16"
    return Qwen3TrainConfig(
        bundle=Path(args.bundle),
        output_dir=Path(args.output_dir),
        base_model=args.base_model,
        version=version,
        instruction=args.instruction,
        golden_eval=Path(args.golden_eval) if args.golden_eval else None,
        precision=precision,
        groups_per_step=args.groups_per_step,
        grad_accum=args.grad_accum,
        max_tokens_per_fwd=args.max_tokens_per_fwd,
        grad_checkpointing=not args.no_grad_ckpt,
        skip_base_eval=args.skip_base_eval,
        lr=args.lr,
        weight_decay=args.weight_decay,
        warmup_ratio=args.warmup_ratio,
        epochs=args.epochs,
        train_group_size=args.train_group_size,
        max_len=args.max_len,
        val_ratio=args.val_ratio,
        eval_batch_size=args.eval_batch_size,
        evals_per_epoch=args.evals_per_epoch,
        lora_r=args.lora_r,
        lora_alpha=args.lora_alpha,
        lora_dropout=args.lora_dropout,
        temperature=args.temperature,
        bce_weight=args.bce_weight,
        seed=args.seed,
        deduplicate=not args.no_dedup,
        skip_package=args.skip_package,
        dry_run=args.dry_run,
    )


def main(argv: list[str] | None = None) -> int:
    config = parse_config(argv)
    result = run_qwen3_training(config)
    print(json.dumps(result, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
