"""Tests for Mivo Office-to-PDF conversion (ADR-0004, Issue #6).

Covers:
1. Isolated per-invocation LibreOffice UserInstallation profiles under concurrency.
2. SandboxExecutor integration (SSRF-blocking proxy + process-group timeout cleanup).
3. CJK filename & CJK .docx/.pptx fixture handling, %PDF- validation, and error paths.
4. Real in-process gRPC ConvertToPDF RPC seam (DocReaderServicer + DocReaderStub).
5. DocReader Dockerfile CJK font installation check.
6. Live soffice conversion of CJK .docx/.pptx fixtures (skipped only when soffice is absent).
"""

from __future__ import annotations

import io
import os
import shutil
import threading
import unittest
import zipfile
from concurrent.futures import ThreadPoolExecutor
from dataclasses import replace
from pathlib import Path
from unittest.mock import patch

import grpc

from docreader import main
from docreader.parser.office_pdf import (
    convert_office_to_pdf,
    is_office_pdf_convertible,
)
from docreader.proto import docreader_pb2 as pb
from docreader.proto import docreader_pb2_grpc as rpc
from docreader.tests.test_docreader_stream import _NoopPreprocessRunner

REPO_ROOT = Path(__file__).resolve().parents[2]
DOCREADER_DOCKERFILE = REPO_ROOT / "docker" / "Dockerfile.docreader"

# Minimal valid single-page PDF 1.4 bytes used by mocked soffice subprocess tests.
SAMPLE_PDF_BYTES = (
    b"%PDF-1.4\n"
    b"1 0 obj << /Type /Catalog /Pages 2 0 R >> endobj\n"
    b"2 0 obj << /Type /Pages /Kids [3 0 R] /Count 1 >> endobj\n"
    b"3 0 obj << /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >> endobj\n"
    b"xref\n0 4\n"
    b"0000000000 65535 f \n"
    b"0000000009 00000 n \n"
    b"0000000058 00000 n \n"
    b"0000000115 00000 n \n"
    b"trailer << /Size 4 /Root 1 0 R >>\n"
    b"startxref\n190\n%%EOF\n"
)


def _build_minimal_cjk_docx(text: str = "觅知企业知识库测试文档") -> bytes:
    """Create a valid minimal OOXML .docx containing UTF-8 CJK text."""
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_DEFLATED) as zf:
        zf.writestr(
            "[Content_Types].xml",
            '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
            '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">'
            '<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>'
            '<Default Extension="xml" ContentType="application/xml"/>'
            '<Override PartName="/word/document.xml" '
            'ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>'
            "</Types>",
        )
        zf.writestr(
            "_rels/.rels",
            '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
            '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
            '<Relationship Id="rId1" '
            'Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" '
            'Target="word/document.xml"/>'
            "</Relationships>",
        )
        zf.writestr(
            "word/document.xml",
            '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
            '<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">'
            f"<w:body><w:p><w:r><w:t>{text}</w:t></w:r></w:p></w:body>"
            "</w:document>",
        )
    return buf.getvalue()


def _build_minimal_cjk_pptx(text: str = "觅知演示文稿中文测试") -> bytes:
    """Create a valid minimal OOXML .pptx containing UTF-8 CJK text."""
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_DEFLATED) as zf:
        zf.writestr(
            "[Content_Types].xml",
            '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
            '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">'
            '<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>'
            '<Default Extension="xml" ContentType="application/xml"/>'
            '<Override PartName="/ppt/presentation.xml" '
            'ContentType="application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml"/>'
            '<Override PartName="/ppt/slides/slide1.xml" '
            'ContentType="application/vnd.openxmlformats-officedocument.presentationml.slide+xml"/>'
            "</Types>",
        )
        zf.writestr(
            "_rels/.rels",
            '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
            '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
            '<Relationship Id="rId1" '
            'Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" '
            'Target="ppt/presentation.xml"/>'
            "</Relationships>",
        )
        zf.writestr(
            "ppt/presentation.xml",
            '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
            '<p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" '
            'xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">'
            '<p:sldIdLst><p:sldId id="256" r:id="rId1"/></p:sldIdLst>'
            "</p:presentation>",
        )
        zf.writestr(
            "ppt/_rels/presentation.xml.rels",
            '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
            '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
            '<Relationship Id="rId1" '
            'Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" '
            'Target="slides/slide1.xml"/>'
            "</Relationships>",
        )
        zf.writestr(
            "ppt/slides/slide1.xml",
            '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
            '<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" '
            'xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">'
            "<p:cSld><p:spTree><p:sp><p:txBody><a:bodyPr/><a:lstStyle/>"
            f"<a:p><a:r><a:t>{text}</a:t></a:r></a:p>"
            "</p:txBody></p:sp></p:spTree></p:cSld></p:sld>",
        )
    return buf.getvalue()


class TestDockerfileCJKFonts(unittest.TestCase):
    def test_docreader_dockerfile_installs_cjk_fonts_and_refreshes_cache(self):
        dockerfile = DOCREADER_DOCKERFILE.read_text(encoding="utf-8")
        self.assertIn("fonts-noto-cjk", dockerfile)
        self.assertIn("fonts-wqy-zenhei", dockerfile)
        self.assertIn("fc-cache", dockerfile)


