"""HTTP/ASGI & FastAPI application for ``mivo-reranker`` (ADR-0008).

Locked HTTP API contract:
- ``POST /rerank`` — 100% TEI-compatible rerank endpoint with optional
  ``X-Model-Slot: active | candidate`` header.
- ``GET /health`` — ``200`` when active model loaded, ``503`` otherwise.
- ``GET /info`` — active/candidate versions, device, batch limits.
- Management endpoints (ALL fail-closed behind ``X-Internal-Token`` compared
  via ``hmac.compare_digest`` against ``MIVO_RERANKER_INTERNAL_TOKEN``):
  * ``POST /models/load``
  * ``POST /models/promote``
  * ``POST /models/unload``
  * ``POST /reload``

When ``fastapi`` is installed (Docker production image), :func:`create_app`
returns a FastAPI application delegating directly to :class:`RerankerHTTPService`.
When ``fastapi`` is absent (offline stdlib unit tests), :func:`create_app`
returns :class:`RerankerASGIApp` backed by the exact same handler logic.
"""

from __future__ import annotations

import asyncio
import hmac
import json
import logging
import os
from contextlib import asynccontextmanager
from dataclasses import dataclass, field
from typing import Any, Mapping

# Module-level optional FastAPI import ensures stringified PEP 563 annotations
# (`request: Request`, `-> JSONResponse`) resolve in `typing.get_type_hints()`
# instead of being treated by FastAPI as required query parameters.
try:
    from fastapi import FastAPI, Request
    from fastapi.responses import JSONResponse
except ImportError:  # pragma: no cover - offline stdlib test environment
    FastAPI = None  # type: ignore[assignment,misc]
    Request = None  # type: ignore[assignment,misc]
    JSONResponse = None  # type: ignore[assignment,misc]

try:
    from model_manager import (
        BatchLimitExceededError,
        InvalidSlotError,
        InvalidVersionError,
        ModelLoader,
        ModelNotFoundError,
        RerankerSlotManager,
        SlotUnavailableError,
        TokenizationError,
    )
except ImportError:
    from .model_manager import (  # type: ignore[no-redef]
        BatchLimitExceededError,
        InvalidSlotError,
        InvalidVersionError,
        ModelLoader,
        ModelNotFoundError,
        RerankerSlotManager,
        SlotUnavailableError,
        TokenizationError,
    )

logger = logging.getLogger("mivo_reranker.app")


@dataclass(frozen=True)
class HTTPResult:
    """Framework-agnostic HTTP JSON response representation."""

    status_code: int
    body: Any
    headers: dict[str, str] = field(default_factory=dict)


def _get_header(headers: Mapping[str, str], name: str) -> str:
    target = name.lower()
    for k, v in headers.items():
        if k.lower() == target:
            return v
    return ""


def _parse_json_body(raw_body: bytes | dict[str, Any] | None, *, allow_empty: bool = False) -> dict[str, Any]:
    if raw_body is None:
        if allow_empty:
            return {}
        raise ValueError("request body is required")
    if isinstance(raw_body, dict):
        return raw_body
    if isinstance(raw_body, (bytes, bytearray)):
        if not raw_body.strip():
            if allow_empty:
                return {}
            raise ValueError("request body is empty")
        try:
            decoded = json.loads(raw_body.decode("utf-8"))
        except (UnicodeDecodeError, json.JSONDecodeError) as exc:
            raise ValueError(f"invalid JSON body: {exc}") from exc
        if not isinstance(decoded, dict):
            raise ValueError("JSON body must be an object")
        return decoded
    raise ValueError("unsupported request body type")


