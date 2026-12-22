"""Comprehensive offline unittest suite for ``mivo-reranker`` (Wave 2.9, ADR-0008).

Runs purely on Python stdlib without ``torch``, ``transformers``, ``FlagEmbedding``,
``fastapi``, or loopback TCP binds (sandbox-safe on Windows and Linux).
"""

from __future__ import annotations

import asyncio
import json
import math
import os
import sys
import tempfile
import threading
import unittest
from pathlib import Path
from typing import Any
from unittest import mock

# Add mivo-reranker directory to sys.path so `model_manager` and `app` import cleanly.
_SERVICE_DIR = Path(__file__).resolve().parents[1]
if str(_SERVICE_DIR) not in sys.path:
    sys.path.insert(0, str(_SERVICE_DIR))

from app import RerankerASGIApp, create_app
from model_manager import (
    ACTIVE_VERSION_FILENAME,
    ARCH_QWEN3_RERANKER,
    ARCH_SEQUENCE_CLASSIFICATION,
    RerankerSlotManager,
    TokenizationError,
    detect_reranker_architecture,
    plan_micro_batches,
    release_vram,
    resolve_cached_hf_snapshot,
    sigmoid,
)


async def _asgi_request(
    asgi_app: Any,
    method: str,
    path: str,
    *,
    headers: dict[str, str] | None = None,
    json_body: Any = None,
    raw_body: bytes | None = None,
) -> tuple[int, Any]:
    """Invoke an ASGI 3.0 HTTP application in-process without opening any TCP socket."""
    if raw_body is not None:
        payload_bytes = raw_body
    elif json_body is not None:
        payload_bytes = json.dumps(json_body, ensure_ascii=False).encode("utf-8")
    else:
        payload_bytes = b""

    req_headers: list[tuple[bytes, bytes]] = []
    if json_body is not None:
        req_headers.append((b"content-type", b"application/json"))
    for k, v in (headers or {}).items():
        req_headers.append((k.lower().encode("latin-1"), v.encode("latin-1")))

    scope = {
        "type": "http",
        "asgi": {"version": "3.0"},
        "http_version": "1.1",
        "method": method.upper(),
        "scheme": "http",
        "path": path,
        "raw_path": path.encode("ascii"),
        "query_string": b"",
        "headers": req_headers,
    }

    body_sent = False

    async def receive() -> dict[str, Any]:
        nonlocal body_sent
        if not body_sent:
            body_sent = True
            return {"type": "http.request", "body": payload_bytes, "more_body": False}
        return {"type": "http.disconnect"}

    status_code = 0
    response_chunks: list[bytes] = []

    async def send(message: dict[str, Any]) -> None:
        nonlocal status_code
        if message["type"] == "http.response.start":
            status_code = int(message["status"])
        elif message["type"] == "http.response.body":
            response_chunks.append(message.get("body", b""))

    await asgi_app(scope, receive, send)
    raw_out = b"".join(response_chunks)
    parsed = json.loads(raw_out.decode("utf-8")) if raw_out else None
    return status_code, parsed


async def _asgi_lifespan(asgi_app: Any, event_type: str) -> dict[str, Any]:
    sent: list[dict[str, Any]] = []
    delivered = False
    hold = asyncio.Event()

    async def receive() -> dict[str, Any]:
        nonlocal delivered
        if not delivered:
            delivered = True
            return {"type": event_type}
        await hold.wait()
        return {"type": "lifespan.shutdown"}

    async def send(message: dict[str, Any]) -> None:
        sent.append(message)

    task = asyncio.create_task(asgi_app({"type": "lifespan"}, receive, send))
    while not sent:
        await asyncio.sleep(0.001)
    if event_type == "lifespan.startup":
        task.cancel()
        try:
            await task
        except asyncio.CancelledError:
            pass
    else:
        await task
    return sent[0]


def _req(
    asgi_app: Any,
    method: str,
    path: str,
    *,
    headers: dict[str, str] | None = None,
    json_body: Any = None,
    raw_body: bytes | None = None,
) -> tuple[int, Any]:
    return asyncio.run(
        _asgi_request(
            asgi_app,
            method,
            path,
            headers=headers,
            json_body=json_body,
            raw_body=raw_body,
        )
    )


