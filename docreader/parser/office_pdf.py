"""Concurrency-safe headless LibreOffice Office-to-PDF converter (ADR-0004).

Converts Word (.doc, .docx) and PowerPoint (.ppt, .pptx) documents into PDF
bytes using an isolated per-invocation LibreOffice UserInstallation profile,
SSRF-blocking proxy environment, and POSIX process-group timeout cleanup.
"""

from __future__ import annotations

import io
import logging
import os
import re
import shutil
import tempfile
import time
from pathlib import Path
from typing import Optional

from docreader.config import CONFIG
from docreader.parser.concurrency import parser_worker_limit
from docreader.parser.doc_parser import SandboxExecutor

logger = logging.getLogger(__name__)

OFFICE_PDF_EXTENSIONS = frozenset({"doc", "docx", "ppt", "pptx"})
_PDF_MAGIC = b"%PDF-"
_PAGE_MARKER_RE = re.compile(rb"/Type\s*/Page\b")


def normalize_office_ext(file_type: str | None = None, file_name: str = "") -> str:
    """Resolve and normalize an Office extension without leading dot."""
    ext = (file_type or "").strip().lstrip(".").lower()
    if not ext and file_name:
        ext = os.path.splitext(file_name)[1].lstrip(".").lower()
    return ext


def is_office_pdf_convertible(file_type: str | None = None, file_name: str = "") -> bool:
    """Return True for Word/PowerPoint extensions converted into cached preview PDFs."""
    return normalize_office_ext(file_type, file_name) in OFFICE_PDF_EXTENSIONS


def find_soffice_executable() -> Optional[str]:
    """Locate the LibreOffice `soffice` executable across Linux, macOS, and Windows."""
    found = shutil.which("soffice") or shutil.which("libreoffice")
    if found:
        return found

    possible_paths = [
        "/usr/bin/soffice",
        "/usr/lib/libreoffice/program/soffice",
        "/opt/libreoffice25.2/program/soffice",
        "/Applications/LibreOffice.app/Contents/MacOS/soffice",
        r"C:\Program Files\LibreOffice\program\soffice.exe",
        r"C:\Program Files (x86)\LibreOffice\program\soffice.exe",
    ]
    for path in possible_paths:
        if path and os.path.exists(path):
            return path
    return None


def count_pdf_pages(pdf_bytes: bytes) -> int:
    """Return the 1-based page count of valid PDF bytes, or 0 if indeterminable."""
    if not pdf_bytes or not pdf_bytes.startswith(_PDF_MAGIC):
        return 0
    try:
        from pypdf import PdfReader

        reader = PdfReader(io.BytesIO(pdf_bytes))
        return len(reader.pages)
    except Exception:
        # Lightweight fallback for minimal synthetic PDFs or non-standard xrefs.
        matches = _PAGE_MARKER_RE.findall(pdf_bytes)
        return len(matches)