class RerankerHTTPService:
    """Core HTTP endpoint dispatcher shared by FastAPI and pure-ASGI adapters."""

    def __init__(
        self,
        manager: RerankerSlotManager,
        *,
        internal_token: str = "",
        rerank_api_key: str = "",
    ) -> None:
        self.manager = manager
        self.internal_token = internal_token
        self.rerank_api_key = rerank_api_key

    def _check_internal_token(self, headers: Mapping[str, str]) -> HTTPResult | None:
        # Fail-closed: if MIVO_RERANKER_INTERNAL_TOKEN is unset or blank, reject ALL management calls.
        expected = self.internal_token
        if not expected or not expected.strip():
            return HTTPResult(
                status_code=403,
                body={
                    "error": "internal management endpoints are disabled (MIVO_RERANKER_INTERNAL_TOKEN not configured)",
                    "error_type": "forbidden",
                },
            )

        provided = _get_header(headers, "X-Internal-Token")
        if not provided:
            return HTTPResult(
                status_code=401,
                body={
                    "error": "missing X-Internal-Token header",
                    "error_type": "unauthorized",
                },
            )

        if not hmac.compare_digest(provided.encode("utf-8"), expected.encode("utf-8")):
            return HTTPResult(
                status_code=403,
                body={
                    "error": "invalid X-Internal-Token",
                    "error_type": "forbidden",
                },
            )
        return None

    def _check_optional_rerank_bearer(self, headers: Mapping[str, str]) -> HTTPResult | None:
        expected = self.rerank_api_key
        if not expected:
            return None
        auth = _get_header(headers, "Authorization")
        if not auth.startswith("Bearer "):
            return HTTPResult(
                status_code=401,
                body={"error": "missing bearer token", "error_type": "unauthorized"},
            )
        provided = auth[len("Bearer ") :]
        if not hmac.compare_digest(provided.encode("utf-8"), expected.encode("utf-8")):
            return HTTPResult(
                status_code=403,
                body={"error": "invalid bearer token", "error_type": "forbidden"},
            )
        return None

    def get_health(self) -> HTTPResult:
        ready, payload = self.manager.health()
        return HTTPResult(status_code=200 if ready else 503, body=payload)

    def get_info(self) -> HTTPResult:
        return HTTPResult(status_code=200, body=self.manager.info())

    def post_rerank(
        self,
        headers: Mapping[str, str],
        raw_body: bytes | dict[str, Any] | None,
    ) -> HTTPResult:
        auth_err = self._check_optional_rerank_bearer(headers)
        if auth_err is not None:
            return auth_err

        try:
            payload = _parse_json_body(raw_body, allow_empty=False)
        except ValueError as exc:
            return HTTPResult(status_code=400, body={"error": str(exc), "error_type": "validation"})

        query = payload.get("query")
        if not isinstance(query, str):
            return HTTPResult(
                status_code=422,
                body={"error": "'query' must be a string", "error_type": "validation"},
            )

        texts = payload.get("texts")
        if not isinstance(texts, list) or not all(isinstance(t, str) for t in texts):
            return HTTPResult(
                status_code=422,
                body={"error": "'texts' must be a list of strings", "error_type": "validation"},
            )

        raw_scores = payload.get("raw_scores", False)
        truncate = payload.get("truncate", True)
        return_text = payload.get("return_text", False)
        truncation_direction = payload.get("truncation_direction", "Right")

        if not isinstance(raw_scores, bool) or not isinstance(truncate, bool) or not isinstance(return_text, bool):
            return HTTPResult(
                status_code=422,
                body={
                    "error": "'raw_scores', 'truncate', and 'return_text' must be booleans",
                    "error_type": "validation",
                },
            )
        if not isinstance(truncation_direction, str) or truncation_direction.lower() not in ("left", "right"):
            return HTTPResult(
                status_code=422,
                body={
                    "error": "'truncation_direction' must be 'Left' or 'Right'",
                    "error_type": "validation",
                },
            )

        slot_header = _get_header(headers, "X-Model-Slot").strip() or "active"
        try:
            ranks = self.manager.rerank(
                query=query,
                texts=texts,
                slot=slot_header,
                raw_scores=raw_scores,
                truncate=truncate,
                return_text=return_text,
                truncation_direction=truncation_direction,
            )
        except InvalidSlotError as exc:
            return HTTPResult(status_code=400, body={"error": str(exc), "error_type": "validation"})
        except BatchLimitExceededError as exc:
            return HTTPResult(status_code=422, body={"error": str(exc), "error_type": "validation"})
        except TokenizationError as exc:
            return HTTPResult(status_code=422, body={"error": str(exc), "error_type": "tokenizer"})
        except SlotUnavailableError as exc:
            status = 409 if exc.slot == "candidate" else 503
            err_type = "slot_unavailable" if exc.slot == "candidate" else "not_ready"
            return HTTPResult(status_code=status, body={"error": str(exc), "error_type": err_type})

        return HTTPResult(status_code=200, body=ranks)

    def post_models_load(
        self,
        headers: Mapping[str, str],
        raw_body: bytes | dict[str, Any] | None,
    ) -> HTTPResult:
        auth_err = self._check_internal_token(headers)
        if auth_err is not None:
            return auth_err

        try:
            payload = _parse_json_body(raw_body, allow_empty=False)
        except ValueError as exc:
            return HTTPResult(status_code=400, body={"error": str(exc), "error_type": "validation"})

        version = payload.get("version")
        slot = payload.get("slot", "candidate")
        if not isinstance(version, str) or not version.strip():
            return HTTPResult(
                status_code=400,
                body={"error": "'version' must be a non-empty string", "error_type": "validation"},
            )

        try:
            result = self.manager.load_candidate(version, slot=str(slot))
        except (InvalidVersionError, InvalidSlotError) as exc:
            return HTTPResult(status_code=400, body={"error": str(exc), "error_type": "validation"})
        except ModelNotFoundError as exc:
            return HTTPResult(status_code=404, body={"error": str(exc), "error_type": "not_found"})

        return HTTPResult(status_code=200, body=result)

    def post_models_promote(
        self,
        headers: Mapping[str, str],
        raw_body: bytes | dict[str, Any] | None = None,
    ) -> HTTPResult:
        auth_err = self._check_internal_token(headers)
        if auth_err is not None:
            return auth_err

        try:
            _parse_json_body(raw_body, allow_empty=True)
        except ValueError as exc:
            return HTTPResult(status_code=400, body={"error": str(exc), "error_type": "validation"})

        try:
            result = self.manager.promote_candidate()
        except SlotUnavailableError as exc:
            return HTTPResult(status_code=409, body={"error": str(exc), "error_type": "slot_unavailable"})

        return HTTPResult(status_code=200, body=result)

    def post_models_unload(
        self,
        headers: Mapping[str, str],
        raw_body: bytes | dict[str, Any] | None,
    ) -> HTTPResult:
        auth_err = self._check_internal_token(headers)
        if auth_err is not None:
            return auth_err

        try:
            payload = _parse_json_body(raw_body, allow_empty=False)
        except ValueError as exc:
            return HTTPResult(status_code=400, body={"error": str(exc), "error_type": "validation"})

        slot = payload.get("slot")
        if not isinstance(slot, str) or not slot.strip():
            return HTTPResult(
                status_code=400,
                body={"error": "'slot' must be a non-empty string", "error_type": "validation"},
            )

        try:
            result = self.manager.unload_slot(slot)
        except InvalidSlotError as exc:
            return HTTPResult(status_code=400, body={"error": str(exc), "error_type": "validation"})

        return HTTPResult(status_code=200, body=result)

    def post_reload(
        self,
        headers: Mapping[str, str],
        raw_body: bytes | dict[str, Any] | None,
    ) -> HTTPResult:
        auth_err = self._check_internal_token(headers)
        if auth_err is not None:
            return auth_err

        try:
            payload = _parse_json_body(raw_body, allow_empty=False)
        except ValueError as exc:
            return HTTPResult(status_code=400, body={"error": str(exc), "error_type": "validation"})

        version = payload.get("version")
        if not isinstance(version, str) or not version.strip():
            return HTTPResult(
                status_code=400,
                body={"error": "'version' must be a non-empty string", "error_type": "validation"},
            )

        try:
            result = self.manager.reload_version(version)
        except InvalidVersionError as exc:
            return HTTPResult(status_code=400, body={"error": str(exc), "error_type": "validation"})
        except ModelNotFoundError as exc:
            return HTTPResult(status_code=404, body={"error": str(exc), "error_type": "not_found"})

        return HTTPResult(status_code=200, body=result)

    def dispatch(
        self,
        method: str,
        path: str,
        headers: Mapping[str, str] | None = None,
        body: bytes | dict[str, Any] | None = None,
    ) -> HTTPResult:
        """Route a single HTTP request to the matching endpoint handler."""
        verb = method.upper()
        clean_path = path.rstrip("/") or "/"
        hdrs = headers or {}

        if clean_path == "/health":
            if verb != "GET":
                return HTTPResult(status_code=405, body={"error": "method not allowed"})
            return self.get_health()
        if clean_path == "/info":
            if verb != "GET":
                return HTTPResult(status_code=405, body={"error": "method not allowed"})
            return self.get_info()
        if clean_path == "/rerank":
            if verb != "POST":
                return HTTPResult(status_code=405, body={"error": "method not allowed"})
            return self.post_rerank(hdrs, body)
        if clean_path == "/models/load":
            if verb != "POST":
                return HTTPResult(status_code=405, body={"error": "method not allowed"})
            return self.post_models_load(hdrs, body)
        if clean_path == "/models/promote":
            if verb != "POST":
                return HTTPResult(status_code=405, body={"error": "method not allowed"})
            return self.post_models_promote(hdrs, body)
        if clean_path == "/models/unload":
            if verb != "POST":
                return HTTPResult(status_code=405, body={"error": "method not allowed"})
            return self.post_models_unload(hdrs, body)
        if clean_path == "/reload":
            if verb != "POST":
                return HTTPResult(status_code=405, body={"error": "method not allowed"})
            return self.post_reload(hdrs, body)

        return HTTPResult(status_code=404, body={"error": f"unknown route: {clean_path}"})


