-- Migration: 000140_mivo_index_schedule_mode
-- Adds per-Space indexing schedule configuration on knowledge_bases (ADR-0006, Issue #5):
--   - index_schedule_mode: 'realtime' (immediate async dispatch, default) or 'cron'
--     (Document stays in pending_index until the Space's configured Cron batch window).
--   - index_cron_expr: Cron expression evaluated when index_schedule_mode = 'cron'.

ALTER TABLE knowledge_bases
    ADD COLUMN IF NOT EXISTS index_schedule_mode VARCHAR(16) NOT NULL DEFAULT 'realtime';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
          FROM pg_constraint
         WHERE conname = 'chk_knowledge_bases_index_schedule_mode'
    ) THEN
        ALTER TABLE knowledge_bases
            ADD CONSTRAINT chk_knowledge_bases_index_schedule_mode
            CHECK (index_schedule_mode IN ('realtime', 'cron'));
    END IF;
END $$;

ALTER TABLE knowledge_bases
    ADD COLUMN IF NOT EXISTS index_cron_expr VARCHAR(64) NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_knowledge_bases_index_schedule_mode
    ON knowledge_bases(index_schedule_mode)
    WHERE deleted_at IS NULL;
