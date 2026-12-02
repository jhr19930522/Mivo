-- Rollback migration: 000140_mivo_index_schedule_mode

DROP INDEX IF EXISTS idx_knowledge_bases_index_schedule_mode;
ALTER TABLE knowledge_bases DROP COLUMN IF EXISTS index_cron_expr;
ALTER TABLE knowledge_bases DROP CONSTRAINT IF EXISTS chk_knowledge_bases_index_schedule_mode;
ALTER TABLE knowledge_bases DROP COLUMN IF EXISTS index_schedule_mode;
