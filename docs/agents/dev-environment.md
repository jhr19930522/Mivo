# Mivo Windows Dev & Ops Environment

Non-discoverable invariants for running checks, builds, worktrees, and local Docker diagnostics on Windows.

## 1. Primary Verification Entrypoint

Run native PowerShell `.ps1` scripts, `go`, and `npm` directly on Windows; WSL, Git `bash`, and `make` fail inside the Windows sandbox.

```powershell
.\scripts\check.ps1 [-Scope <scopes>] [-SandboxSafe] [-SkipBuild] [-BaseRef <ref>] [-AllGoFiles]
```

- **Scopes**: `all` (default: `gofmt`, `go`, `swagger`, `lint`, `frontend`, `compose`, `docreader`) and opt-in `service-docker` (runs `./internal/application/service` tests inside `golang:1.26-bookworm` with `libsqlite3-dev`).
- **`-SandboxSafe`**: Excludes Windows-sandbox-blocked loopback/POSIX tests in `frontend` and `go` while running all Mivo test suites and guardrails.
- **`-SkipBuild`**: Skips `npm run build-only` during fast frontend iteration.
- **`-BaseRef <ref>`**: Overrides the git base for `gofmt` changed-file detection and `golangci-lint --new-from-rev` (auto-detects merge-base with `origin/main`, else fork base `4d00efb`).
- **`-AllGoFiles`**: Runs `gofmt` across all Go files under `internal/`, `cmd/`, and `docs/`.

## 2. Windows CGO, Package Exclusions & `docreader`

- **WinLibs MinGW + CGO**: `scripts/check.ps1` auto-discovers `BrechtSanders.WinLibs.*\mingw64\bin\gcc.exe` under WinGet packages and sets `CGO_ENABLED=1`. When running `go test` or `go build` directly outside `check.ps1`, prepend that `mingw64\bin` directory to `PATH` and set `$env:CGO_ENABLED = '1'`.
- **`sqlite-vec` header exclusion**: Windows host runs exclude `./internal/application/repository/retriever/sqlite` and `./internal/application/service` tests because `sqlite-vec-go-bindings` requires Linux `sqlite3.h` headers under WinLibs MinGW. Verify service compilation locally with `go build ./internal/application/service`, and run service unit tests in Linux Docker via `.\scripts\check.ps1 -Scope service-docker`.
- **Python offline suites (`trainer/` & `mivo-reranker/`)**: Run stdlib-only tests on the host without `torch`/`fastapi`:
  ```powershell
  python -m compileall -q trainer mivo-reranker
  python -m unittest discover -s trainer/tests -v
  python -m unittest discover -s mivo-reranker/tests -v
  ```
- **Python 3.10 `docreader` (`uv`)**: Bootstrap `docreader/.venv` with `uv sync --project docreader --locked --no-dev` so `-Scope docreader` executes `unittest` alongside `python -m compileall -q docreader`.

## 3. Worktree Frontend `node_modules`

In a fresh git worktree on Windows, link `frontend\node_modules` via directory junction instead of running `npm ci`:

```powershell
cmd /c mklink /J frontend\node_modules E:\space\Mivo\frontend\node_modules
```

## 4. Local 8-Container Docker Topology & Ops Script

`docker-compose.mivo.yml` runs 8 containers on `mivo-network`: `Mivo-frontend`, `Mivo-app`, `Mivo-docreader`, `Mivo-bge-m3`, `Mivo-bge-reranker`, `Mivo-postgres`, `Mivo-redis`, `Mivo-minio` (local secrets live in `.env.mivo`, copied from `.env.mivo.example`).

Use the read-only ops helper for routine status, health, queue, DB, and log inspection:

```powershell
.\scripts\mivo-ops.ps1 -Action <status|health|queue-stats|doc-stats|logs|all> [-EnvFile .env.mivo] [-ComposeFile docker-compose.mivo.yml] [-Service app] [-Tail 80] [-Json]
```

Direct container invariants when debugging outside `mivo-ops.ps1`:

