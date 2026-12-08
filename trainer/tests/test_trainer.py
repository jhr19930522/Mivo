"""Comprehensive CPU-only unittest suite for the Mivo trainer package (Wave 2.8).

Runs completely offline without ``torch`` or ``FlagEmbedding`` installed.
"""

from __future__ import annotations

import hashlib
import io
import json
import os
import stat
import sys
import tarfile
import tempfile
import unittest
import zipfile
from contextlib import redirect_stdout
from pathlib import Path
from unittest import mock

# Ensure repository root is importable regardless of unittest working directory.
_REPO_ROOT = Path(__file__).resolve().parents[2]
if str(_REPO_ROOT) not in sys.path:
    sys.path.insert(0, str(_REPO_ROOT))

from trainer.dataset import (
    BundleValidationError,
    load_export_bundle,
    prepare_flagembedding_dataset,
    safe_extract_zip,
    validate_zip_member_name,
)
from trainer.package_weights import (
    PackageValidationError,
    compute_file_sha256,
    package_weights,
    validate_version_tag,
    verify_weights_archive,
)
from trainer.train_reranker import (
    DEFAULT_TRAINING_ENV,
    _resolve_torchrun_executable,
    build_flagembedding_command,
    build_training_env,
    main as train_main,
    parse_config,
    run_training,
)


def _create_export_bundle(
    zip_path: Path,
    rows: list[dict | str],
    *,
    export_id: str = "exp-20261206-001",
    base_model: str = "BAAI/bge-reranker-v2-m3",
    schema_version: int = 1,
    sample_count: int | None = None,
    sha256_override: str | None = None,
    extra_entries: dict[str, bytes] | None = None,
) -> Path:
    lines: list[str] = []
    for row in rows:
        if isinstance(row, str):
            lines.append(row)
        else:
            lines.append(json.dumps(row, ensure_ascii=False))
    samples_bytes = ("\n".join(lines) + ("\n" if lines else "")).encode("utf-8")
    digest = sha256_override if sha256_override is not None else hashlib.sha256(samples_bytes).hexdigest()

    manifest = {
        "export_id": export_id,
        "created_at": "2026-12-06T09:00:00Z",
        "sample_count": len([l for l in lines if l.strip()]) if sample_count is None else sample_count,
        "base_model": base_model,
        "schema_version": schema_version,
        "sha256_samples": digest,
    }
    manifest_bytes = json.dumps(manifest, ensure_ascii=False, indent=2).encode("utf-8")

    with zipfile.ZipFile(zip_path, "w", compression=zipfile.ZIP_DEFLATED) as zf:
        zf.writestr("manifest.json", manifest_bytes)
        zf.writestr("samples.jsonl", samples_bytes)
        if extra_entries:
            for name, content in extra_entries.items():
                zf.writestr(name, content)
    return zip_path


def _create_mock_checkpoint(
    ckpt_dir: Path,
    *,
    weight_file: str = "model.safetensors",
    include_tokenizer: bool = True,
    include_config: bool = True,
    include_training_noise: bool = True,
) -> Path:
    ckpt_dir.mkdir(parents=True, exist_ok=True)
    if include_config:
        (ckpt_dir / "config.json").write_text(
            json.dumps(
                {
                    "architectures": ["XLMRobertaForSequenceClassification"],
                    "model_type": "xlm-roberta",
                    "num_labels": 1,
                }
            ),
            encoding="utf-8",
        )
    if weight_file:
        (ckpt_dir / weight_file).write_bytes(b"FAKE_SAFETENSORS_WEIGHTS_BYTES")
    if include_tokenizer:
        (ckpt_dir / "tokenizer.json").write_text(json.dumps({"version": "1.0"}), encoding="utf-8")
        (ckpt_dir / "tokenizer_config.json").write_text(
            json.dumps({"tokenizer_class": "XLMRobertaTokenizerFast"}),
            encoding="utf-8",
        )
        (ckpt_dir / "sentencepiece.bpe.model").write_bytes(b"FAKE_SPM")
    if include_training_noise:
        (ckpt_dir / "optimizer.pt").write_bytes(b"OPTIMIZER_STATE")
        (ckpt_dir / "trainer_state.json").write_text(
            json.dumps({"global_step": 120, "epoch": 3.0, "log_history": [{"train_loss": 0.142}]}),
            encoding="utf-8",
        )
        sub_ckpt = ckpt_dir / "checkpoint-40"
        sub_ckpt.mkdir(exist_ok=True)
        (sub_ckpt / "config.json").write_text("{}", encoding="utf-8")
    return ckpt_dir