class RerankerASGIApp:
    """Zero-dependency ASGI 3.0 wrapper around :class:`RerankerHTTPService`."""

    def __init__(self, service: RerankerHTTPService, *, auto_load_on_startup: bool = True) -> None:
        self.service = service
        self.auto_load_on_startup = auto_load_on_startup

    async def __call__(self, scope: dict[str, Any], receive: Any, send: Any) -> None:
        scope_type = scope["type"]
        if scope_type == "lifespan":
            while True:
                event = await receive()
                if event["type"] == "lifespan.startup":
                    try:
                        if self.auto_load_on_startup:
                            await asyncio.to_thread(self.service.manager.startup_load)
                        await send({"type": "lifespan.startup.complete"})
                    except Exception as exc:
                        await send({"type": "lifespan.startup.failed", "message": str(exc)})
                        return
                elif event["type"] == "lifespan.shutdown":
                    await asyncio.to_thread(self.service.manager.shutdown)
                    await send({"type": "lifespan.shutdown.complete"})
                    return
            return

        if scope_type != "http":
            return

        body_chunks: list[bytes] = []
        while True:
            message = await receive()
            if message["type"] == "http.request":
                chunk = message.get("body", b"")
                if chunk:
                    body_chunks.append(chunk)
                if not message.get("more_body", False):
                    break
            elif message["type"] == "http.disconnect":
                return

        raw_headers = scope.get("headers") or []
        headers = {k.decode("latin-1"): v.decode("latin-1") for k, v in raw_headers}
        result = await asyncio.to_thread(
            self.service.dispatch,
            scope.get("method", "GET"),
            scope.get("path", "/"),
            headers,
            b"".join(body_chunks),
        )
        encoded = json.dumps(result.body, ensure_ascii=False).encode("utf-8")
        resp_headers = [
            (b"content-type", b"application/json; charset=utf-8"),
            (b"content-length", str(len(encoded)).encode("ascii")),
        ]
        for hk, hv in result.headers.items():
            resp_headers.append((hk.lower().encode("latin-1"), hv.encode("latin-1")))

        await send(
            {
                "type": "http.response.start",
                "status": result.status_code,
                "headers": resp_headers,
            }
        )
        await send(
            {
                "type": "http.response.body",
                "body": encoded,
                "more_body": False,
            }
        )