def convert_office_to_pdf(
    content: bytes,
    *,
    file_type: str | None = None,
    file_name: str = "",
    timeout_seconds: Optional[int] = None,
    max_workers: Optional[int] = None,
    max_attempts: int = 3,
) -> tuple[bytes, int]:
    """Convert Word/PowerPoint bytes into PDF bytes and return `(pdf_bytes, page_count)`.

    Each attempt runs LibreOffice headless inside a fresh temporary working
    directory with an isolated `-env:UserInstallation=file://...` profile URI
    so concurrent conversions never collide on LibreOffice's profile lock.
    """
    ext = normalize_office_ext(file_type, file_name)
    if ext not in OFFICE_PDF_EXTENSIONS:
        raise ValueError(
            f"Unsupported Office format for PDF preview conversion: {ext or '(empty)'}"
        )
    if not content:
        raise ValueError("Cannot convert empty Office document to PDF")

    soffice = find_soffice_executable()
    if not soffice:
        raise RuntimeError(
            "LibreOffice (soffice) is required for Word/PowerPoint PDF preview conversion "
            "but was not found on PATH"
        )

    workers = CONFIG.office_pdf_max_workers if max_workers is None else max_workers
    timeout = CONFIG.office_pdf_timeout_seconds if timeout_seconds is None else timeout_seconds
    attempts = max(1, max_attempts)
    executor = SandboxExecutor(default_timeout=timeout)

    last_error = "LibreOffice PDF conversion produced no output"
    with parser_worker_limit("office_pdf", workers):
        for attempt in range(1, attempts + 1):
            with (
                tempfile.TemporaryDirectory(prefix="mivo_office_work_") as work_dir,
                tempfile.TemporaryDirectory(prefix="mivo_office_profile_") as profile_dir,
            ):
                # Use an ASCII-safe input filename inside the isolated temp dir so CJK
                # filenames never hit locale or filesystem encoding quirks in soffice.
                src_path = os.path.join(work_dir, f"input.{ext}")
                with open(src_path, "wb") as handle:
                    handle.write(content)

                user_installation = Path(profile_dir).resolve().as_uri()
                cmd = [
                    soffice,
                    "--headless",
                    "--nologo",
                    "--nodefault",
                    "--nolockcheck",
                    "--norestore",
                    f"-env:UserInstallation={user_installation}",
                    "--convert-to",
                    "pdf",
                    "--outdir",
                    work_dir,
                    src_path,
                ]
                try:
                    _stdout, stderr, returncode = executor.execute_in_sandbox(cmd)
                except Exception as exc:
                    last_error = str(exc)
                    logger.warning(
                        "LibreOffice PDF convert execution error for %s (attempt %d/%d): %s",
                        file_name or f"input.{ext}",
                        attempt,
                        attempts,
                        last_error,
                    )
                    if attempt < attempts:
                        time.sleep(0.5 * attempt)
                        continue
                    raise RuntimeError(
                        f"LibreOffice PDF conversion failed: {last_error}"
                    ) from exc

                if returncode != 0:
                    stderr_text = (
                        stderr.decode("utf-8", errors="ignore").strip()
                        if isinstance(stderr, (bytes, bytearray))
                        else str(stderr).strip()
                    )
                    last_error = stderr_text or f"soffice exited with status {returncode}"
                    logger.warning(
                        "LibreOffice PDF convert non-zero exit for %s (attempt %d/%d): %s",
                        file_name or f"input.{ext}",
                        attempt,
                        attempts,
                        last_error,
                    )
                    if attempt < attempts:
                        time.sleep(0.5 * attempt)
                        continue
                    raise RuntimeError(f"LibreOffice PDF conversion failed: {last_error}")

                pdf_path = _find_converted_pdf(work_dir)
                if pdf_path is None:
                    last_error = "LibreOffice exited successfully but no PDF file was generated"
                else:
                    pdf_bytes = pdf_path.read_bytes()
                    if pdf_bytes.startswith(_PDF_MAGIC):
                        page_count = count_pdf_pages(pdf_bytes)
                        logger.info(
                            "Converted Office document to preview PDF: file=%s ext=%s bytes=%d pages=%d",
                            file_name or f"input.{ext}",
                            ext,
                            len(pdf_bytes),
                            page_count,
                        )
                        return pdf_bytes, page_count
                    last_error = "LibreOffice output is not a valid PDF document"

                logger.warning(
                    "LibreOffice PDF convert invalid output for %s (attempt %d/%d): %s",
                    file_name or f"input.{ext}",
                    attempt,
                    attempts,
                    last_error,
                )
                if attempt < attempts:
                    time.sleep(0.5 * attempt)

    raise RuntimeError(f"LibreOffice PDF conversion failed: {last_error}")


def _find_converted_pdf(work_dir: str) -> Optional[Path]:
    preferred = Path(work_dir) / "input.pdf"
    if preferred.is_file():
        return preferred
    for entry in sorted(Path(work_dir).iterdir()):
        if entry.is_file() and entry.suffix.lower() == ".pdf":
            return entry
    return None