class DatasetBundleTests(unittest.TestCase):
    def setUp(self) -> None:
        self._tmp = tempfile.TemporaryDirectory(prefix="mivo-trainer-test-")
        self.root = Path(self._tmp.name)

    def tearDown(self) -> None:
        self._tmp.cleanup()

    def test_valid_bundle_load_dedup_filter_and_jsonl_conversion(self) -> None:
        rows = [
            {
                "id": "s1",
                "query": "风险参与与信贷资产转让在资本计提上有何区别？",
                "pos": ["第三条 风险参与业务不转移基础债权所有权，转出方仍保留债权。"],
                "neg": ["第八条 信贷资产转让应当实现资产真实出售和风险完全转移。"],
                "origin": "synthetic",
            },
            # Duplicate query + pos with extra negative and higher-priority correction origin.
            {
                "id": "s2",
                "query": "  风险参与与信贷资产转让在资本计提上有何区别？ ",
                "pos": ["第三条 风险参与业务不转移基础债权所有权，转出方仍保留债权。"],
                "neg": [
                    "第八条 信贷资产转让应当实现资产真实出售和风险完全转移。",
                    "第十一条 资产证券化发起机构需保留规定比例风险自留。",
                ],
                "origin": "correction",
            },
            # Degenerate rows to be filtered out.
            {"id": "bad-empty-q", "query": "   ", "pos": ["p"], "neg": ["n"], "origin": "synthetic"},
            {"id": "bad-empty-pos", "query": "q", "pos": ["", "   "], "neg": ["n"], "origin": "synthetic"},
            # Negative duplicates positive -> neg becomes empty -> dropped.
            {"id": "bad-neg-eq-pos", "query": "q2", "pos": ["same text"], "neg": ["same text"], "origin": "synthetic"},
            {
                "id": "s3",
                "query": "1104季报应在季后多少日内报送？",
                "pos": ["银行业金融机构应于季度终了后18日内报送1104非现场监管报表。"],
                "neg": ["年度合并报表应于会计年度终了后4个月内报送。"],
                "origin": "synthetic",
            },
        ]
        bundle = _create_export_bundle(self.root / "export.zip", rows)

        manifest, samples, stats = load_export_bundle(bundle)
        self.assertEqual(manifest.export_id, "exp-20261206-001")
        self.assertEqual(manifest.schema_version, 1)
        self.assertEqual(stats.raw_rows, 6)
        self.assertEqual(stats.dropped_empty_query, 1)
        self.assertEqual(stats.dropped_empty_pos, 1)
        self.assertEqual(stats.dropped_empty_neg, 1)
        self.assertEqual(stats.deduplicated_rows, 1)
        self.assertEqual(stats.kept_rows, 2)
        self.assertEqual(stats.correction_rows, 1)
        self.assertEqual(stats.synthetic_rows, 1)

        # Merged sample retains both unique negatives and correction origin.
        self.assertEqual(samples[0].origin, "correction")
        self.assertEqual(len(samples[0].neg), 2)

        prepared = prepare_flagembedding_dataset(bundle, self.root / "prepared", val_ratio=0.5, seed=7)
        self.assertTrue(prepared.train_path.is_file())
        self.assertIsNotNone(prepared.val_path)
        assert prepared.val_path is not None
        self.assertTrue(prepared.val_path.is_file())
        self.assertEqual(prepared.stats.train_rows, 1)
        self.assertEqual(prepared.stats.val_rows, 1)

        train_lines = prepared.train_path.read_text(encoding="utf-8").splitlines()
        val_lines = prepared.val_path.read_text(encoding="utf-8").splitlines()
        self.assertEqual(len(train_lines), 1)
        self.assertEqual(len(val_lines), 1)
        record = json.loads(train_lines[0])
        self.assertEqual(set(record.keys()), {"query", "pos", "neg"})
        # CJK characters must not be unicode-escaped.
        self.assertIn("风险参与", train_lines[0] + val_lines[0])

    def test_zip_slip_and_symlink_rejection(self) -> None:
        for bad_name in ("../escape.txt", "sub/../../escape.txt", "/etc/passwd", "C:\\Windows\\evil.txt", "a\\b.txt"):
            with self.assertRaises(BundleValidationError):
                validate_zip_member_name(bad_name)

        # Zip containing a path traversal entry must be rejected by both safe_extract_zip and load_export_bundle.
        evil_zip = _create_export_bundle(
            self.root / "evil_traversal.zip",
            [{"id": "1", "query": "q", "pos": ["p"], "neg": ["n"], "origin": "synthetic"}],
            extra_entries={"../pwned.txt": b"boom"},
        )
        with self.assertRaises(BundleValidationError):
            safe_extract_zip(evil_zip, self.root / "extract_out")
        with self.assertRaises(BundleValidationError):
            load_export_bundle(evil_zip)

        # Zip containing a symlink entry must be rejected.
        symlink_zip = self.root / "evil_symlink.zip"
        with zipfile.ZipFile(symlink_zip, "w") as zf:
            info = zipfile.ZipInfo("link.txt")
            info.external_attr = (stat.S_IFLNK | 0o777) << 16
            zf.writestr(info, "/etc/passwd")
        with self.assertRaises(BundleValidationError):
            safe_extract_zip(symlink_zip, self.root / "extract_symlink")
        with self.assertRaises(BundleValidationError):
            load_export_bundle(symlink_zip)

    def test_safe_extract_zip_happy_path(self) -> None:
        bundle = _create_export_bundle(
            self.root / "clean.zip",
            [{"id": "1", "query": "q", "pos": ["p"], "neg": ["n"], "origin": "synthetic"}],
        )
        extracted = safe_extract_zip(bundle, self.root / "extracted")
        extracted_names = sorted(p.name for p in extracted)
        self.assertEqual(extracted_names, ["manifest.json", "samples.jsonl"])

    def test_sha256_mismatch_and_schema_validation(self) -> None:
        tampered = _create_export_bundle(
            self.root / "tampered.zip",
            [{"id": "1", "query": "q", "pos": ["p"], "neg": ["n"], "origin": "synthetic"}],
            sha256_override="0" * 64,
        )
        with self.assertRaisesRegex(BundleValidationError, "SHA-256 mismatch"):
            load_export_bundle(tampered)

        wrong_schema = _create_export_bundle(
            self.root / "bad_schema.zip",
            [{"id": "1", "query": "q", "pos": ["p"], "neg": ["n"], "origin": "synthetic"}],
            schema_version=2,
        )
        with self.assertRaisesRegex(BundleValidationError, "schema_version"):
            load_export_bundle(wrong_schema)

        wrong_count = _create_export_bundle(
            self.root / "bad_count.zip",
            [{"id": "1", "query": "q", "pos": ["p"], "neg": ["n"], "origin": "synthetic"}],
            sample_count=99,
        )
        with self.assertRaisesRegex(BundleValidationError, "sample_count"):
            load_export_bundle(wrong_count)