def _create_fastapi_app(service: RerankerHTTPService, *, auto_load_on_startup: bool = True) -> Any:
    if FastAPI is None or Request is None or JSONResponse is None:
        raise ImportError("fastapi is required for _create_fastapi_app")

    @asynccontextmanager
    async def lifespan(_app: FastAPI):
        if auto_load_on_startup:
            await asyncio.to_thread(service.manager.startup_load)
        try:
            yield
        finally:
            await asyncio.to_thread(service.manager.shutdown)

    fastapi_app = FastAPI(
        title="Mivo Hot-Reloadable Reranker",
        version="1.0.0",
        lifespan=lifespan,
    )
    fastapi_app.state.service = service

    def _to_json_response(res: HTTPResult) -> JSONResponse:
        return JSONResponse(status_code=res.status_code, content=res.body, headers=res.headers)

    @fastapi_app.get("/health")
    async def health() -> JSONResponse:
        return _to_json_response(await asyncio.to_thread(service.get_health))

    @fastapi_app.get("/info")
    async def info() -> JSONResponse:
        return _to_json_response(await asyncio.to_thread(service.get_info))

    @fastapi_app.post("/rerank")
    async def rerank(request: Request) -> JSONResponse:
        raw_body = await request.body()
        return _to_json_response(await asyncio.to_thread(service.post_rerank, request.headers, raw_body))

    @fastapi_app.post("/models/load")
    async def models_load(request: Request) -> JSONResponse:
        raw_body = await request.body()
        return _to_json_response(await asyncio.to_thread(service.post_models_load, request.headers, raw_body))

    @fastapi_app.post("/models/promote")
    async def models_promote(request: Request) -> JSONResponse:
        raw_body = await request.body()
        return _to_json_response(await asyncio.to_thread(service.post_models_promote, request.headers, raw_body))

    @fastapi_app.post("/models/unload")
    async def models_unload(request: Request) -> JSONResponse:
        raw_body = await request.body()
        return _to_json_response(await asyncio.to_thread(service.post_models_unload, request.headers, raw_body))

    @fastapi_app.post("/reload")
    async def reload_model(request: Request) -> JSONResponse:
        raw_body = await request.body()
        return _to_json_response(await asyncio.to_thread(service.post_reload, request.headers, raw_body))

    return fastapi_app