class FakeRerankerBackend:
    """Deterministic offline backend whose logit depends on model tag + text content."""

    def __init__(self, source: str, *, max_length: int = 512, bias: float = 0.0) -> None:
        self.source = source
        self.device = "cpu-mock"
        self.max_length = max_length
        self.bias = bias
        self.closed = False
        self.batch_sizes_seen: list[int] = []
        self.truncation_directions_seen: list[str] = []

    def estimate_tokens(self, query: str, text: str) -> int:
        # Deterministic simple token count: 1 token per character for easy micro-batch assertions.
        return len(query) + len(text)

    def score_batch(
        self,
        query: str,
        texts: list[str],
        *,
        truncate: bool = True,
        truncation_direction: str = "Right",
    ) -> list[float]:
        if self.closed:
            raise RuntimeError("backend already closed")
        self.batch_sizes_seen.append(len(texts))
        self.truncation_directions_seen.append(truncation_direction)
        scores: list[float] = []
        for text in texts:
            if not truncate and (len(query) + len(text)) > self.max_length:
                raise TokenizationError(f"input exceeds max_length={self.max_length}")
            # Base score from keyword match + model-specific bias so active vs candidate differ predictably.
            base = 2.0 if "风险参与" in text else (-1.5 if "无关" in text else 0.25)
            scores.append(base + self.bias)
        return scores

    def close(self) -> None:
        self.closed = True