class PackageWeightsTests(unittest.TestCase):
    def setUp(self) -> None:
        self._tmp = tempfile.TemporaryDirectory(prefix="mivo-pkg-test-")
        self.root = Path(self._tmp.name)

    def tearDown(self) -> None:
        self._tmp.cleanup()

    def test_package_weights_creates_flat_archive_manifest_and_sha256(self) -> None:
        ckpt = _create_mock_checkpoint(self.root / "ckpt")
        out = self.root / "out"

        result = package_weights(
            checkpoint_dir=ckpt,
            output_dir=out,
            version="reranker-v20261206-120000",
            base_model="BAAI/bge-reranker-v2-m3",
            export_id="exp-42",
            train_samples=320,
            metrics={"train_loss": 0.142},
        )

        self.assertEqual(result.archive_path.name, "weights.tar.gz")
        self.assertEqual(result.sha256_path.name, "weights.tar.gz.sha256")
        self.assertEqual(result.sha256, compute_file_sha256(result.archive_path))

        # Verify companion .sha256 file matches standard `<hex>  weights.tar.gz` format.
        sha_line = result.sha256_path.read_text(encoding="utf-8")
        self.assertEqual(sha_line, f"{result.sha256}  weights.tar.gz\n")

        # Verify archive contents are clean flat files without training noise.
        verified = verify_weights_archive(result.archive_path, result.sha256_path)
        self.assertEqual(verified["manifest"]["version"], "reranker-v20261206-120000")
        self.assertEqual(verified["manifest"]["model_role"], "reranker")
        self.assertEqual(verified["manifest"]["export_id"], "exp-42")
        self.assertEqual(verified["manifest"]["train_samples"], 320)
        self.assertEqual(verified["manifest"]["metrics"]["train_loss"], 0.142)

        files = set(verified["files"])
        self.assertIn("manifest.json", files)
        self.assertIn("config.json", files)
        self.assertIn("model.safetensors", files)
        self.assertIn("tokenizer.json", files)
        self.assertNotIn("optimizer.pt", files)
        self.assertNotIn("trainer_state.json", files)
        for name in files:
            self.assertNotIn("/", name)

    def test_package_weights_missing_required_files_rejected(self) -> None:
        no_weights = _create_mock_checkpoint(self.root / "no_weights", weight_file="")
        with self.assertRaisesRegex(PackageValidationError, "missing model weights"):
            package_weights(no_weights, self.root / "out1", version="reranker-v1")

        no_config = _create_mock_checkpoint(self.root / "no_config", include_config=False)
        with self.assertRaisesRegex(PackageValidationError, "config.json"):
            package_weights(no_config, self.root / "out2", version="reranker-v1")

        no_tok = _create_mock_checkpoint(self.root / "no_tok", include_tokenizer=False)
        with self.assertRaisesRegex(PackageValidationError, "tokenizer"):
            package_weights(no_tok, self.root / "out3", version="reranker-v1")

    def test_package_weights_rejects_unsafe_version_tags(self) -> None:
        for bad in ("", "../escape", ".active_version", "v1/v2", "v1\\v2", "bad space", "a" * 65):
            with self.assertRaises(PackageValidationError):
                validate_version_tag(bad)

    def test_verify_weights_archive_rejects_tar_slip_symlink_and_tampered_sha(self) -> None:
        # 1. Tar-slip member name
        slip_tar = self.root / "slip.tar.gz"
        with tarfile.open(slip_tar, "w:gz") as tf:
            ti = tarfile.TarInfo(name="../evil.json")
            data = b"{}"
            ti.size = len(data)
            tf.addfile(ti, io.BytesIO(data))
        with self.assertRaisesRegex(PackageValidationError, "flat filename"):
            verify_weights_archive(slip_tar)

        # 2. Symlink member inside tar
        sym_tar = self.root / "sym.tar.gz"
        with tarfile.open(sym_tar, "w:gz") as tf:
            ti = tarfile.TarInfo(name="config.json")
            ti.type = tarfile.SYMTYPE
            ti.linkname = "/etc/passwd"
            tf.addfile(ti)
        with self.assertRaisesRegex(PackageValidationError, "non-regular tar entry"):
            verify_weights_archive(sym_tar)

        # 3. Tampered checksum file
        ckpt = _create_mock_checkpoint(self.root / "ckpt_ok")
        packaged = package_weights(ckpt, self.root / "out_ok", version="reranker-v20261206-120001")
        bad_sha = self.root / "out_ok" / "bad.sha256"
        bad_sha.write_text(f"{'f' * 64}  weights.tar.gz\n", encoding="utf-8")
        with self.assertRaisesRegex(PackageValidationError, "SHA-256 mismatch"):
            verify_weights_archive(packaged.archive_path, bad_sha)

    def test_checkpoint_symlink_rejected_when_supported(self) -> None:
        ckpt = _create_mock_checkpoint(self.root / "ckpt_sym")
        target = self.root / "outside_secret.txt"
        target.write_text("secret", encoding="utf-8")
        link_path = ckpt / "extra_link.txt"
        try:
            os.symlink(target, link_path)
        except OSError:
            # Unprivileged Windows accounts may lack SeCreateSymbolicLinkPrivilege;
            # simulate via mock.patch on Path.is_symlink so the guard is still verified.
            with mock.patch.object(Path, "is_symlink", autospec=True, side_effect=lambda p: p.name == "config.json"):
                with self.assertRaisesRegex(PackageValidationError, "Symlink rejected"):
                    package_weights(ckpt, self.root / "out_sym", version="reranker-v1")
            return

        with self.assertRaisesRegex(PackageValidationError, "Symlink rejected"):
            package_weights(ckpt, self.root / "out_sym", version="reranker-v1")

    def test_sharded_safetensors_and_missing_shard_rejection(self) -> None:
        ckpt = _create_mock_checkpoint(self.root / "ckpt_sharded", weight_file="")
        index_obj = {
            "metadata": {"total_size": 20},
            "weight_map": {
                "layer.0": "model-00001-of-00002.safetensors",
                "layer.1": "model-00002-of-00002.safetensors",
            },
        }
        (ckpt / "model.safetensors.index.json").write_text(json.dumps(index_obj), encoding="utf-8")
        (ckpt / "model-00001-of-00002.safetensors").write_bytes(b"SHARD1")

        # Missing second shard must fail validation.
        with self.assertRaisesRegex(PackageValidationError, "Missing weight shard"):
            package_weights(ckpt, self.root / "out_sharded_fail", version="reranker-v1")

        # Once second shard is present, packaging and verification succeed.
        (ckpt / "model-00002-of-00002.safetensors").write_bytes(b"SHARD2")
        packaged = package_weights(ckpt, self.root / "out_sharded_ok", version="reranker-v20261206-180000")
        verified = verify_weights_archive(packaged.archive_path, packaged.sha256_path)
        self.assertIn("model.safetensors.index.json", verified["files"])
        self.assertIn("model-00002-of-00002.safetensors", verified["files"])