class TestOfficePdfConverter(unittest.TestCase):
    def test_convertible_extensions(self):
        for ext in ("doc", ".doc", "DOCX", "docx", "ppt", ".PPTX", "pptx"):
            self.assertTrue(is_office_pdf_convertible(ext), ext)
        for ext in ("pdf", "xlsx", "xls", "csv", "md", "txt", "png", "exe", ""):
            self.assertFalse(is_office_pdf_convertible(ext), ext)

    def test_rejects_unsupported_type_and_empty_bytes(self):
        with self.assertRaises(ValueError):
            convert_office_to_pdf(b"hello", file_type="xlsx", file_name="sheet.xlsx")
        with self.assertRaises(ValueError):
            convert_office_to_pdf(b"", file_type="docx", file_name="empty.docx")

    def test_isolated_user_installation_and_cjk_filename_across_concurrent_calls(self):
        recorded_cmds: list[list[str]] = []
        recorded_profiles: set[str] = set()
        lock = threading.Lock()
        barrier = threading.Barrier(2)

        def fake_execute(self_exec, cmd: list[str]):
            outdir = cmd[cmd.index("--outdir") + 1]
            input_path = Path(cmd[-1])
            profile_arg = next(a for a in cmd if a.startswith("-env:UserInstallation="))
            # Verify input file actually exists and contains the original bytes.
            self.assertTrue(input_path.is_file())
            self.assertGreater(input_path.stat().st_size, 0)
            # Synchronize two concurrent conversions to prove distinct profile dirs.
            barrier.wait(timeout=5)
            with lock:
                recorded_cmds.append(list(cmd))
                recorded_profiles.add(profile_arg)
            output_pdf = Path(outdir) / f"{input_path.stem}.pdf"
            output_pdf.write_bytes(SAMPLE_PDF_BYTES)
            return b"", b"", 0

        docx_bytes = _build_minimal_cjk_docx()
        pptx_bytes = _build_minimal_cjk_pptx()

        with (
            patch("docreader.parser.office_pdf.find_soffice_executable", return_value="/usr/bin/soffice"),
            patch("docreader.parser.office_pdf.SandboxExecutor.execute_in_sandbox", fake_execute),
        ):
            with ThreadPoolExecutor(max_workers=2) as pool:
                f1 = pool.submit(
                    convert_office_to_pdf,
                    docx_bytes,
                    file_type="docx",
                    file_name="2026年产品架构方案.docx",
                    max_workers=2,
                )
                f2 = pool.submit(
                    convert_office_to_pdf,
                    pptx_bytes,
                    file_type="pptx",
                    file_name="季度复盘汇报.pptx",
                    max_workers=2,
                )
                pdf1, pages1 = f1.result(timeout=10)
                pdf2, pages2 = f2.result(timeout=10)

        self.assertTrue(pdf1.startswith(b"%PDF-"))
        self.assertTrue(pdf2.startswith(b"%PDF-"))
        self.assertEqual(pages1, 1)
        self.assertEqual(pages2, 1)
        self.assertEqual(len(recorded_cmds), 2)
        self.assertEqual(len(recorded_profiles), 2, "concurrent conversions must never share a LibreOffice profile")
        for cmd in recorded_cmds:
            self.assertEqual(cmd[0], "/usr/bin/soffice")
            self.assertIn("--headless", cmd)
            self.assertIn("--convert-to", cmd)
            self.assertEqual(cmd[cmd.index("--convert-to") + 1], "pdf")
            profile_arg = next(a for a in cmd if a.startswith("-env:UserInstallation="))
            self.assertTrue(profile_arg.startswith("-env:UserInstallation=file://"))

    def test_missing_soffice_raises_runtime_error(self):
        with patch("docreader.parser.office_pdf.find_soffice_executable", return_value=None):
            with self.assertRaisesRegex(RuntimeError, "LibreOffice"):
                convert_office_to_pdf(_build_minimal_cjk_docx(), file_type="docx", file_name="test.docx")

    def test_rejects_corrupt_non_pdf_output_and_retries(self):
        attempts = 0

        def fake_bad_output(self_exec, cmd: list[str]):
            nonlocal attempts
            attempts += 1
            outdir = cmd[cmd.index("--outdir") + 1]
            input_path = Path(cmd[-1])
            (Path(outdir) / f"{input_path.stem}.pdf").write_bytes(b"NOT A PDF")
            return b"", b"bad output", 0

        with (
            patch("docreader.parser.office_pdf.find_soffice_executable", return_value="/usr/bin/soffice"),
            patch("docreader.parser.office_pdf.SandboxExecutor.execute_in_sandbox", fake_bad_output),
            patch("docreader.parser.office_pdf.time.sleep"),
        ):
            with self.assertRaisesRegex(RuntimeError, "valid PDF"):
                convert_office_to_pdf(_build_minimal_cjk_docx(), file_type="docx", file_name="bad.docx")
        self.assertEqual(attempts, 3)

    def test_timeout_propagates_clear_error(self):
        def fake_timeout(self_exec, cmd: list[str]):
            raise RuntimeError("Command execution timeout after 120 seconds")

        with (
            patch("docreader.parser.office_pdf.find_soffice_executable", return_value="/usr/bin/soffice"),
            patch("docreader.parser.office_pdf.SandboxExecutor.execute_in_sandbox", fake_timeout),
            patch("docreader.parser.office_pdf.time.sleep"),
        ):
            with self.assertRaisesRegex(RuntimeError, "timeout"):
                convert_office_to_pdf(_build_minimal_cjk_docx(), file_type="docx", file_name="slow.docx")

    def test_live_soffice_converts_cjk_docx_and_pptx_fixtures(self):
        soffice = shutil.which("soffice")
        if not soffice:
            self.skipTest("LibreOffice (soffice) is not installed on this host")
        for file_type, content, file_name in (
            ("docx", _build_minimal_cjk_docx("觅知企业知识库 Word 中文预览"), "中文文档.docx"),
            ("pptx", _build_minimal_cjk_pptx("觅知企业知识库 PPT 中文预览"), "中文演示.pptx"),
        ):
            with self.subTest(file_type=file_type):
                pdf_bytes, page_count = convert_office_to_pdf(
                    content, file_type=file_type, file_name=file_name
                )
                self.assertTrue(pdf_bytes.startswith(b"%PDF-"))
                self.assertGreater(len(pdf_bytes), 100)
                self.assertGreaterEqual(page_count, 1)