class MivoRerankerTests(unittest.TestCase):
    def setUp(self) -> None:
        self._tmp = tempfile.TemporaryDirectory(prefix="mivo-reranker-test-")
        self.models_dir = Path(self._tmp.name) / "models" / "reranker"
        self.models_dir.mkdir(parents=True, exist_ok=True)
        self.loaded_backends: list[FakeRerankerBackend] = []
        self.vram_cleanups = 0
        self.internal_token = "test-internal-reranker-token-2026"

    def tearDown(self) -> None:
        self._tmp.cleanup()

    def _create_version_dir(self, version: str, bias: float) -> Path:
        vdir = self.models_dir / version
        vdir.mkdir(parents=True, exist_ok=True)
        (vdir / "config.json").write_text(json.dumps({"bias": bias}), encoding="utf-8")
        return vdir

    def _make_loader(self, load_gate: threading.Event | None = None, load_started: threading.Event | None = None):
        def loader(model_source: str, _device: str, _dtype: str, max_length: int) -> FakeRerankerBackend:
            src_path = Path(model_source)
            bias = 0.0
            if src_path.is_dir() and (src_path / "config.json").is_file():
                cfg = json.loads((src_path / "config.json").read_text(encoding="utf-8"))
                bias = float(cfg.get("bias", 0.0))
                if load_started is not None:
                    load_started.set()
                if load_gate is not None:
                    load_gate.wait(timeout=5.0)
            backend = FakeRerankerBackend(model_source, max_length=max_length, bias=bias)
            self.loaded_backends.append(backend)
            return backend

        return loader

    def _make_manager_and_app(
        self,
        *,
        internal_token: str | None = None,
        rerank_api_key: str = "",
        max_batch_tokens: int = 2048,
        max_client_batch_size: int = 32,
        max_length: int = 512,
        load_gate: threading.Event | None = None,
        load_started: threading.Event | None = None,
        startup: bool = True,
    ) -> tuple[RerankerSlotManager, RerankerASGIApp]:
        def cleanup() -> None:
            self.vram_cleanups += 1

        mgr = RerankerSlotManager(
            models_dir=self.models_dir,
            default_model_id="BAAI/bge-reranker-v2-m3",
            max_batch_tokens=max_batch_tokens,
            max_client_batch_size=max_client_batch_size,
            max_length=max_length,
            loader=self._make_loader(load_gate=load_gate, load_started=load_started),
            vram_cleaner=cleanup,
        )
        token = self.internal_token if internal_token is None else internal_token
        asgi_app = create_app(
            mgr,
            internal_token=token,
            rerank_api_key=rerank_api_key,
            prefer_fastapi=False,
        )
        if startup:
            mgr.startup_load()
        return mgr, asgi_app

    def test_health_and_info_lifecycle(self) -> None:
        _mgr, asgi_app = self._make_manager_and_app(startup=False)

        # Before active model is loaded -> 503 on /health and /rerank.
        status, body = _req(asgi_app, "GET", "/health")
        self.assertEqual(status, 503)
        self.assertEqual(body, {"status": "loading", "active_version": None})

        status, _ = _req(asgi_app, "POST", "/rerank", json_body={"query": "q", "texts": ["a"]})
        self.assertEqual(status, 503)

        # ASGI lifespan startup loads default base model.
        startup_evt = asyncio.run(_asgi_lifespan(asgi_app, "lifespan.startup"))
        self.assertEqual(startup_evt["type"], "lifespan.startup.complete")

        status, body = _req(asgi_app, "GET", "/health")
        self.assertEqual(status, 200)
        self.assertEqual(body, {"status": "ok", "active_version": "base"})

        status, info = _req(asgi_app, "GET", "/info")
        self.assertEqual(status, 200)
        self.assertEqual(
            info,
            {
                "model_id": "BAAI/bge-reranker-v2-m3",
                "active_version": "base",
                "candidate_version": None,
                "architecture": "sequence_classification",
                "device": "cpu-mock",
                "max_batch_tokens": 2048,
                "max_client_batch_size": 32,
            },
        )

    def test_tei_rerank_parity_sigmoid_raw_scores_return_text_and_sorting(self) -> None:
        _mgr, asgi_app = self._make_manager_and_app()
        texts = ["无关条款", "普通条文", "风险参与规则"]

        # 1. Default raw_scores=false, return_text=false -> sigmoid scores, descending, no text key.
        status, ranks = _req(
            asgi_app,
            "POST",
            "/rerank",
            json_body={"query": "风险参与", "texts": texts, "raw_scores": False, "truncate": True, "return_text": False},
        )
        self.assertEqual(status, 200)
        self.assertIsInstance(ranks, list)
        self.assertEqual([r["index"] for r in ranks], [2, 1, 0])
        self.assertAlmostEqual(ranks[0]["score"], sigmoid(2.0), places=6)
        self.assertAlmostEqual(ranks[1]["score"], sigmoid(0.25), places=6)
        self.assertAlmostEqual(ranks[2]["score"], sigmoid(-1.5), places=6)
        for r in ranks:
            self.assertNotIn("text", r)
            self.assertTrue(0.0 < r["score"] < 1.0)

        # 2. raw_scores=true, return_text=true -> raw logits and echoed text.
        status, raw_ranks = _req(
            asgi_app,
            "POST",
            "/rerank",
            json_body={"query": "风险参与", "texts": texts, "raw_scores": True, "return_text": True},
        )
        self.assertEqual(status, 200)
        self.assertEqual([r["index"] for r in raw_ranks], [2, 1, 0])
        self.assertAlmostEqual(raw_ranks[0]["score"], 2.0, places=6)
        self.assertAlmostEqual(raw_ranks[2]["score"], -1.5, places=6)
        self.assertEqual(raw_ranks[0]["text"], "风险参与规则")
        self.assertEqual(raw_ranks[2]["text"], "无关条款")

        # 3. Candidate slot requested when no candidate loaded -> 409 Conflict.
        status, err = _req(
            asgi_app,
            "POST",
            "/rerank",
            headers={"X-Model-Slot": "candidate"},
            json_body={"query": "q", "texts": ["a"]},
        )
        self.assertEqual(status, 409)
        self.assertEqual(err["error_type"], "slot_unavailable")

        # 4. Invalid X-Model-Slot -> 400.
        status, _ = _req(
            asgi_app,
            "POST",
            "/rerank",
            headers={"X-Model-Slot": "invalid-slot"},
            json_body={"query": "q", "texts": ["a"]},
        )
        self.assertEqual(status, 400)

    def test_batch_size_cap_micro_batching_and_truncate_false(self) -> None:
        # Tight token cap forces micro-batching across 4 passages of 40 chars each (query=10 -> 50 tokens/pair).
        # With max_batch_tokens=100, padded batch size is at most 2 pairs per forward pass!
        _mgr, asgi_app = self._make_manager_and_app(
            max_batch_tokens=100,
            max_client_batch_size=5,
            max_length=60,
        )

        # Exceeding MAX_CLIENT_BATCH_SIZE -> 422.
        status, err = _req(
            asgi_app,
            "POST",
            "/rerank",
            json_body={"query": "q", "texts": ["a", "b", "c", "d", "e", "f"]},
        )
        self.assertEqual(status, 422)
        self.assertEqual(err["error_type"], "validation")

        # 4 passages within client limit, split into 2 micro-batches of 2 by MAX_BATCH_TOKENS.
        texts = ["a" * 40, "风险参与" + "b" * 36, "无关" + "c" * 38, "d" * 40]
        status, ranks = _req(
            asgi_app,
            "POST",
            "/rerank",
            json_body={"query": "q" * 10, "texts": texts, "raw_scores": True},
        )
        self.assertEqual(status, 200)
        self.assertEqual(len(ranks), 4)
        self.assertEqual(ranks[0]["index"], 1)
        self.assertEqual(ranks[-1]["index"], 2)
        self.assertEqual(self.loaded_backends[0].batch_sizes_seen, [2, 2])

        # truncate=false with oversized passage -> 422 tokenizer error matching TEI.
        status, err = _req(
            asgi_app,
            "POST",
            "/rerank",
            json_body={"query": "q" * 20, "texts": ["x" * 100], "truncate": False},
        )
        self.assertEqual(status, 422)
        self.assertEqual(err["error_type"], "tokenizer")

        # Direct unit check on plan_micro_batches padding budget.
        batches = plan_micro_batches(
            "q",
            ["a" * 500, "b" * 500, "c" * 500, "d" * 500, "e" * 500],
            max_batch_tokens=2048,
            max_length=512,
            token_estimator=lambda _q, _t: 512,
        )
        self.assertEqual(batches, [[0, 1, 2, 3], [4]])

    def test_internal_token_auth_guard_fail_closed(self) -> None:
        self._create_version_dir("reranker-v1", bias=1.0)
        mgmt_calls = [
            ("/models/load", {"version": "reranker-v1", "slot": "candidate"}),
            ("/models/promote", {}),
            ("/models/unload", {"slot": "candidate"}),
            ("/reload", {"version": "reranker-v1"}),
        ]

        # 1. Empty token env -> fail-closed 403 on ALL management endpoints!
        _, disabled_app = self._make_manager_and_app(internal_token="")
        for path, payload in mgmt_calls:
            status, _ = _req(disabled_app, "POST", path, headers={"X-Internal-Token": ""}, json_body=payload)
            self.assertEqual(status, 403, f"expected 403 fail-closed on {path} when token unset")
            status, _ = _req(disabled_app, "POST", path, headers={"X-Internal-Token": "anything"}, json_body=payload)
            self.assertEqual(status, 403, f"expected 403 fail-closed on {path} when token unset")

        # 2. Configured token -> missing header = 401, wrong header = 403.
        _, guarded_app = self._make_manager_and_app(internal_token=self.internal_token)
        for path, payload in mgmt_calls:
            status, _ = _req(guarded_app, "POST", path, json_body=payload)
            self.assertEqual(status, 401, f"expected 401 on {path} without X-Internal-Token")
            status, _ = _req(
                guarded_app,
                "POST",
                path,
                headers={"X-Internal-Token": "wrong-token"},
                json_body=payload,
            )
            self.assertEqual(status, 403, f"expected 403 on {path} with wrong X-Internal-Token")

    def test_optional_rerank_bearer_auth(self) -> None:
        _, app_with_key = self._make_manager_and_app(rerank_api_key="rerank-bearer-secret")
        status, _ = _req(app_with_key, "POST", "/rerank", json_body={"query": "q", "texts": ["a"]})
        self.assertEqual(status, 401)
        status, _ = _req(
            app_with_key,
            "POST",
            "/rerank",
            headers={"Authorization": "Bearer wrong"},
            json_body={"query": "q", "texts": ["a"]},
        )
        self.assertEqual(status, 403)
        status, ranks = _req(
            app_with_key,
            "POST",
            "/rerank",
            headers={"Authorization": "Bearer rerank-bearer-secret"},
            json_body={"query": "q", "texts": ["a"]},
        )
        self.assertEqual(status, 200)
        self.assertEqual(len(ranks), 1)

    def test_path_traversal_and_unsafe_version_rejected(self) -> None:
        _, asgi_app = self._make_manager_and_app()
        auth = {"X-Internal-Token": self.internal_token}

        for bad_version in ("../escape", "..", ".", ".active_version", "a/b", "a\\b", "ver with space", "v" * 65):
            status, _ = _req(
                asgi_app,
                "POST",
                "/models/load",
                headers=auth,
                json_body={"version": bad_version, "slot": "candidate"},
            )
            self.assertEqual(status, 400, f"expected 400 for unsafe version {bad_version!r}")

            status, _ = _req(
                asgi_app,
                "POST",
                "/reload",
                headers=auth,
                json_body={"version": bad_version},
            )
            self.assertEqual(status, 400, f"expected 400 on /reload for unsafe version {bad_version!r}")

        # Missing valid version returns 404.
        status, _ = _req(
            asgi_app,
            "POST",
            "/models/load",
            headers=auth,
            json_body={"version": "reranker-v99999999-000000", "slot": "candidate"},
        )
        self.assertEqual(status, 404)

        # Loading directly into active slot is rejected (must use candidate -> promote or /reload).
        self._create_version_dir("reranker-v2", bias=1.0)
        status, _ = _req(
            asgi_app,
            "POST",
            "/models/load",
            headers=auth,
            json_body={"version": "reranker-v2", "slot": "active"},
        )
        self.assertEqual(status, 400)

        # Symlink directory inside models_dir is rejected.
        with mock.patch.object(Path, "is_symlink", autospec=True, side_effect=lambda p: p.name == "reranker-v2"):
            status, _ = _req(
                asgi_app,
                "POST",
                "/models/load",
                headers=auth,
                json_body={"version": "reranker-v2", "slot": "candidate"},
            )
            self.assertEqual(status, 400)

    def test_zero_downtime_load_score_candidate_promote_and_persistence(self) -> None:
        self._create_version_dir("reranker-v20261206-120000", bias=3.0)
        mgr, asgi_app = self._make_manager_and_app()
        auth = {"X-Internal-Token": self.internal_token}
        base_backend = self.loaded_backends[0]

        # 1. Load candidate while active ('base') remains undisturbed.
        status, loaded = _req(
            asgi_app,
            "POST",
            "/models/load",
            headers=auth,
            json_body={"version": "reranker-v20261206-120000", "slot": "candidate"},
        )
        self.assertEqual(status, 200)
        self.assertEqual(loaded["active_version"], "base")
        self.assertEqual(loaded["candidate_version"], "reranker-v20261206-120000")
        self.assertFalse(base_backend.closed)

        # 2. Score side-by-side: active returns base logit (2.0), candidate returns bias +3.0 (5.0).
        status, active_res = _req(
            asgi_app,
            "POST",
            "/rerank",
            json_body={"query": "q", "texts": ["风险参与"], "raw_scores": True},
        )
        self.assertEqual(status, 200)
        self.assertAlmostEqual(active_res[0]["score"], 2.0, places=6)

        status, cand_res = _req(
            asgi_app,
            "POST",
            "/rerank",
            headers={"X-Model-Slot": "candidate"},
            json_body={"query": "q", "texts": ["风险参与"], "raw_scores": True},
        )
        self.assertEqual(status, 200)
        self.assertAlmostEqual(cand_res[0]["score"], 5.0, places=6)

        # 3. Promote candidate -> active swapped, old active closed + VRAM cleaned, marker persisted!
        cleanups_before = self.vram_cleanups
        status, promoted = _req(asgi_app, "POST", "/models/promote", headers=auth, json_body={})
        self.assertEqual(status, 200)
        self.assertEqual(promoted["active_version"], "reranker-v20261206-120000")
        self.assertEqual(promoted["previous_version"], "base")
        self.assertIsNone(promoted["candidate_version"])
        self.assertTrue(base_backend.closed)
        self.assertGreater(self.vram_cleanups, cleanups_before)

        # Verify active now serves promoted weights and candidate slot returns 409.
        status, active_after = _req(
            asgi_app,
            "POST",
            "/rerank",
            json_body={"query": "q", "texts": ["风险参与"], "raw_scores": True},
        )
        self.assertEqual(status, 200)
        self.assertAlmostEqual(active_after[0]["score"], 5.0, places=6)

        status, _ = _req(
            asgi_app,
            "POST",
            "/rerank",
            headers={"X-Model-Slot": "candidate"},
            json_body={"query": "q", "texts": ["风险参与"]},
        )
        self.assertEqual(status, 409)

        # Verify .active_version persistence across simulated container restart.
        marker = self.models_dir / ACTIVE_VERSION_FILENAME
        self.assertTrue(marker.is_file())
        self.assertEqual(marker.read_text(encoding="utf-8").strip(), "reranker-v20261206-120000")

        restarted_mgr, restarted_app = self._make_manager_and_app(startup=True)
        self.assertEqual(restarted_mgr.info()["active_version"], "reranker-v20261206-120000")
        status, restarted_res = _req(
            restarted_app,
            "POST",
            "/rerank",
            json_body={"query": "q", "texts": ["风险参与"], "raw_scores": True},
        )
        self.assertEqual(status, 200)
        self.assertAlmostEqual(restarted_res[0]["score"], 5.0, places=6)

        # Clean up manager reference cleanly.
        mgr.shutdown()
        restarted_mgr.shutdown()

    def test_concurrent_active_rerank_unblocked_during_slow_candidate_load(self) -> None:
        self._create_version_dir("reranker-slow", bias=1.5)
        gate = threading.Event()
        started = threading.Event()
        _mgr, asgi_app = self._make_manager_and_app(load_gate=gate, load_started=started)
        auth = {"X-Internal-Token": self.internal_token}

        async def run_concurrent() -> tuple[tuple[int, Any], tuple[int, Any], tuple[int, Any]]:
            load_task = asyncio.create_task(
                _asgi_request(
                    asgi_app,
                    "POST",
                    "/models/load",
                    headers=auth,
                    json_body={"version": "reranker-slow", "slot": "candidate"},
                )
            )
            # Wait until background thread is blocked inside loader.
            while not started.is_set():
                await asyncio.sleep(0.005)

            # Active /health and /rerank must succeed with zero blocking while candidate loads!
            health_res = await _asgi_request(asgi_app, "GET", "/health")
            rerank_res = await _asgi_request(
                asgi_app,
                "POST",
                "/rerank",
                json_body={"query": "q", "texts": ["风险参与"], "raw_scores": True},
            )
            gate.set()
            load_res = await load_task
            return health_res, rerank_res, load_res

        health_res, rerank_res, load_res = asyncio.run(run_concurrent())
        self.assertEqual(health_res[0], 200)
        self.assertEqual(health_res[1]["active_version"], "base")
        self.assertEqual(rerank_res[0], 200)
        self.assertAlmostEqual(rerank_res[1][0]["score"], 2.0, places=6)
        self.assertEqual(load_res[0], 200)
        self.assertEqual(load_res[1]["candidate_version"], "reranker-slow")

    def test_unload_and_reload_endpoints(self) -> None:
        self._create_version_dir("reranker-v10", bias=1.0)
        self._create_version_dir("reranker-v20", bias=4.0)
        _mgr, asgi_app = self._make_manager_and_app()
        auth = {"X-Internal-Token": self.internal_token}

        # Rejects unloading active slot with 400.
        status, _ = _req(asgi_app, "POST", "/models/unload", headers=auth, json_body={"slot": "active"})
        self.assertEqual(status, 400)

        # Promote with no candidate loaded -> 409.
        status, _ = _req(asgi_app, "POST", "/models/promote", headers=auth, json_body={})
        self.assertEqual(status, 409)

        # Load candidate then unload it cleanly.
        status, _ = _req(
            asgi_app,
            "POST",
            "/models/load",
            headers=auth,
            json_body={"version": "reranker-v10", "slot": "candidate"},
        )
        self.assertEqual(status, 200)
        cand_backend = self.loaded_backends[-1]
        cleanups_before = self.vram_cleanups

        status, unloaded = _req(asgi_app, "POST", "/models/unload", headers=auth, json_body={"slot": "candidate"})
        self.assertEqual(status, 200)
        self.assertEqual(unloaded["unloaded_version"], "reranker-v10")
        self.assertTrue(cand_backend.closed)
        self.assertGreater(self.vram_cleanups, cleanups_before)

        # /reload atomically loads and promotes reranker-v20.
        status, reloaded = _req(
            asgi_app,
            "POST",
            "/reload",
            headers=auth,
            json_body={"version": "reranker-v20"},
        )
        self.assertEqual(status, 200)
        self.assertEqual(reloaded["status"], "reloaded")
        self.assertEqual(reloaded["active_version"], "reranker-v20")
        self.assertEqual(reloaded["previous_version"], "base")

        status, res = _req(
            asgi_app,
            "POST",
            "/rerank",
            json_body={"query": "q", "texts": ["风险参与"], "raw_scores": True},
        )
        self.assertEqual(status, 200)
        self.assertAlmostEqual(res[0]["score"], 6.0, places=6)

        # Failed /reload on missing version leaves active untouched.
        status, _ = _req(
            asgi_app,
            "POST",
            "/reload",
            headers=auth,
            json_body={"version": "reranker-does-not-exist"},
        )
        self.assertEqual(status, 404)
        status, info = _req(asgi_app, "GET", "/info")
        self.assertEqual(info["active_version"], "reranker-v20")

    def test_startup_falls_back_to_base_when_persisted_version_deleted(self) -> None:
        (self.models_dir / ACTIVE_VERSION_FILENAME).write_text("reranker-deleted-version\n", encoding="utf-8")
        mgr, _ = self._make_manager_and_app(startup=True)
        self.assertEqual(mgr.info()["active_version"], "base")

    def test_sigmoid_numerical_stability_extremes(self) -> None:
        self.assertAlmostEqual(sigmoid(0.0), 0.5, places=12)
        self.assertEqual(sigmoid(1000.0), 1.0)
        self.assertEqual(sigmoid(-1000.0), 0.0)
        self.assertTrue(math.isfinite(sigmoid(-500.0)))
        self.assertTrue(math.isfinite(sigmoid(500.0)))

    def test_candidate_replacement_releases_previous_candidate_and_vram(self) -> None:
        self._create_version_dir("reranker-c1", bias=1.0)
        self._create_version_dir("reranker-c2", bias=2.5)
        _mgr, asgi_app = self._make_manager_and_app()
        auth = {"X-Internal-Token": self.internal_token}

        status, _ = _req(
            asgi_app,
            "POST",
            "/models/load",
            headers=auth,
            json_body={"version": "reranker-c1", "slot": "candidate"},
        )
        self.assertEqual(status, 200)
        first_cand = self.loaded_backends[-1]
        cleanups_before = self.vram_cleanups

        status, body = _req(
            asgi_app,
            "POST",
            "/models/load",
            headers=auth,
            json_body={"version": "reranker-c2", "slot": "candidate"},
        )
        self.assertEqual(status, 200)
        self.assertEqual(body["candidate_version"], "reranker-c2")
        self.assertTrue(first_cand.closed)
        self.assertGreater(self.vram_cleanups, cleanups_before)

    def test_release_vram_invokes_torch_cuda_empty_cache_when_available(self) -> None:
        fake_cuda = mock.MagicMock()
        fake_cuda.is_available.return_value = True
        fake_torch = mock.MagicMock()
        fake_torch.cuda = fake_cuda
        with mock.patch.dict(sys.modules, {"torch": fake_torch}):
            release_vram()
        fake_cuda.empty_cache.assert_called_once()
        fake_cuda.ipc_collect.assert_called_once()

    def test_lifespan_shutdown_unloads_active_and_candidate(self) -> None:
        self._create_version_dir("reranker-sd", bias=1.0)
        _mgr, asgi_app = self._make_manager_and_app()
        auth = {"X-Internal-Token": self.internal_token}
        status, _ = _req(
            asgi_app,
            "POST",
            "/models/load",
            headers=auth,
            json_body={"version": "reranker-sd", "slot": "candidate"},
        )
        self.assertEqual(status, 200)
        shutdown_evt = asyncio.run(_asgi_lifespan(asgi_app, "lifespan.shutdown"))
        self.assertEqual(shutdown_evt["type"], "lifespan.shutdown.complete")
        status, _ = _req(asgi_app, "GET", "/health")
        self.assertEqual(status, 503)
        self.assertTrue(all(b.closed for b in self.loaded_backends))

    def test_resolve_cached_hf_snapshot_supports_tei_and_hub_layouts(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            # 1. Local directory always returns local_files_only=True.
            local_dir = root / "local-ckpt"
            local_dir.mkdir()
            self.assertEqual(
                resolve_cached_hf_snapshot(str(local_dir), env={}),
                (str(local_dir), True),
            )

            # 2. TEI direct root layout ($HF_HOME/models--org--repo/snapshots/<rev>).
            tei_snap = root / "models--BAAI--bge-reranker-v2-m3" / "snapshots" / "rev123"
            tei_snap.mkdir(parents=True)
            (tei_snap / "config.json").write_text('{"model_type":"xlm-roberta"}', encoding="utf-8")
            # Incomplete without weights/tokenizer -> falls back to Hub repo ID.
            self.assertEqual(
                resolve_cached_hf_snapshot("BAAI/bge-reranker-v2-m3", env={"HF_HOME": str(root)}),
                ("BAAI/bge-reranker-v2-m3", False),
            )
            (tei_snap / "model.safetensors").write_bytes(b"stub")
            (tei_snap / "tokenizer.json").write_text("{}", encoding="utf-8")
            self.assertEqual(
                resolve_cached_hf_snapshot("BAAI/bge-reranker-v2-m3", env={"HF_HOME": str(root)}),
                (str(tei_snap), True),
            )

            # 3. Standard $HF_HOME/hub layout takes precedence over direct TEI root.
            hub_snap = root / "hub" / "models--BAAI--bge-reranker-v2-m3" / "snapshots" / "rev456"
            hub_snap.mkdir(parents=True)
            (hub_snap / "config.json").write_text('{"model_type":"xlm-roberta"}', encoding="utf-8")
            (hub_snap / "model.safetensors").write_bytes(b"stub")
            (hub_snap / "tokenizer.json").write_text("{}", encoding="utf-8")
            refs_dir = root / "hub" / "models--BAAI--bge-reranker-v2-m3" / "refs"
            refs_dir.mkdir(parents=True)
            (refs_dir / "main").write_text("rev456\n", encoding="utf-8")
            self.assertEqual(
                resolve_cached_hf_snapshot("BAAI/bge-reranker-v2-m3", env={"HF_HOME": str(root)}),
                (str(hub_snap), True),
            )

    def test_detect_reranker_architecture_and_sequential_qwen3_reload(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            qwen_dir = root / "qwen-v1"
            qwen_dir.mkdir()
            (qwen_dir / "config.json").write_text(
                json.dumps({"architectures": ["Qwen3ForCausalLM"], "model_type": "qwen3"}),
                encoding="utf-8",
            )
            (qwen_dir / "manifest.json").write_text(
                json.dumps({"metrics": {"rerank_instruction": "Custom regulatory instruction"}}),
                encoding="utf-8",
            )
            arch, inst = detect_reranker_architecture(str(qwen_dir))
            self.assertEqual(arch, ARCH_QWEN3_RERANKER)
            self.assertEqual(inst, "Custom regulatory instruction")

            bge_dir = root / "bge-v1"
            bge_dir.mkdir()
            (bge_dir / "config.json").write_text(
                json.dumps({"architectures": ["XLMRobertaForSequenceClassification"], "model_type": "xlm-roberta"}),
                encoding="utf-8",
            )
            arch_bge, _ = detect_reranker_architecture(str(bge_dir))
            self.assertEqual(arch_bge, ARCH_SEQUENCE_CLASSIFICATION)

            self.assertEqual(detect_reranker_architecture("Qwen/Qwen3-Reranker-4B")[0], ARCH_QWEN3_RERANKER)

        # Sequential unload-before-reload ensures two 4B models are never resident simultaneously.
        events: list[str] = []
        v1_dir = self._create_version_dir("reranker-qwen3-v1", bias=1.0)
        v2_dir = self._create_version_dir("reranker-qwen3-v2", bias=2.0)
        for d in (v1_dir, v2_dir):
            (d / "config.json").write_text(
                json.dumps({"architectures": ["Qwen3ForCausalLM"], "model_type": "qwen3"}),
                encoding="utf-8",
            )

        class _TrackingQwenBackend:
            architecture = ARCH_QWEN3_RERANKER

            def __init__(self, source: str) -> None:
                self.source = source
                self.device = "cuda:0"
                events.append(f"load:{Path(source).name}")

            def score_batch(self, query: str, texts: list[str], **_kwargs: Any) -> list[float]:
                return [1.0 for _ in texts]

            def close(self) -> None:
                events.append(f"close:{Path(self.source).name}")

        mgr = RerankerSlotManager(
            models_dir=self.models_dir,
            default_model_id=str(v1_dir),
            default_active_version="reranker-qwen3-v1",
            loader=lambda src, _d, _dt, _ml: _TrackingQwenBackend(src),
            vram_cleaner=lambda: events.append("vram_clean"),
        )
        mgr.startup_load()
        self.assertEqual(mgr.info()["architecture"], ARCH_QWEN3_RERANKER)
        mgr.reload_version("reranker-qwen3-v2")
        self.assertEqual(
            events,
            ["load:reranker-qwen3-v1", "close:reranker-qwen3-v1", "vram_clean", "load:reranker-qwen3-v2"],
        )


if __name__ == "__main__":
    unittest.main()