class TrainRerankerCLITests(unittest.TestCase):
    def setUp(self) -> None:
        self._tmp = tempfile.TemporaryDirectory(prefix="mivo-train-cli-test-")
        self.root = Path(self._tmp.name)

    def tearDown(self) -> None:
        self._tmp.cleanup()

    def test_dry_run_end_to_end_on_cpu_without_torch(self) -> None:
        bundle = _create_export_bundle(
            self.root / "export.zip",
            [
                {
                    "id": "c1",
                    "query": "商业银行资本充足率最低监管要求是多少？",
                    "pos": ["商业银行核心一级资本充足率不得低于5%，一级资本充足率不得低于6%，资本充足率不得低于8%。"],
                    "neg": ["储备资本要求为风险加权资产的2.5%。", "杠杆率不得低于4%。"],
                    "origin": "correction",
                },
                {
                    "id": "c2",
                    "query": "商业银行流动性覆盖率最低标准为多少？",
                    "pos": ["商业银行的流动性覆盖率应当不低于100%。"],
                    "neg": ["商业银行的净稳定资金比例应当不低于100%。"],
                    "origin": "synthetic",
                },
            ],
            export_id="exp-dryrun-99",
        )
        out_dir = self.root / "run_out"

        stdout_buf = io.StringIO()
        with redirect_stdout(stdout_buf):
            rc = train_main(
                [
                    "--bundle",
                    str(bundle),
                    "--output-dir",
                    str(out_dir),
                    "--version",
                    "reranker-v20261206-153000",
                    "--fp16",
                    "--batch-size",
                    "2",
                    "--grad-accum",
                    "4",
                    "--lr",
                    "2e-5",
                    "--epochs",
                    "2",
                    "--train-group-size",
                    "4",
                    "--max-len",
                    "512",
                    "--dry-run",
                ]
            )
        self.assertEqual(rc, 0)

        output = json.loads(stdout_buf.getvalue())
        self.assertEqual(output["mode"], "dry_run")
        self.assertEqual(output["version"], "reranker-v20261206-153000")
        self.assertEqual(output["export_id"], "exp-dryrun-99")
        self.assertTrue(output["packager_check"]["packager_verified"])
        self.assertIn("--fp16", output["command"])
        self.assertEqual(output["command"][:4], ["torchrun", "--standalone", "--nproc_per_node", "1"])
        self.assertIn("FlagEmbedding.finetune.reranker.encoder_only.base", output["command"])
        self.assertIn("--max_len", output["command"])
        self.assertEqual(
            output["command"][output["command"].index("--gradient_checkpointing_kwargs") + 1],
            '{"use_reentrant": false}',
        )
        self.assertEqual(
            output["command"][output["command"].index("--ddp_find_unused_parameters") + 1],
            "False",
        )
        self.assertEqual(output["env_overrides"], DEFAULT_TRAINING_ENV)
        self.assertTrue((out_dir / "dataset" / "train.jsonl").is_file())
        self.assertTrue((out_dir / "train_plan.json").is_file())

    def test_command_builder_single_and_multi_gpu_ddp_flags(self) -> None:
        cfg_single = parse_config(
            [
                "--bundle",
                str(self.root / "b.zip"),
                "--output-dir",
                str(self.root / "o1"),
                "--version",
                "reranker-v20261206-155900",
                "--bf16",
            ]
        )
        cmd_single = build_flagembedding_command(
            cfg_single, self.root / "train.jsonl", self.root / "ckpt", train_samples=100
        )
        self.assertEqual(cmd_single[:4], ["torchrun", "--standalone", "--nproc_per_node", "1"])
        self.assertEqual(
            cmd_single[cmd_single.index("--gradient_checkpointing_kwargs") + 1],
            '{"use_reentrant": false}',
        )
        self.assertEqual(
            cmd_single[cmd_single.index("--ddp_find_unused_parameters") + 1],
            "False",
        )

        cfg = parse_config(
            [
                "--bundle",
                str(self.root / "b.zip"),
                "--output-dir",
                str(self.root / "o"),
                "--version",
                "reranker-v20261206-160000",
                "--bf16",
                "--nproc-per-node",
                "2",
                "--batch-size",
                "4",
                "--grad-accum",
                "2",
            ]
        )
        cmd = build_flagembedding_command(cfg, self.root / "train.jsonl", self.root / "ckpt", train_samples=100)
        self.assertEqual(cmd[:4], ["torchrun", "--standalone", "--nproc_per_node", "2"])
        self.assertIn("--bf16", cmd)
        self.assertEqual(cmd[cmd.index("--dataloader_drop_last") + 1], "True")

        cmd_small = build_flagembedding_command(cfg, self.root / "train.jsonl", self.root / "ckpt", train_samples=3)
        self.assertEqual(cmd_small[cmd_small.index("--dataloader_drop_last") + 1], "False")

    def test_training_env_disables_tf_and_flax_without_overwriting_explicit_values(self) -> None:
        env = build_training_env({"PATH": "/usr/bin", "USE_TF": "1"})
        self.assertEqual(env["PATH"], "/usr/bin")
        self.assertEqual(env["USE_TF"], "1")
        self.assertEqual(env["TRANSFORMERS_NO_TF"], "1")
        self.assertEqual(env["USE_FLAX"], "0")
        self.assertEqual(env["TRANSFORMERS_NO_FLAX"], "1")
        self.assertEqual(env["USE_TORCH"], "1")

    def test_resolve_torchrun_falls_back_to_python_sibling_binary(self) -> None:
        fake_bin = self.root / "venv" / "bin"
        fake_bin.mkdir(parents=True)
        fake_py = fake_bin / "python"
        fake_py.write_text("", encoding="utf-8")
        fake_torchrun = fake_bin / "torchrun"
        fake_torchrun.write_text("", encoding="utf-8")

        with mock.patch("shutil.which", return_value=None):
            self.assertEqual(_resolve_torchrun_executable(str(fake_py)), str(fake_torchrun))

    def test_run_training_passes_compat_env_and_torchrun_command(self) -> None:
        bundle = _create_export_bundle(
            self.root / "export_run.zip",
            [{"id": "1", "query": "q", "pos": ["p"], "neg": ["n"], "origin": "synthetic"}],
        )
        out_dir = self.root / "mock_run_out"
        cfg = parse_config(
            [
                "--bundle",
                str(bundle),
                "--output-dir",
                str(out_dir),
                "--version",
                "reranker-v20261208-090000",
                "--epochs",
                "2",
                "--train-group-size",
                "4",
            ]
        )
        captured: dict[str, object] = {}

        def fake_run(cmd: list[str], *, check: bool, env: dict[str, str]) -> mock.Mock:
            captured["cmd"] = cmd
            captured["check"] = check
            captured["env"] = env
            _create_mock_checkpoint(out_dir / "checkpoint")
            return mock.Mock(returncode=0)

        with (
            mock.patch("importlib.util.find_spec", return_value=object()),
            mock.patch("shutil.which", return_value="/usr/local/bin/torchrun"),
            mock.patch("subprocess.run", side_effect=fake_run),
            mock.patch.dict(os.environ, {}, clear=True),
        ):
            plan = run_training(cfg)

        self.assertTrue(captured["check"])
        self.assertEqual(captured["cmd"][:4], ["torchrun", "--standalone", "--nproc_per_node", "1"])  # type: ignore[index]
        sub_env = captured["env"]
        assert isinstance(sub_env, dict)
        for key, value in DEFAULT_TRAINING_ENV.items():
            self.assertEqual(sub_env.get(key), value)
        self.assertTrue(Path(plan["artifact"]["weights_archive"]).is_file())

    def test_non_dry_run_raises_clear_error_without_gpu_deps(self) -> None:
        bundle = _create_export_bundle(
            self.root / "export2.zip",
            [{"id": "1", "query": "q", "pos": ["p"], "neg": ["n"], "origin": "synthetic"}],
        )
        cfg = parse_config(
            [
                "--bundle",
                str(bundle),
                "--output-dir",
                str(self.root / "no_gpu_out"),
                "--version",
                "reranker-v20261206-161000",
            ]
        )
        with mock.patch("importlib.util.find_spec", return_value=None):
            with self.assertRaisesRegex(RuntimeError, "Missing cloud GPU training dependencies"):
                run_training(cfg)


if __name__ == "__main__":
    unittest.main()