- **PostgreSQL (`Mivo-postgres`)**: Connect with `psql -U mivo -d mivo`. Check `knowledges` coverage against `chunks` and `embeddings` using `EXISTS (SELECT 1 FROM ...)` subqueries instead of multi-table `LEFT JOIN` to avoid row multiplication and ParadeDB scan stalls. `model_catalog_configs` is a singleton row (`id=1`) holding JSONB `overlay` and `history` (updated independently of code). Current schema version is `000147` (`000147` adds `models.is_shared`, shares existing System Admin models across workspaces, and demotes legacy `opencode-*` rows from `is_builtin` to `is_shared` so System Admins can delete them).
- **Redis (`Mivo-redis`)**: Pass the `REDIS_PASSWORD` from `.env.mivo` via `docker exec -e REDISCLI_AUTH=...` (keeping credentials out of process args). Inspect Asynq queues via `SMEMBERS asynq:queues` plus per-queue `LLEN`/`ZCARD` (`pending`, `active`, `retry`, `scheduled`, `archived`) rather than `KEYS *`. Pause/resume flags live at `asynq:{<queue>}:paused` (`DEL` resumes paused queues such as `summary` or `multimodal`).
- **Fast & cache-safe local Docker rebuilds (`app`, `docreader`, `frontend`)**:
  - Build `mivo/app:local` with `docker build -f docker/Dockerfile.app --build-arg WITH_ANYDOC=0 -t mivo/app:local .` (passing `APK_MIRROR_ARG` consistently; `docker compose build app` passes an explicit empty `APK_MIRROR_ARG=""` which busts the `browserskill`/`builder` layer cache if the earlier build left `APK_MIRROR_ARG` unset). When `APK_MIRROR_ARG` is unset, `docker/Dockerfile.app` switches `debian.sources` to `https://deb.debian.org` (installing `ca-certificates` first in slim stages so HTTPS apt succeeds).
  - Build `mivo/docreader:local` and `mivo/frontend:local` via `docker compose --env-file .env.mivo -f docker-compose.mivo.yml build docreader frontend`, and restart only changed services (`docker compose --env-file .env.mivo -f docker-compose.mivo.yml up -d --no-build --no-deps --wait app docreader frontend`). Keep `APT_MIRROR`, `PIP_INDEX_URL`, `NPM_REGISTRY`, `PLAYWRIGHT_DOWNLOAD_HOST`, and `PLAYWRIGHT_WEBKIT_DOWNLOAD_HOST` consistent in `.env.mivo` across rebuilds so `docker/Dockerfile.docreader` does not invalidate its ~2 GB `apt` / `libreoffice` / Playwright runner layers.
  - Avoid pruning BuildKit cache mounts (`docker builder prune`) unless disk space is critical: `Dockerfile.app` and `Dockerfile.docreader` store `/go/pkg/mod`, `/root/.cache/go-build`, `/root/.cache/pip`, and `/root/.cache/uv` in persistent BuildKit cache mounts rather than inside image layers.
- **Hot-reloadable `Mivo-bge-reranker` (`mivo/reranker:local`)**: Runs CUDA 12.8 / `sm_120` FP16 as non-root `USER mivo` (`~2,573 / 8,151 MiB` total GPU VRAM alongside `Mivo-bge-m3`). Requires `MIVO_RERANKER_INTERNAL_TOKEN` in `.env.mivo` (empty disables management routes fail-closed) and shared `./models/reranker:/models/reranker` mount (tar extraction applies `chmod 0755`). `resolve_cached_hf_snapshot` loads pre-cached weights read-only from both `$HF_HOME/hub/models--*` and TEI's `$HF_HOME/models--*` layout. Keep `FastAPI`/`Request`/`JSONResponse` imported at module scope in `mivo-reranker/app.py` so PEP 563 string annotations resolve instead of turning `request` into a query parameter (`422`).
- **Frontend Nginx model uploads**: `location ~ ^/api/v1/training/models/?$` sets `client_max_body_size ${MAX_MODEL_ARCHIVE_SIZE}` (default `4096M`) and `proxy_request_buffering off;` (timeouts inherit `3600s` from `nginx-api-proxy.conf`). Keep `frontend/docker-entrypoint.sh` pure LF.
- **Ignored local corpora & weights**: `/testdata/regulation/` and `/models/` are excluded in both `.gitignore` and `.dockerignore` (avoids bloated build contexts and `>255`-byte UTF-8 CJK filename failures in overlayfs).

## 5. Windows PowerShell 5.1 Execution Rules

- **Propagate native exit codes**: Check `if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }` after every native command (`go`, `git`, `npm`, `docker`, `python`).
- **Native HTTP probes**: Call `curl.exe -fsS --max-time 5` directly instead of PowerShell's `curl` alias (`Invoke-WebRequest`).
- **LF-normalized stdin pipes**: Pipe single-quoted here-strings normalized with `-replace "\r\n", "\n"` into `docker exec -i ... sh` or `node -` so CRLF stays out of POSIX shells and JS stdin.
- **UTF-8 / CJK search & reads**: Use `git grep -n` for repository searches and `Get-Content -Encoding UTF8` when reading CJK/UTF-8 files.
- **Clean pipelines & Docker stderr**: Keep each PowerShell pipeline to a single object schema, and run `docker build` without `2>&1` so BuildKit stderr progress does not trigger terminating `NativeCommandError`s under `$ErrorActionPreference = 'Stop'`.

## 6. Fork Pre-Push Checks

- Verify `git rev-parse --is-shallow-repository` returns `false` before pushing to `origin` (`jhr19930522/Mivo`).
- Because `.github/workflows/` exists in this repo, pushes touching workflow files require SSH auth or a GitHub OAuth/PAT token with the `workflow` scope.