def _env_int(name: str, default: int) -> int:
    raw = os.environ.get(name, "").strip()
    if not raw:
        return default
    try:
        return int(raw)
    except ValueError:
        logger.warning("Invalid integer env %s=%r; falling back to %d", name, raw, default)
        return default


def create_manager_from_env(loader: ModelLoader | None = None) -> RerankerSlotManager:
    """Build a :class:`RerankerSlotManager` configured from container environment variables."""
    return RerankerSlotManager(
        models_dir=os.environ.get("MIVO_RERANKER_MODELS_DIR", "/models/reranker"),
        default_model_id=os.environ.get("MIVO_RERANKER_MODEL_ID", "BAAI/bge-reranker-v2-m3"),
        default_active_version=os.environ.get("MIVO_RERANKER_BASE_VERSION", "base"),
        device=os.environ.get("MIVO_RERANKER_DEVICE", "auto"),
        dtype=os.environ.get("MIVO_RERANKER_DTYPE", "float16"),
        max_batch_tokens=_env_int("MAX_BATCH_TOKENS", 2048),
        max_client_batch_size=_env_int("MAX_CLIENT_BATCH_SIZE", 32),
        max_length=_env_int("MAX_LENGTH", 512),
        unload_before_reload=os.environ.get("MIVO_RERANKER_UNLOAD_BEFORE_RELOAD", "").strip().lower()
        in ("1", "true", "yes"),
        loader=loader,
    )


def create_app(
    manager: RerankerSlotManager | None = None,
    *,
    internal_token: str | None = None,
    rerank_api_key: str | None = None,
    auto_load_on_startup: bool = True,
    prefer_fastapi: bool = True,
) -> Any:
    """Create the ASGI application (FastAPI when installed, else pure ASGI)."""
    mgr = manager or create_manager_from_env()
    token = (
        os.environ.get("MIVO_RERANKER_INTERNAL_TOKEN", "")
        if internal_token is None
        else internal_token
    )
    api_key = (
        os.environ.get("RERANK_API_KEY", "")
        if rerank_api_key is None
        else rerank_api_key
    )
    service = RerankerHTTPService(mgr, internal_token=token, rerank_api_key=api_key)

    if prefer_fastapi:
        try:
            return _create_fastapi_app(service, auto_load_on_startup=auto_load_on_startup)
        except ImportError:
            pass
    return RerankerASGIApp(service, auto_load_on_startup=auto_load_on_startup)


# Default ASGI entrypoint for `uvicorn app:app --host 0.0.0.0 --port 80 --workers 1`.
# Model loading runs inside ASGI lifespan startup, so importing `app` never touches GPU/disk.
app = create_app()
