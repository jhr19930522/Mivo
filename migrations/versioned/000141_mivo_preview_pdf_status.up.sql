-- Migration: 000141_mivo_preview_pdf_status
-- Adds cached preview PDF storage path and conversion status to knowledges
-- so Word (.doc, .docx) and PowerPoint (.ppt, .pptx) Documents convert
-- asynchronously into cached PDFs for unified PDF.js viewing (ADR-0004, Issue #6).

ALTER TABLE knowledges
    ADD COLUMN IF NOT EXISTS preview_pdf_path TEXT NOT NULL DEFAULT '';

ALTER TABLE knowledges
    ADD COLUMN IF NOT EXISTS preview_status VARCHAR(32) NOT NULL DEFAULT '';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
          FROM pg_constraint
         WHERE conname = 'chk_knowledges_preview_status'
    ) THEN
        ALTER TABLE knowledges
            ADD CONSTRAINT chk_knowledges_preview_status
            CHECK (preview_status IN ('', 'pending', 'ready', 'failed', 'not_applicable'));
    END IF;
END $$;