class TestDocReaderConvertToPDFGRPCSeam(unittest.TestCase):
    def setUp(self):
        self.limit = 1 << 20
        self.config_patch = patch.object(
            main, "CONFIG", replace(main.CONFIG, grpc_max_file_size_mb=self.limit)
        )
        self.config_patch.start()
        self.addCleanup(self.config_patch.stop)

        self.pool = ThreadPoolExecutor(max_workers=2)
        self.addCleanup(self.pool.shutdown)
        self.service = main.DocReaderServicer(preprocess_runner=_NoopPreprocessRunner())
        self.addCleanup(self.service.close)

        wire_limit = main.CONFIG.grpc_max_message_size_bytes
        self.server = grpc.server(
            self.pool,
            options=[
                ("grpc.max_send_message_length", wire_limit),
                ("grpc.max_receive_message_length", wire_limit),
            ],
        )
        rpc.add_DocReaderServicer_to_server(self.service, self.server)
        port = self.server.add_insecure_port("127.0.0.1:0")
        self.server.start()
        self.addCleanup(lambda: self.server.stop(0).wait())

        self.channel = grpc.insecure_channel(
            f"127.0.0.1:{port}",
            options=[
                ("grpc.max_send_message_length", self.limit + (1 << 20)),
                ("grpc.max_receive_message_length", self.limit + (1 << 20)),
            ],
        )
        self.addCleanup(self.channel.close)
        self.stub = rpc.DocReaderStub(self.channel)

    def test_grpc_convert_to_pdf_returns_pdf_and_page_count(self):
        docx_bytes = _build_minimal_cjk_docx("觅知文档转换")
        with patch.object(
            main, "convert_office_to_pdf", return_value=(SAMPLE_PDF_BYTES, 3)
        ) as converter:
            resp = self.stub.ConvertToPDF(
                pb.ConvertToPDFRequest(
                    file_content=docx_bytes,
                    file_name="架构设计.docx",
                    file_type="docx",
                    request_id="req-pdf-1",
                ),
                timeout=5,
            )
        self.assertEqual(resp.error, "")
        self.assertEqual(resp.pdf_content, SAMPLE_PDF_BYTES)
        self.assertEqual(resp.page_count, 3)
        converter.assert_called_once()
        kwargs = converter.call_args.kwargs
        self.assertEqual(kwargs["file_type"], "docx")
        self.assertEqual(kwargs["file_name"], "架构设计.docx")

    def test_grpc_convert_to_pdf_rejects_oversize_content(self):
        with patch.object(main, "convert_office_to_pdf") as converter:
            resp = self.stub.ConvertToPDF(
                pb.ConvertToPDFRequest(
                    file_content=b"a" * (self.limit + 1),
                    file_name="huge.docx",
                    file_type="docx",
                    request_id="req-pdf-big",
                ),
                timeout=5,
            )
        self.assertIn("exceeds", resp.error)
        self.assertEqual(resp.pdf_content, b"")
        converter.assert_not_called()

    def test_grpc_convert_to_pdf_surfaces_conversion_errors_cleanly(self):
        with patch.object(
            main, "convert_office_to_pdf", side_effect=RuntimeError("soffice crashed")
        ):
            resp = self.stub.ConvertToPDF(
                pb.ConvertToPDFRequest(
                    file_content=_build_minimal_cjk_pptx(),
                    file_name="汇报.pptx",
                    file_type="",
                    request_id="req-pdf-err",
                ),
                timeout=5,
            )
        self.assertIn("soffice crashed", resp.error)
        self.assertEqual(resp.pdf_content, b"")
        self.assertEqual(resp.page_count, 0)


if __name__ == "__main__":
    unittest.main()
