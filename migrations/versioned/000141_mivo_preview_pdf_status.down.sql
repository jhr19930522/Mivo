-- Rollback migration: 000141_mivo_preview_pdf_status

ALTER TABLE knowledges
    DROP CONSTRAINT IF EXISTS chk_knowledges_preview_status;

ALTER TABLE knowledges
    DROP COLUMN IF EXISTS preview_status;

ALTER TABLE knowledges
    DROP COLUMN IF EXISTS preview_pdf_path;
