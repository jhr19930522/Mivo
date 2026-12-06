# Mivo Hot-Reloadable TEI-Compatible Reranker Service (ADR-0006 & ADR-0008)
# Targets local RTX 5060 8GB (Blackwell sm_120, CUDA 12.8 / PyTorch cu128).

FROM nvidia/cuda:12.8.0-runtime-ubuntu24.04

ARG APT_MIRROR=""
ARG PIP_INDEX_URL=""
ARG TORCH_INDEX_URL="https://download.pytorch.org/whl/cu128"

ENV DEBIAN_FRONTEND=noninteractive \
    PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    VIRTUAL_ENV=/opt/venv \
    PATH="/opt/venv/bin:${PATH}" \
    HF_HOME=/data \
    MIVO_RERANKER_MODELS_DIR=/models/reranker \
    MIVO_RERANKER_MODEL_ID=BAAI/bge-reranker-v2-m3 \
    MIVO_RERANKER_DTYPE=float16 \
    MAX_BATCH_TOKENS=2048 \
    MAX_CLIENT_BATCH_SIZE=32 \
    MAX_LENGTH=512 \
    PORT=80

RUN if [ -n "$APT_MIRROR" ]; then \
        sed -i "s@http://archive.ubuntu.com@${APT_MIRROR}@g; s@http://security.ubuntu.com@${APT_MIRROR}@g" /etc/apt/sources.list.d/ubuntu.sources 2>/dev/null || true; \
    fi && \
    apt-get update && \
    apt-get install -y --no-install-recommends \
        python3 \
        python3-venv \
        python3-pip \
        curl \
        ca-certificates \
        libcap2-bin && \
    rm -rf /var/lib/apt/lists/*

RUN python3 -m venv "${VIRTUAL_ENV}" && \
    pip install --no-cache-dir --upgrade pip

WORKDIR /app

# Install PyTorch CUDA 12.8 (Blackwell sm_120) wheels first, then service dependencies.
COPY requirements.txt /app/requirements.txt
RUN pip install --no-cache-dir --index-url "${TORCH_INDEX_URL}" "torch>=2.7.0,<2.9.0" && \
    if [ -n "${PIP_INDEX_URL}" ]; then \
        pip install --no-cache-dir --index-url "${PIP_INDEX_URL}" -r /app/requirements.txt; \
    else \
        pip install --no-cache-dir -r /app/requirements.txt; \
    fi

# Allow non-root Python process to bind privileged port 80 across container runtimes.
RUN setcap 'cap_net_bind_service=+ep' "$(readlink -f /opt/venv/bin/python)"

COPY __init__.py model_manager.py app.py /app/

RUN groupadd --system mivo && \
    useradd --system --gid mivo --create-home --home-dir /home/mivo mivo && \
    mkdir -p /models/reranker /data && \
    chown -R mivo:mivo /app /models/reranker /data

USER mivo

EXPOSE 80

HEALTHCHECK --interval=30s --timeout=10s --start-period=120s --retries=5 \
    CMD curl -fsS http://localhost:80/health || exit 1

# Single worker guarantees only one active (+ optional temporary candidate) model occupies 8GB VRAM.
CMD ["uvicorn", "app:app", "--host", "0.0.0.0", "--port", "80", "--workers", "1"]
